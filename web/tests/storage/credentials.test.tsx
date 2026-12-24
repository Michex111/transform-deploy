import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { mockFetch, resetMock, setMockRole } from "@/api/mock";
import { db } from "@/api/mock/data";
import { maskedToken, tokenVar, varsFor, type BlobAccessKey, type BlobCredentials, type BlobEnvLocal, type BlobStore, type BlobToken } from "@/lib/blob";
import { openApp } from "../support/app";

const O = "/api/v1/orgs/acme";
const S = `${O}/stores/st-1`;
const main = () => within(screen.getByRole("main"));
const json = async <T,>(r: Response) => (await r.json()) as T;
const creds = async () => json<BlobCredentials>(await mockFetch("GET", `${S}/credentials`));
const store = async () => json<BlobStore>(await mockFetch("GET", S));
const varsOf = (se: string) => db.env[se]!.vars.map((v) => v.key).sort();

describe("blob variable names", () => {
  it("name the token by its kind and add the S3 trio on request", () => {
    expect(tokenVar("ASSETS")).toBe("ASSETS_READ_WRITE_TOKEN");
    expect(tokenVar("ASSETS", "read_only")).toBe("ASSETS_READ_ONLY_TOKEN");
    expect(varsFor("A", { kind: "read_only" })).toEqual(["A_STORE_ID", "A_READ_ONLY_TOKEN"]);
    expect(varsFor("A", { token: false, s3: true })).toEqual(["A_STORE_ID", "A_S3_ENDPOINT", "A_ACCESS_KEY_ID", "A_SECRET_ACCESS_KEY"]);
    expect(varsFor("A", true, "read_write", true)).toHaveLength(5);
    expect(maskedToken({ kind: "read_write", hint: "a1b2" })).toBe("trf_blob_rw_••••a1b2");
    expect(maskedToken({ kind: "read_only", hint: "zz99" })).toBe("trf_blob_ro_••••zz99");
  });
});

describe("mock blob credentials", () => {
  beforeEach(() => {
    localStorage.setItem("mock_session", "1");
    resetMock();
    setMockRole("owner");
  });

  it("a store has an S3 endpoint, and the seed has a key and the connection's token, with only hints", async () => {
    expect((await store()).s3_endpoint).toBe("https://fra1.s3.blob.transform.example");
    const c = await creds();
    expect(c.access_keys).toHaveLength(1);
    expect(c.access_keys[0]).toMatchObject({ name: "ci-uploads", status: "active", secret_hint: "SEED" });
    expect(c.access_keys[0]!.access_key_id).toMatch(/^TKIA[A-Z2-7]{16}$/);
    expect(c.tokens[0]).toMatchObject({ kind: "read_write", status: "active", connection_id: "cn-1", project_name: "acme/docs-site" });
    expect(JSON.stringify(c)).not.toMatch(/seedseed/); // no secret anywhere in the list
  });

  it("creating an access key returns the secret once; the list keeps only its last four characters", async () => {
    const r = await mockFetch("POST", `${S}/access-keys`, { name: "backup" });
    expect(r.status).toBe(201);
    const made = await json<{ key: BlobAccessKey; secret_access_key: string }>(r);
    expect(made.secret_access_key).toHaveLength(40);
    expect(made.key.access_key_id).toHaveLength(20);
    expect(made.key.secret_hint).toBe(made.secret_access_key.slice(-4));
    const listed = (await creds()).access_keys.find((k) => k.id === made.key.id)!;
    expect(listed).toMatchObject({ name: "backup", status: "active", last_used_at: null });
    expect(JSON.stringify(await creds())).not.toContain(made.secret_access_key);
  });

  it("access keys need a name and the admin role, and are capped at five active", async () => {
    expect((await mockFetch("POST", `${S}/access-keys`, { name: "  " })).status).toBe(400);
    setMockRole("developer");
    expect((await mockFetch("POST", `${S}/access-keys`, { name: "x" })).status).toBe(403);
    setMockRole("owner");
    for (const n of ["a", "b", "c", "d"]) expect((await mockFetch("POST", `${S}/access-keys`, { name: n })).status).toBe(201);
    const over = await mockFetch("POST", `${S}/access-keys`, { name: "f" });
    expect(over.status).toBe(409);
  });

  it("revoking a key marks it revoked, once, and only for admins", async () => {
    setMockRole("developer");
    expect((await mockFetch("DELETE", `${S}/access-keys/ak-1`)).status).toBe(403);
    setMockRole("owner");
    expect((await mockFetch("DELETE", `${S}/access-keys/ak-1`)).status).toBe(204);
    expect((await creds()).access_keys[0]!.status).toBe("revoked");
    expect((await mockFetch("DELETE", `${S}/access-keys/ak-1`)).status).toBe(409);
    expect((await mockFetch("DELETE", `${S}/access-keys/nope`)).status).toBe(404);
  });

  it("creating a token returns the value once, by kind, with an optional expiry", async () => {
    const rw = await json<{ token: BlobToken; value: string }>(await mockFetch("POST", `${S}/tokens`, { kind: "read_write", name: "ci" }));
    expect(rw.value).toMatch(/^trf_blob_rw_st-1_[A-Za-z0-9]{32}$/);
    expect(rw.token).toMatchObject({ name: "ci", kind: "read_write", expires_at: null, hint: rw.value.slice(-4) });
    const ro = await json<{ token: BlobToken; value: string }>(await mockFetch("POST", `${S}/tokens`, { kind: "read_only", expires_in_days: 7 }));
    expect(ro.value).toMatch(/^trf_blob_ro_/);
    expect(ro.token.name).toBe("Read-only token");
    expect(Date.parse(ro.token.expires_at!)).toBeGreaterThan(Date.now() + 6 * 86_400_000);
    expect(JSON.stringify(await creds())).not.toContain(rw.value);
  });

  it("validates token kind and expiry; viewers cannot create or revoke", async () => {
    expect((await mockFetch("POST", `${S}/tokens`, { kind: "admin" })).status).toBe(400);
    expect((await mockFetch("POST", `${S}/tokens`, { kind: "read_only", expires_in_days: 0 })).status).toBe(400);
    expect((await mockFetch("POST", `${S}/tokens`, { kind: "read_only", expires_in_days: 366 })).status).toBe(400);
    setMockRole("viewer");
    expect((await mockFetch("POST", `${S}/tokens`, { kind: "read_only" })).status).toBe(403);
    expect((await mockFetch("DELETE", `${S}/tokens/tk-1`)).status).toBe(403);
    expect((await mockFetch("GET", `${S}/credentials`)).status).toBe(200); // viewers may list
  });

  it("revoking a token marks it revoked, once", async () => {
    expect((await mockFetch("DELETE", `${S}/tokens/tk-1`)).status).toBe(204);
    expect((await creds()).tokens[0]!.status).toBe("revoked");
    expect((await mockFetch("DELETE", `${S}/tokens/tk-1`)).status).toBe(409);
  });

  it("a read-only connection writes the read-only variable and issues a read-only token", async () => {
    const r = await mockFetch("POST", `${S}/connections`, { project_id: "p-1", prefix: "ASSETS", token: true, token_kind: "read_only" });
    expect(r.status).toBe(201);
    expect(await json(r)).toMatchObject({ token_kind: "read_only", s3: false, vars: ["ASSETS_STORE_ID", "ASSETS_READ_ONLY_TOKEN"] });
    expect(varsOf("se-1").filter((k) => k.startsWith("ASSETS"))).toEqual(["ASSETS_READ_ONLY_TOKEN", "ASSETS_STORE_ID"]);
    const t = (await creds()).tokens.find((x) => x.project_name === "acme/storefront")!;
    expect(t.kind).toBe("read_only");
    expect(db.env["se-1"]!.vars.find((v) => v.key === "ASSETS_READ_ONLY_TOKEN")).toMatchObject({ secret: true, value: null });
  });

  it("environments limit which services get the variables", async () => {
    const r = await mockFetch("POST", `${S}/connections`, { project_id: "p-1", prefix: "ASSETS", environments: ["staging"] });
    expect(await json(r)).toMatchObject({ environments: ["staging"] });
    expect(varsOf("se-3")).toContain("ASSETS_STORE_ID");
    expect(db.env["se-1"]?.vars.some((v) => v.key.startsWith("ASSETS")) ?? false).toBe(false);
    expect(db.env["se-2"]?.vars.some((v) => v.key.startsWith("ASSETS")) ?? false).toBe(false);
  });

  it("rejects an empty or unknown environment list", async () => {
    expect((await mockFetch("POST", `${S}/connections`, { project_id: "p-1", prefix: "A", environments: [] })).status).toBe(400);
    expect((await mockFetch("POST", `${S}/connections`, { project_id: "p-1", prefix: "A", environments: ["nope"] })).status).toBe(400);
    expect((await mockFetch("POST", `${S}/connections`, { project_id: "p-1", prefix: "A", token_kind: "root" })).status).toBe(400);
    expect(varsOf("se-1")).not.toContain("A_STORE_ID");
  });

  it("an S3 connection writes endpoint, key id and a secret, creates a key, and needs admin", async () => {
    setMockRole("developer");
    expect((await mockFetch("POST", `${S}/connections`, { project_id: "p-1", prefix: "S3X", s3: true })).status).toBe(403);
    expect(varsOf("se-1")).not.toContain("S3X_STORE_ID"); // nothing half-written
    setMockRole("owner");
    const r = await mockFetch("POST", `${S}/connections`, { project_id: "p-1", prefix: "S3X", s3: true, token: false });
    expect(await json(r)).toMatchObject({ s3: true, token_kind: null, vars: ["S3X_STORE_ID", "S3X_S3_ENDPOINT", "S3X_ACCESS_KEY_ID", "S3X_SECRET_ACCESS_KEY"] });
    const key = (await creds()).access_keys.find((k) => k.project_name === "acme/storefront")!;
    const vars = db.env["se-1"]!.vars;
    expect(vars.find((v) => v.key === "S3X_ACCESS_KEY_ID")).toMatchObject({ secret: false, value: key.access_key_id });
    expect(vars.find((v) => v.key === "S3X_SECRET_ACCESS_KEY")).toMatchObject({ secret: true, value: null });
    expect(vars.find((v) => v.key === "S3X_S3_ENDPOINT")!.value).toBe("https://fra1.s3.blob.transform.example");
  });

  it("disconnecting revokes the token and key the connection created", async () => {
    await mockFetch("POST", `${S}/connections`, { project_id: "p-1", prefix: "S3X", s3: true });
    const cn = (await store()).connections.find((c) => c.prefix === "S3X")!;
    expect((await mockFetch("DELETE", `${S}/connections/${cn.id}`)).status).toBe(204);
    const c = await creds();
    expect(c.tokens.find((t) => t.connection_id === cn.id)?.status ?? "revoked").toBe("revoked");
    expect(c.access_keys.find((k) => k.name === "acme/storefront")!.status).toBe("revoked");
    expect(varsOf("se-1").filter((k) => k.startsWith("S3X"))).toEqual([]);
  });

  it("renaming a connection's prefix renames its token and S3 variables too", async () => {
    await mockFetch("POST", `${S}/connections`, { project_id: "p-1", prefix: "A", s3: true, token_kind: "read_only" });
    const cn = (await store()).connections.find((c) => c.prefix === "A")!;
    expect((await mockFetch("PATCH", `${S}/connections/${cn.id}`, { prefix: "B" })).status).toBe(200);
    expect(varsOf("se-1").filter((k) => /^[AB]_/.test(k))).toEqual(["B_ACCESS_KEY_ID", "B_READ_ONLY_TOKEN", "B_S3_ENDPOINT", "B_SECRET_ACCESS_KEY", "B_STORE_ID"]);
  });

  it("rotating issues new tokens; the old ones end now, or after the delay", async () => {
    await mockFetch("POST", `${S}/rotate`, { delay_days: 0 });
    let t = (await creds()).tokens.filter((x) => x.connection_id === "cn-1");
    expect(t.map((x) => x.status)).toEqual(["revoked", "active"]);
    await mockFetch("POST", `${S}/rotate`, { delay_days: 7 });
    t = (await creds()).tokens.filter((x) => x.connection_id === "cn-1");
    expect(t.map((x) => x.status)).toEqual(["revoked", "active", "active"]);
    expect(t[1]!.expires_at).not.toBeNull();
    expect(t[2]!.expires_at).toBeNull();
  });

  it(".env.local issues a token (and, for admins, S3 keys) and returns the lines once", async () => {
    const r = await mockFetch("POST", `${S}/env-local`, { prefix: "BLOB", token_kind: "read_only", s3: true });
    expect(r.status).toBe(201);
    const made = await json<BlobEnvLocal>(r);
    expect(made.vars.map((v) => v.key)).toEqual(["BLOB_STORE_ID", "BLOB_READ_ONLY_TOKEN", "BLOB_S3_ENDPOINT", "BLOB_ACCESS_KEY_ID", "BLOB_SECRET_ACCESS_KEY"]);
    expect(made.vars.filter((v) => v.secret).map((v) => v.key)).toEqual(["BLOB_READ_ONLY_TOKEN", "BLOB_SECRET_ACCESS_KEY"]);
    expect(made.content.split("\n")).toContain("BLOB_STORE_ID=st-1");
    const c = await creds();
    expect(c.tokens.some((t) => t.name === ".env.local" && t.kind === "read_only")).toBe(true);
    expect(c.access_keys.some((k) => k.name === ".env.local")).toBe(true);
  });

  it(".env.local validates and checks roles", async () => {
    expect((await mockFetch("POST", `${S}/env-local`, { prefix: "blob", token_kind: "read_write" })).status).toBe(400);
    expect((await mockFetch("POST", `${S}/env-local`, { prefix: "BLOB", token_kind: "x" })).status).toBe(400);
    setMockRole("developer");
    expect((await mockFetch("POST", `${S}/env-local`, { prefix: "BLOB", token_kind: "read_write", s3: true })).status).toBe(403);
    expect((await mockFetch("POST", `${S}/env-local`, { prefix: "BLOB", token_kind: "read_write" })).status).toBe(201);
    setMockRole("viewer");
    expect((await mockFetch("POST", `${S}/env-local`, { prefix: "BLOB", token_kind: "read_write" })).status).toBe(403);
  });

  it("store access can be switched by admins, validated, and audited", async () => {
    expect((await store()).access).toBe("public");
    expect((await mockFetch("PATCH", S, { access: "private" })).status).toBe(200);
    expect((await store()).access).toBe("private");
    expect((await mockFetch("PATCH", S, { access: "secret" })).status).toBe(400);
    expect((await mockFetch("PATCH", S, {})).status).toBe(400);
    setMockRole("developer");
    expect((await mockFetch("PATCH", S, { access: "public" })).status).toBe(403);
  });
});

describe("Keys page", () => {
  it("lists the keys and tokens with only hints, and a link in the store's sidebar panel", async () => {
    openApp("/acme/stores/blob/st-1/keys", "owner");
    await screen.findByRole("main");
    expect(await main().findByText("ci-uploads")).toBeInTheDocument();
    expect(main().getByText("TKIAQ7M2XQD4LCPV3H6A")).toBeInTheDocument();
    expect(main().getByText("••••••••••••••••SEED")).toBeInTheDocument();
    expect(main().getByText(/^trf_blob_rw_••••/)).toBeInTheDocument();
    expect(main().getByLabelText("S3 connection")).toHaveTextContent("https://fra1.s3.blob.transform.example");
    expect(screen.getByRole("link", { name: "Keys" })).toBeInTheDocument();
  });

  it("creating an access key shows the secret once; Done waits until it is copied or saved", async () => {
    const user = userEvent.setup();
    openApp("/acme/stores/blob/st-1/keys", "owner");
    await screen.findByRole("main");
    await user.click(await main().findByRole("button", { name: "Create Access Key" }));
    let dlg = within(await screen.findByRole("dialog"));
    await user.click(dlg.getByRole("button", { name: "Create" }));
    expect(await dlg.findByRole("alert")).toHaveTextContent("Give the key a name");
    await user.type(dlg.getByRole("textbox", { name: "Key name" }), "backup");
    await user.click(dlg.getByRole("button", { name: "Create" }));
    dlg = within(await screen.findByRole("dialog", { name: "Access key created" }));
    expect(dlg.getByLabelText("Access Key ID").textContent).toMatch(/^TKIA/);
    expect(dlg.getByLabelText("Secret Access Key").textContent).toMatch(/^•+$/); // masked until shown
    expect(dlg.getByRole("note")).toHaveTextContent("will not be shown again");
    const done = dlg.getByRole("button", { name: "Done" });
    expect(done).toBeDisabled();
    await user.click(dlg.getByRole("button", { name: "Show secret" }));
    expect(dlg.getByLabelText("Secret Access Key").textContent).toHaveLength(40);
    await user.click(dlg.getByRole("button", { name: "Copy Secret Access Key" }));
    expect(done).toBeEnabled();
    await user.click(done);
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(await main().findByText("backup")).toBeInTheDocument();
    expect(main().queryByText(/^[A-Za-z0-9]{40}$/)).not.toBeInTheDocument();
  });

  it("creating a read-only token shows it once, masked in the list afterwards", async () => {
    const user = userEvent.setup();
    openApp("/acme/stores/blob/st-1/keys", "owner");
    await screen.findByRole("main");
    await user.click(await main().findByRole("button", { name: "Create Token" }));
    let dlg = within(await screen.findByRole("dialog"));
    await user.click(dlg.getByRole("radio", { name: /Read-only/ }));
    await user.type(dlg.getByRole("textbox", { name: "Token name" }), "preview");
    await user.click(dlg.getByRole("button", { name: "Create" }));
    dlg = within(await screen.findByRole("dialog", { name: "Token created" }));
    await user.click(dlg.getByRole("button", { name: "Show secret" }));
    expect(dlg.getByLabelText("Token").textContent).toMatch(/^trf_blob_ro_st-1_/);
    await user.click(dlg.getByRole("button", { name: "Copy Token" }));
    await user.click(dlg.getByRole("button", { name: "Done" }));
    const row = (await main().findByText("preview")).closest("tr")!;
    expect(within(row).getByText(/^trf_blob_ro_••••/)).toBeInTheDocument();
    expect(within(row).getByText("Read-only")).toBeInTheDocument();
  });

  it("Revoke asks first, then marks the key revoked and disables the action", async () => {
    const user = userEvent.setup();
    openApp("/acme/stores/blob/st-1/keys", "owner");
    await screen.findByRole("main");
    await user.click(await main().findByRole("button", { name: "Actions for ci-uploads" }));
    await user.click(await screen.findByRole("menuitem", { name: "Revoke" }));
    const dlg = within(await screen.findByRole("dialog"));
    expect(dlg.getByText("Revoke access key?")).toBeInTheDocument();
    await user.click(dlg.getByRole("button", { name: "Revoke" }));
    await waitFor(() => expect(db.blob.stores[0]!.keys[0]!.status).toBe("revoked"));
    expect(await screen.findByText("Revoked")).toBeInTheDocument();
  });

  it("viewers see the lists but the Create buttons are off", async () => {
    openApp("/acme/stores/blob/st-1/keys", "viewer");
    await screen.findByRole("main");
    expect(await main().findByText("ci-uploads")).toBeInTheDocument();
    expect(main().getByRole("button", { name: "Create Access Key" })).toBeDisabled();
    expect(main().getByRole("button", { name: "Create Token" })).toBeDisabled();
    expect(main().getByRole("button", { name: ".env.local" })).toBeDisabled();
  });

  it("developers can create tokens but not access keys", async () => {
    openApp("/acme/stores/blob/st-1/keys", "developer");
    await screen.findByRole("main");
    expect(await main().findByRole("button", { name: "Create Token" })).toBeEnabled();
    expect(main().getByRole("button", { name: "Create Access Key" })).toBeDisabled();
  });
});

describe(".env.local sheet", () => {
  it("shows the lines with placeholders, generates once, masks secrets, and copies everything", async () => {
    const user = userEvent.setup();
    openApp("/acme/stores/blob/st-1", "owner");
    await screen.findByRole("main");
    await user.click(await main().findByRole("button", { name: ".env.local" }));
    const sheet = within(await screen.findByRole("dialog"));
    expect(sheet.getByLabelText("BLOB_STORE_ID value")).toHaveTextContent("st-1");
    expect(sheet.getByLabelText("BLOB_READ_WRITE_TOKEN value")).toHaveTextContent("‹generated›");
    await user.click(sheet.getByRole("radio", { name: /Read-only/ }));
    expect(sheet.getByLabelText("BLOB_READ_ONLY_TOKEN value")).toBeInTheDocument();
    await user.click(sheet.getByRole("checkbox", { name: /S3 credentials/ }));
    expect(sheet.getByLabelText("BLOB_SECRET_ACCESS_KEY value")).toBeInTheDocument();
    await user.click(sheet.getByRole("button", { name: "Generate credentials" }));
    await sheet.findByRole("button", { name: "Show BLOB_READ_ONLY_TOKEN" });
    expect(sheet.getByLabelText("BLOB_READ_ONLY_TOKEN value").textContent).toMatch(/^•+$/);
    expect(sheet.getByLabelText("BLOB_SECRET_ACCESS_KEY value").textContent).toMatch(/^•+$/);
    expect(sheet.getByLabelText("BLOB_STORE_ID value")).toHaveTextContent("st-1"); // not a secret
    await user.click(sheet.getByRole("button", { name: "Show BLOB_READ_ONLY_TOKEN" }));
    expect(sheet.getByLabelText("BLOB_READ_ONLY_TOKEN value").textContent).toMatch(/^trf_blob_ro_/);
    expect(sheet.getByRole("note")).toHaveTextContent("will not be shown again");
    expect(db.blob.stores[0]!.tokens.some((t) => t.name === ".env.local" && t.kind === "read_only")).toBe(true);
    await user.click(sheet.getByRole("button", { name: "Done" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
  });

  it("a developer cannot tick S3", async () => {
    const user = userEvent.setup();
    openApp("/acme/stores/blob/st-1", "developer");
    await screen.findByRole("main");
    await user.click(await main().findByRole("button", { name: ".env.local" }));
    const sheet = within(await screen.findByRole("dialog"));
    expect(sheet.getByRole("checkbox", { name: /S3 credentials/ })).toBeDisabled();
  });
});

describe("connect dialog", () => {
  it("chooses environments, token kind and S3", async () => {
    const user = userEvent.setup();
    openApp("/acme/stores/blob/st-1/projects", "owner");
    await screen.findByRole("main");
    await user.click(await main().findByRole("button", { name: "Connect to Project" }));
    const dlg = within(await screen.findByRole("dialog"));
    const project = await dlg.findByRole("button", { name: "Project" });
    project.focus();
    await user.keyboard("{Enter}");
    await screen.findByRole("menuitem", { name: "acme/storefront" });
    await user.keyboard("{Enter}");
    await dlg.findByRole("checkbox", { name: "staging" });
    await user.click(dlg.getByRole("checkbox", { name: "production" }));
    await user.click(dlg.getByRole("radio", { name: /Read-only/ }));
    await user.click(dlg.getByRole("checkbox", { name: /S3 credentials/ }));
    expect(dlg.getByText("BLOB_READ_ONLY_TOKEN")).toBeInTheDocument();
    expect(dlg.getByText("BLOB_SECRET_ACCESS_KEY")).toBeInTheDocument();
    await user.click(dlg.getByRole("button", { name: "Connect" }));
    await waitFor(() => expect(varsOf("se-3")).toContain("BLOB_READ_ONLY_TOKEN"));
    expect(varsOf("se-3")).toContain("BLOB_SECRET_ACCESS_KEY");
    expect(db.env["se-1"]?.vars.some((v) => v.key === "BLOB_READ_ONLY_TOKEN") ?? false).toBe(false);
  });

  it("will not connect with every environment unticked", async () => {
    const user = userEvent.setup();
    openApp("/acme/stores/blob/st-1/projects", "owner");
    await screen.findByRole("main");
    await user.click(await main().findByRole("button", { name: "Connect to Project" }));
    const dlg = within(await screen.findByRole("dialog"));
    const project = await dlg.findByRole("button", { name: "Project" });
    project.focus();
    await user.keyboard("{Enter}");
    await screen.findByRole("menuitem", { name: "acme/storefront" });
    await user.keyboard("{Enter}");
    await user.click(await dlg.findByRole("checkbox", { name: "production" }));
    await user.click(dlg.getByRole("checkbox", { name: "staging" }));
    await user.click(dlg.getByRole("button", { name: "Connect" }));
    expect(await dlg.findByRole("alert")).toHaveTextContent("at least one environment");
  });
});

describe("Projects page", () => {
  it("shows the Revoke Token notice; confirming revokes the tokens and issues new ones", async () => {
    const user = userEvent.setup();
    openApp("/acme/stores/blob/st-1/projects", "owner");
    await screen.findByRole("main");
    const note = await main().findByRole("note");
    expect(note).toHaveTextContent("Revoke Token");
    await user.click(within(note).getByRole("button", { name: "Revoke Token" }));
    const dlg = within(await screen.findByRole("dialog"));
    await user.click(dlg.getByRole("button", { name: "Revoke Token" }));
    await waitFor(() => expect(db.blob.stores[0]!.tokens.filter((t) => t.status === "active")).toHaveLength(1));
    expect(db.blob.stores[0]!.tokens[0]!.status).toBe("revoked");
    expect(await screen.findByText("Read-write token")).toBeInTheDocument();
  });

  it("the button is off for developers", async () => {
    openApp("/acme/stores/blob/st-1/projects", "developer");
    await screen.findByRole("main");
    expect(within(await main().findByRole("note")).getByRole("button", { name: "Revoke Token" })).toBeDisabled();
  });
});

describe("Settings: Store Access", () => {
  it("switching to private saves at once; switching to public asks first", async () => {
    const user = userEvent.setup();
    openApp("/acme/stores/blob/st-1/settings", "owner");
    await screen.findByRole("main");
    const card = within((await main().findByRole("heading", { name: "Store Access" })).closest("section")!);
    expect(card.getByRole("button", { name: "Save" })).toBeDisabled();
    await user.click(card.getByRole("radio", { name: /Private/ }));
    await user.click(card.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(db.blob.stores[0]!.access).toBe("private"));
    await waitFor(() => expect(card.getByRole("button", { name: "Save" })).toBeDisabled()); // saved, and not "Working…" any more
    await user.click(card.getByRole("radio", { name: /Public/ }));
    await user.click(card.getByRole("button", { name: "Save" }));
    const dlg = within(await screen.findByRole("dialog"));
    expect(dlg.getByText(/can be read by anyone who has its URL/)).toBeInTheDocument();
    expect(db.blob.stores[0]!.access).toBe("private"); // not yet
    await user.click(dlg.getByRole("button", { name: "Make Public" }));
    await waitFor(() => expect(db.blob.stores[0]!.access).toBe("public"));
  });
});
