import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { mockFetch, resetMock, setMockRole } from "@/api/mock";
import { db } from "@/api/mock/data";
import { DELETE_PHRASE, folderError, prefixError, storeNameError, varsFor, type BlobListing, type BlobObject, type BlobStore } from "@/lib/blob";
import { openApp } from "../support/app";

const O = "/api/v1/orgs/acme";
const main = () => within(screen.getByRole("main"));
const at = Math.floor(Date.now() / 60_000) * 60;
const json = async <T,>(r: Response) => (await r.json()) as T;
const stores = async (q = "") => json<{ items: BlobStore[]; limit: number }>(await mockFetch("GET", `${O}/stores${q}`));
const create = (b: Record<string, unknown> = {}) => mockFetch("POST", `${O}/stores`, { name: "assets", region: "iad1", access: "private", ...b });
const varsOf = (se: string) => db.env[se]!.vars.map((v) => v.key).sort();
/** Pick an option of a menu with the keyboard: a mouse click does not reach a menu opened inside a dialog in jsdom. */
async function pick(user: ReturnType<typeof userEvent.setup>, button: HTMLElement, name: string, options: string[]) {
  button.focus();
  await user.keyboard("{Enter}");
  await screen.findByRole("menuitem", { name });
  await user.keyboard("{ArrowDown}".repeat(options.indexOf(name)) + "{Enter}");
}

describe("blob helpers", () => {
  it("checks names, prefixes and folders", () => {
    expect(storeNameError("my-store_1")).toBeUndefined();
    expect(storeNameError("")).toMatch(/Use up to 32/);
    expect(storeNameError("-bad")).toMatch(/Use up to 32/);
    expect(storeNameError("x".repeat(33))).toMatch(/Use up to 32/);
    expect(prefixError("BLOB")).toBeUndefined();
    expect(prefixError("ASSETS_2")).toBeUndefined();
    expect(prefixError("blob")).toMatch(/capital letters/);
    expect(prefixError("1BLOB")).toMatch(/capital letters/);
    expect(folderError("images/2024")).toBeUndefined();
    expect(folderError("")).toMatch(/cannot be empty/);
    expect(folderError("a//b")).toMatch(/cannot be empty/);
    expect(folderError("what?")).toMatch(/cannot be empty/);
    expect(varsFor("ASSETS")).toEqual(["ASSETS_STORE_ID", "ASSETS_READ_WRITE_TOKEN"]);
    expect(varsFor("ASSETS", false)).toEqual(["ASSETS_STORE_ID"]);
  });
});

describe("mock blob stores", () => {
  beforeEach(() => {
    localStorage.setItem("mock_session", "1");
    resetMock();
    setMockRole("owner");
  });

  it("starts with one store, connected to the docs project, whose service has the variables", async () => {
    const { items, limit } = await stores();
    expect(items.map((s) => s.name)).toEqual(["docs-assets"]);
    expect(limit).toBe(5);
    expect(items[0]).toMatchObject({ size: 2_217_124, objects: 4, access: "public" });
    expect(items[0]!.connections[0]).toMatchObject({ project_name: "acme/docs-site", prefix: "BLOB", vars: ["BLOB_STORE_ID", "BLOB_READ_WRITE_TOKEN"], environments: ["production"] });
    expect(varsOf("se-4")).toEqual(["BLOB_READ_WRITE_TOKEN", "BLOB_STORE_ID"]);
    expect(db.env["se-4"]!.vars.find((v) => v.key === "BLOB_READ_WRITE_TOKEN")).toMatchObject({ secret: true, value: null });
    expect((await stores("?project=p-1")).items).toEqual([]);
    expect((await stores("?project=p-2")).items).toHaveLength(1);
  });

  it("creates a store and refuses bad input, duplicates, the plan's limit, and viewers", async () => {
    expect((await create({ name: "-no" })).status).toBe(400);
    expect((await create({ region: "mars1" })).status).toBe(400);
    expect((await create({ access: "secret" })).status).toBe(400);
    expect((await create({ name: "DOCS-assets" })).status).toBe(409);
    const made = await json<BlobStore>(await create());
    expect(made).toMatchObject({ name: "assets", region: "iad1", access: "private", size: 0, connections: [] });
    expect((await mockFetch("GET", `${O}/stores/${made.id}`)).status).toBe(200);
    expect((await mockFetch("GET", `${O}/stores/nope`)).status).toBe(404);
    setMockRole("viewer");
    expect((await create({ name: "other" })).status).toBe(403);
    setMockRole("owner");
    db.planId = "hobby";
    const over = await create({ name: "third" });
    expect(over.status).toBe(409);
    expect(await over.json()).toMatchObject({ detail: "Your plan allows 1 blob store." });
  });

  it("creating with a project connects it: the variables land in every service of the project", async () => {
    const made = await json<BlobStore>(await create({ connect: { project_id: "p-1", prefix: "ASSETS", token: true } }));
    expect(made.connections[0]).toMatchObject({ project_name: "acme/storefront", prefix: "ASSETS", environments: ["production", "staging"] });
    for (const se of ["se-1", "se-2", "se-3"]) expect(varsOf(se)).toEqual(expect.arrayContaining(["ASSETS_READ_WRITE_TOKEN", "ASSETS_STORE_ID"]));
    expect(db.env["se-1"]!.vars.find((v) => v.key === "ASSETS_STORE_ID")!.value).toBe(made.id);
    expect(db.env["se-4"]!.vars.some((v) => v.key.startsWith("ASSETS"))).toBe(false); // another project
    expect(db.env["se-1"]!.version).toBe(5); // connecting is one change to the service's variables
  });

  it("without the token option only the store id is written", async () => {
    await create({ connect: { project_id: "p-1", prefix: "ASSETS", token: false } });
    expect(varsOf("se-1")).toContain("ASSETS_STORE_ID");
    expect(varsOf("se-1")).not.toContain("ASSETS_READ_WRITE_TOKEN");
  });

  it("will not take a name a service already uses, or connect twice", async () => {
    await create({ connect: { project_id: "p-1", prefix: "ASSETS" } });
    const clash = await create({ name: "second", connect: { project_id: "p-1", prefix: "ASSETS" } });
    expect(clash.status).toBe(409);
    expect(await clash.json()).toMatchObject({ detail: expect.stringMatching(/ASSETS_STORE_ID is already set on/) });
    expect((await stores()).items.map((s) => s.name)).toEqual(["docs-assets", "assets"]); // the failed one was not created
    const first = (await stores()).items[1]!;
    const twice = await mockFetch("POST", `${O}/stores/${first.id}/connections`, { project_id: "p-1", prefix: "OTHER" });
    expect(twice.status).toBe(409);
    expect((await mockFetch("POST", `${O}/stores/${first.id}/connections`, { project_id: "p-1x", prefix: "A" })).status).toBe(400);
    expect((await mockFetch("POST", `${O}/stores/${first.id}/connections`, { project_id: "p-2", prefix: "bad" })).status).toBe(400);
  });

  it("changing the prefix renames the variables; disconnecting removes them", async () => {
    const st = (await stores()).items[0]!;
    const c = st.connections[0]!;
    const r = await mockFetch("PATCH", `${O}/stores/${st.id}/connections/${c.id}`, { prefix: "ASSETS" });
    expect(r.status).toBe(200);
    expect(varsOf("se-4")).toEqual(["ASSETS_READ_WRITE_TOKEN", "ASSETS_STORE_ID"]);
    expect((await mockFetch("PATCH", `${O}/stores/${st.id}/connections/${c.id}`, { prefix: "lower" })).status).toBe(400);
    expect((await mockFetch("DELETE", `${O}/stores/${st.id}/connections/${c.id}`)).status).toBe(204);
    expect(varsOf("se-4")).toEqual([]);
    expect((await mockFetch("DELETE", `${O}/stores/${st.id}/connections/${c.id}`)).status).toBe(404);
  });

  it("rotating credentials needs admin, validates the delay and touches the token variables", async () => {
    const st = (await stores()).items[0]!;
    const before = db.env["se-4"]!.vars.find((v) => v.key === "BLOB_READ_WRITE_TOKEN")!.updated_at;
    setMockRole("developer");
    expect((await mockFetch("POST", `${O}/stores/${st.id}/rotate`, { delay_days: 0 })).status).toBe(403);
    setMockRole("owner");
    expect((await mockFetch("POST", `${O}/stores/${st.id}/rotate`, { delay_days: 31 })).status).toBe(400);
    const r = await json<{ rotated_at: string; old_token_valid_until: string | null }>(await mockFetch("POST", `${O}/stores/${st.id}/rotate`, { delay_days: 7 }));
    expect(r.old_token_valid_until).not.toBeNull();
    expect(db.env["se-4"]!.vars.find((v) => v.key === "BLOB_READ_WRITE_TOKEN")!.updated_at).toBe(r.rotated_at);
    expect(r.rotated_at > before).toBe(true);
    expect((await stores()).items[0]!.token_rotated_at).toBe(r.rotated_at);
  });

  it("renames, and deleting asks for the name and the phrase, then clears the variables", async () => {
    const st = (await stores()).items[0]!;
    setMockRole("developer");
    expect((await mockFetch("PATCH", `${O}/stores/${st.id}`, { name: "x" })).status).toBe(403);
    setMockRole("owner");
    expect((await mockFetch("PATCH", `${O}/stores/${st.id}`, { name: "bad name" })).status).toBe(400);
    expect(await json(await mockFetch("PATCH", `${O}/stores/${st.id}`, { name: "docs" }))).toMatchObject({ name: "docs" });
    expect((await mockFetch("DELETE", `${O}/stores/${st.id}`, { confirm: ["docs"] })).status).toBe(400);
    expect((await mockFetch("DELETE", `${O}/stores/${st.id}`, { confirm: ["docs", "delete"] })).status).toBe(400);
    expect((await mockFetch("DELETE", `${O}/stores/${st.id}`, { confirm: ["docs", DELETE_PHRASE] })).status).toBe(204);
    expect((await stores()).items).toEqual([]);
    expect(varsOf("se-4")).toEqual([]);
  });

  it("lists blobs a folder at a time, searches, uploads, overwrites, makes folders and deletes", async () => {
    const id = "st-1";
    const ls = async (q = "") => json<BlobListing>(await mockFetch("GET", `${O}/stores/${id}/blobs${q}`));
    const top = await ls();
    expect(top.folders).toEqual(["downloads/", "images/"]);
    expect(top.items.map((o) => o.pathname)).toEqual(["readme.txt"]);
    expect((await ls("?prefix=images/")).items.map((o) => o.pathname)).toEqual(["images/hero.png", "images/logo.svg"]);
    expect((await ls("?q=logo")).folders).toEqual([]);
    expect((await ls("?prefix=images/&q=logo")).items.map((o) => o.pathname)).toEqual(["images/logo.svg"]);
    const put = (b: unknown) => mockFetch("PUT", `${O}/stores/${id}/blobs`, b);
    expect((await put({ pathname: "", size: 1 })).status).toBe(400);
    expect((await put({ pathname: "dir/", size: 1 })).status).toBe(400);
    const o = await json<BlobObject>(await put({ pathname: "images/new.png", size: 5000, content_type: "image/png" }));
    expect(o.url).toBe("https://st-1.blob.transform.example/images/new.png");
    await put({ pathname: "images/new.png", size: 7000 });
    const imgs = (await ls("?prefix=images/")).items.filter((x) => x.pathname === "images/new.png");
    expect(imgs).toHaveLength(1);
    expect(imgs[0]!.size).toBe(7000);
    expect((await mockFetch("POST", `${O}/stores/${id}/folders`, { path: "empty" })).status).toBe(201);
    expect((await ls()).folders).toContain("empty/");
    expect((await mockFetch("POST", `${O}/stores/${id}/folders`, { path: "a?b" })).status).toBe(400);
    expect((await mockFetch("DELETE", `${O}/stores/${id}/blobs?pathname=images/`)).status).toBe(204); // a whole folder
    expect((await ls()).folders).not.toContain("images/");
    expect((await mockFetch("DELETE", `${O}/stores/${id}/blobs?pathname=nope.txt`)).status).toBe(404);
    // The file itself, as the dashboard sends it: named and typed in the query, sized by its bytes.
    const sent = await json<BlobObject>(await mockFetch("PUT", `${O}/stores/${id}/blobs?pathname=docs/a.txt&content_type=text/plain`, new File(["hello"], "a.txt")));
    expect(sent).toMatchObject({ pathname: "docs/a.txt", size: 5, content_type: "text/plain" });
    expect((await mockFetch("PUT", `${O}/stores/${id}/blobs`, new File(["x"], "x"))).status).toBe(400); // no pathname
    setMockRole("viewer");
    expect((await put({ pathname: "x", size: 1 })).status).toBe(403);
  });

  it("refuses an upload that does not fit the plan", async () => {
    db.planId = "hobby"; // 1 GB
    const r = await mockFetch("PUT", `${O}/stores/st-1/blobs`, { pathname: "huge.bin", size: 2_000_000_000 });
    expect(r.status).toBe(409);
  });

  it("counts operations, and the usage adds up", async () => {
    const before = (await stores()).items[0]!;
    await mockFetch("GET", `${O}/stores/st-1/blobs`);
    await mockFetch("PUT", `${O}/stores/st-1/blobs`, { pathname: "n.txt", size: 10 });
    const after = (await stores()).items[0]!;
    expect(after.simple_ops).toBe(before.simple_ops + 1);
    expect(after.advanced_ops).toBe(before.advanced_ops + 1);
    const u = await json<{ series: { simple: number; advanced: number; transfer_in: number; transfer_out: number }[]; stores: { id: string; simple: number; advanced: number }[] }>(await mockFetch("GET", `${O}/blob-usage?from=${at - 12 * 3600}&to=${at}`));
    expect(u.series.reduce((a, b) => a + b.simple, 0)).toBe(u.stores.reduce((a, b) => a + b.simple, 0));
    expect(u.series.length).toBe(24);
    expect((await json<{ stores: unknown[] }>(await mockFetch("GET", `${O}/blob-usage?project=p-1`))).stores).toEqual([]);
    expect((await mockFetch("GET", `${O}/blob-usage?from=10&to=5`)).status).toBe(400);
  });
});

describe("storage pages", () => {
  it("the org page lists the stores and opens one", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/stores");
    await screen.findByRole("main");
    expect(await main().findByText("docs-assets")).toBeInTheDocument();
    expect(main().getByText("Frankfurt, Germany")).toBeInTheDocument();
    expect(main().getByText("docs-site")).toBeInTheDocument();
    expect(main().getByText("Blob stores: 1 of 5")).toBeInTheDocument();
    await user.type(main().getByRole("textbox", { name: "Search stores" }), "zzz");
    expect(await main().findByText("No stores match")).toBeInTheDocument();
    await user.clear(main().getByRole("textbox", { name: "Search stores" }));
    await user.click(await main().findByText("docs-assets"));
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme/stores/blob/st-1"));
  });

  it("Create Database: browse, then fill in the form; a bad name is named, a good one creates the store and opens it", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/stores");
    await screen.findByRole("main");
    await user.click(await main().findByRole("button", { name: "Create Database" }));
    let dlg = within(await screen.findByRole("dialog"));
    expect(dlg.getByText("Browse Storage")).toBeInTheDocument();
    expect(dlg.getByRole("radio", { name: /Global Config/ })).toBeDisabled();
    expect(dlg.getByRole("radio", { name: /Blob/ })).toHaveAttribute("aria-checked", "true");
    await user.click(dlg.getByRole("button", { name: "Continue" }));
    dlg = within(await screen.findByRole("dialog"));
    expect(dlg.getByRole("heading", { name: "Create Blob Store" })).toBeInTheDocument();
    expect(dlg.getByText("You can't change the region after the store is created.")).toBeInTheDocument();
    expect(dlg.getByRole("radio", { name: /Private \(Recommended\)/ })).toHaveAttribute("aria-checked", "true");
    await user.click(dlg.getByRole("radio", { name: /Public/ }));
    expect(dlg.getByRole("note")).toHaveTextContent("Anyone with the URL can access public blobs.");
    const name = dlg.getByRole("textbox", { name: "Store Name" });
    await user.clear(name);
    await user.type(name, "-bad");
    await user.click(dlg.getByRole("button", { name: "Create" }));
    expect(await dlg.findByRole("alert")).toHaveTextContent(/Use up to 32/);
    await user.clear(name);
    await user.type(name, "marketing");
    await user.click(dlg.getByRole("button", { name: "Create" }));
    await waitFor(() => expect(router.state.location.pathname).toMatch(/^\/acme\/stores\/blob\/st-/));
    expect(await screen.findByRole("heading", { level: 1, name: "marketing" })).toBeInTheDocument();
    expect(db.blob.stores.find((s) => s.name === "marketing")).toMatchObject({ access: "public", region: "fra1" });
  });

  it("Go Back returns to Browse Storage", async () => {
    const user = userEvent.setup();
    openApp("/acme/stores");
    await screen.findByRole("main");
    await user.click(await main().findByRole("button", { name: "Create Database" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Continue" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Go Back" }));
    expect(within(await screen.findByRole("dialog")).getByText("Browse Storage")).toBeInTheDocument();
  });

  it("Create Database is off when the plan's stores are used up", async () => {
    openApp("/acme/stores", undefined, (d) => { d.planId = "hobby"; });
    await screen.findByRole("main");
    await main().findByText("docs-assets");
    expect(main().getByRole("button", { name: "Create Database" })).toBeDisabled();
  });

  it("a project's page lists only its stores, and says what to do when there are none", async () => {
    openApp("/acme/p/p-1/stores");
    await screen.findByRole("main");
    expect(await screen.findByRole("heading", { level: 1, name: "Connect to a Database" })).toBeInTheDocument();
    expect(await main().findByText("Connect a database to this project or create a database to get started.")).toBeInTheDocument();
  });

  it("a project's page: Connect Database writes the variables and lists the store", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/stores");
    await screen.findByRole("main");
    await main().findByText("Connect a database to this project or create a database to get started.");
    await user.click(main().getByRole("button", { name: "Connect Database" }));
    const dlg = within(await screen.findByRole("dialog"));
    await pick(user, await dlg.findByRole("button", { name: "Store" }), "docs-assets", ["docs-assets"]);
    const prefix = dlg.getByRole("textbox", { name: "Environment variable prefix" });
    await user.clear(prefix);
    await user.type(prefix, "DOCS");
    expect(dlg.getByText("DOCS_STORE_ID")).toBeInTheDocument();
    await user.click(dlg.getByRole("checkbox", { name: /token env var/ }));
    expect(dlg.queryByText("DOCS_READ_WRITE_TOKEN")).not.toBeInTheDocument();
    await user.click(dlg.getByRole("button", { name: "Connect" }));
    await waitFor(() => expect(varsOf("se-1")).toContain("DOCS_STORE_ID"));
    expect(varsOf("se-1")).not.toContain("DOCS_READ_WRITE_TOKEN");
    await screen.findByRole("main");
    expect(await main().findByText("docs-assets")).toBeInTheDocument();
  });

  it("a project's page: Create Database also connects it, with a prefix", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/stores");
    await screen.findByRole("main");
    await main().findByText("Connect a database to this project or create a database to get started.");
    await user.click(main().getByRole("button", { name: "Create Database" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Continue" }));
    const dlg = within(await screen.findByRole("dialog"));
    expect(dlg.getByRole("textbox", { name: "Store Name" })).toHaveValue("storefront-blob");
    expect(dlg.getByText("BLOB_STORE_ID")).toBeInTheDocument();
    expect(dlg.getByText("BLOB_READ_WRITE_TOKEN")).toBeInTheDocument();
    await user.click(dlg.getByRole("button", { name: "Create" }));
    await waitFor(() => expect(varsOf("se-1")).toEqual(expect.arrayContaining(["BLOB_STORE_ID", "BLOB_READ_WRITE_TOKEN"])));
    expect(db.blob.stores.find((s) => s.name === "storefront-blob")!.connections).toHaveLength(1);
  });

  it("a store page: the header, the numbers and the panel with its links", async () => {
    openApp("/acme/stores/blob/st-1");
    await screen.findByRole("main");
    expect(await screen.findByRole("heading", { level: 1, name: "docs-assets" })).toBeInTheDocument();
    expect(main().getByText("Public")).toBeInTheDocument();
    expect(main().getByText("Frankfurt, Germany")).toBeInTheDocument();
    expect(main().getByText("2.2MB / 100GB")).toBeInTheDocument();
    expect(main().getByRole("link", { name: "← All Databases" })).toHaveAttribute("href", "/acme/stores");
    const panel = within(screen.getByLabelText("Panel", { selector: "div", exact: true }));
    expect(panel.getByRole("link", { name: "Manage Blobs" })).toHaveAttribute("aria-current", "page");
    expect(panel.getByRole("link", { name: "Getting Started" })).toHaveAttribute("href", "/acme/stores/blob/st-1/start");
    expect(panel.getByRole("link", { name: "Projects" })).toHaveAttribute("href", "/acme/stores/blob/st-1/projects");
    expect(panel.getByRole("link", { name: "Settings" })).toHaveAttribute("href", "/acme/stores/blob/st-1/settings");
    expect(panel.getByRole("link", { name: "Documentation" })).toHaveAttribute("target", "_blank");
    expect(panel.getByRole("link", { name: "SDK" })).toHaveAttribute("target", "_blank");
  });

  it("a store that does not exist says so", async () => {
    openApp("/acme/stores/blob/nope");
    expect(await screen.findByText("That store does not exist.")).toBeInTheDocument();
  });

  it("Manage Blobs: folders open and the path goes back up", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/stores/blob/st-1");
    await screen.findByRole("main");
    expect(await main().findByText("readme.txt")).toBeInTheDocument();
    await user.click(main().getByRole("button", { name: "images/" }));
    await waitFor(() => expect(router.state.location.search).toMatchObject({ prefix: "images/" }));
    expect(await main().findByText("hero.png")).toBeInTheDocument();
    expect(main().queryByText("readme.txt")).not.toBeInTheDocument();
    expect(main().getByText("412kB")).toBeInTheDocument();
    await user.click(within(main().getByRole("navigation", { name: "Path" })).getByRole("button", { name: "docs-assets" }));
    await waitFor(() => expect(router.state.location.search).not.toHaveProperty("prefix"));
    expect(await main().findByText("readme.txt")).toBeInTheDocument();
  });

  it("Manage Blobs: uploading adds the file where you are", async () => {
    const user = userEvent.setup();
    openApp("/acme/stores/blob/st-1?prefix=images/");
    await screen.findByRole("main");
    await main().findByText("hero.png");
    await user.upload(main().getByLabelText("Upload files"), new File(["hello world"], "note.txt", { type: "text/plain" }));
    expect(await main().findByText("note.txt")).toBeInTheDocument();
    expect(db.blob.stores[0]!.objects.find((o) => o.pathname === "images/note.txt")).toMatchObject({ size: 11, content_type: "text/plain" });
  });

  it("Manage Blobs: search, new folder (checked), delete (asked)", async () => {
    const user = userEvent.setup();
    openApp("/acme/stores/blob/st-1");
    await screen.findByRole("main");
    await main().findByText("readme.txt");
    await user.type(main().getByRole("textbox", { name: "Search blobs" }), "zzz");
    expect(await main().findByText("No blobs match")).toBeInTheDocument();
    await user.clear(main().getByRole("textbox", { name: "Search blobs" }));
    await user.click(await main().findByRole("button", { name: "New folder" }));
    let dlg = within(await screen.findByRole("dialog"));
    await user.type(dlg.getByRole("textbox", { name: "Folder name" }), "a?b");
    await user.click(dlg.getByRole("button", { name: "Create" }));
    expect(await dlg.findByRole("alert")).toHaveTextContent(/cannot be empty or contain/);
    await user.clear(dlg.getByRole("textbox", { name: "Folder name" }));
    await user.type(dlg.getByRole("textbox", { name: "Folder name" }), "archive");
    await user.click(dlg.getByRole("button", { name: "Create" }));
    await screen.findByRole("main");
    expect(await main().findByRole("button", { name: "archive/" })).toBeInTheDocument();
    await user.click(main().getByRole("button", { name: "Actions for readme.txt" }));
    await user.click(await screen.findByRole("menuitem", { name: "Delete" }));
    dlg = within(await screen.findByRole("dialog"));
    expect(dlg.getByText("Delete blob?")).toBeInTheDocument();
    expect(db.blob.stores[0]!.objects.some((o) => o.pathname === "readme.txt")).toBe(true);
    await user.click(dlg.getByRole("button", { name: "Delete" }));
    await waitFor(() => expect(db.blob.stores[0]!.objects.some((o) => o.pathname === "readme.txt")).toBe(false));
    await screen.findByRole("main");
    await waitFor(() => expect(main().queryByText("readme.txt")).not.toBeInTheDocument());
  });

  it("Manage Blobs: Copy URL copies the blob's address", async () => {
    const user = userEvent.setup();
    const write = vi.fn(() => Promise.resolve());
    Object.defineProperty(navigator, "clipboard", { value: { writeText: write }, configurable: true });
    openApp("/acme/stores/blob/st-1");
    await screen.findByRole("main");
    await user.click(await main().findByRole("button", { name: "Actions for readme.txt" }));
    await user.click(await screen.findByRole("menuitem", { name: "Copy URL" }));
    expect(write).toHaveBeenCalledWith("https://st-1.blob.transform.example/readme.txt");
  });

  it("an empty store says so", async () => {
    openApp("/acme/stores/blob/st-1", undefined, (d) => { d.blob.stores[0]!.objects = []; });
    await screen.findByRole("main");
    expect(await main().findByText("There are no blobs in this store yet")).toBeInTheDocument();
  });

  it("Getting Started: three steps, install and quickstart tabs", async () => {
    const user = userEvent.setup();
    openApp("/acme/stores/blob/st-1/start");
    await screen.findByRole("main");
    expect(await main().findByRole("heading", { level: 4, name: "Install the SDK" })).toBeInTheDocument();
    expect(main().getAllByRole("heading", { level: 4 }).map((h) => h.textContent)).toEqual(["Connect the store to a project", "Get credentials", "Install the SDK", "Read and write blobs"]);
    expect(main().getByText(/Connected to acme\/docs-site/)).toBeInTheDocument();
    await user.click(main().getByRole("tab", { name: "pnpm" }));
    expect(main().getByText("pnpm add @transform/blob")).toBeInTheDocument();
    await user.click(main().getByRole("tab", { name: ".env.local" }));
    expect(main().getByText("BLOB_READ_WRITE_TOKEN=<token>")).toBeInTheDocument();
  });

  it("Projects: shows the connection; connect another project, edit the prefix, disconnect", async () => {
    const user = userEvent.setup();
    openApp("/acme/stores/blob/st-1/projects");
    await screen.findByRole("main");
    expect(await main().findByText("acme/docs-site")).toBeInTheDocument();
    expect(main().getByText("BLOB_STORE_ID, BLOB_READ_WRITE_TOKEN")).toBeInTheDocument();
    await user.click(main().getByRole("button", { name: "Connect to Project" }));
    let dlg = within(await screen.findByRole("dialog"));
    await pick(user, await dlg.findByRole("button", { name: "Project" }), "acme/storefront", ["acme/storefront"]);
    await user.click(dlg.getByRole("button", { name: "Connect" }));
    await screen.findByRole("main");
    expect(await main().findByText("acme/storefront")).toBeInTheDocument();
    expect(varsOf("se-2")).toContain("BLOB_STORE_ID");
    await user.click(main().getByRole("button", { name: "Actions for acme/storefront" }));
    await user.click(await screen.findByRole("menuitem", { name: "Edit prefix" }));
    dlg = within(await screen.findByRole("dialog"));
    const prefix = dlg.getByRole("textbox", { name: "Environment variable prefix" });
    await user.clear(prefix);
    await user.type(prefix, "files"); // what is typed becomes capitals
    expect(prefix).toHaveValue("FILES");
    await user.click(dlg.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(varsOf("se-2")).toEqual(expect.arrayContaining(["FILES_STORE_ID", "FILES_READ_WRITE_TOKEN"])));
    expect(varsOf("se-2")).not.toContain("BLOB_STORE_ID");
  });

  it("Projects: disconnecting asks and removes the variables", async () => {
    const user = userEvent.setup();
    openApp("/acme/stores/blob/st-1/projects");
    await screen.findByRole("main");
    await user.click(await main().findByRole("button", { name: "Actions for acme/docs-site" }));
    await user.click(await screen.findByRole("menuitem", { name: "Disconnect" }));
    const dlg = within(await screen.findByRole("dialog"));
    expect(dlg.getByText(/BLOB_STORE_ID and BLOB_READ_WRITE_TOKEN are removed/)).toBeInTheDocument();
    expect(varsOf("se-4")).toHaveLength(2);
    await user.click(dlg.getByRole("button", { name: "Disconnect" }));
    await waitFor(() => expect(varsOf("se-4")).toEqual([]));
    await screen.findByRole("main");
    expect(await main().findByText("Not connected to any project")).toBeInTheDocument();
  });

  it("Settings: rename, the ID with a copy button, rotate (asks), delete (two phrases)", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/stores/blob/st-1/settings");
    await screen.findByRole("main");
    const name = await main().findByRole("textbox", { name: "Store name" });
    expect(main().getAllByText("st-1").length).toBeGreaterThan(0);
    expect(main().getByRole("button", { name: "Copy store ID" })).toBeInTheDocument();
    const save = main().getAllByRole("button", { name: "Save" })[0]!;
    expect(save).toBeDisabled();
    await user.clear(name);
    await user.type(name, "docs");
    await user.click(save);
    await waitFor(() => expect(db.blob.stores[0]!.name).toBe("docs"));

    await user.click(main().getByRole("button", { name: "Rotate Credentials" }));
    let dlg = within(await screen.findByRole("dialog"));
    expect(dlg.getByText(/stops working immediately/)).toBeInTheDocument();
    await user.click(dlg.getByRole("button", { name: "Rotate" }));
    await waitFor(() => expect(db.blob.stores[0]!.token_rotated_at).not.toBeNull());
    await screen.findByRole("main");

    await user.click(await main().findByRole("button", { name: "Delete Store" }));
    dlg = within(await screen.findByRole("dialog"));
    expect(dlg.getByText(/acme\/docs-site \(production\)/)).toBeInTheDocument();
    const del = dlg.getByRole("button", { name: "Delete" });
    expect(del).toBeDisabled();
    await user.type(dlg.getByRole("textbox", { name: "Type docs to confirm" }), "docs");
    expect(del).toBeDisabled(); // both are needed
    await user.type(dlg.getByRole("textbox", { name: `Type ${DELETE_PHRASE} to confirm` }), DELETE_PHRASE);
    expect(del).toBeEnabled();
    await user.click(del);
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme/stores"));
    expect(db.blob.stores).toHaveLength(0);
    expect(varsOf("se-4")).toEqual([]);
  });

  it("Settings: a developer cannot rename, rotate or delete", async () => {
    openApp("/acme/stores/blob/st-1/settings", "developer");
    await screen.findByRole("main");
    expect(await main().findByRole("textbox", { name: "Store name" })).toBeDisabled();
    expect(main().getByRole("button", { name: "Rotate Credentials" })).toBeDisabled();
    expect(main().getByRole("button", { name: "Delete Store" })).toBeDisabled();
  });

  it("a viewer can look but not upload, create or connect", async () => {
    openApp("/acme/stores/blob/st-1", "viewer");
    await screen.findByRole("main");
    expect(await main().findByRole("button", { name: "Upload" })).toBeDisabled();
    expect(main().getByRole("button", { name: "New folder" })).toBeDisabled();
  });

  it("Observability → Blob: charts and a table of stores; a service shows its project's stores", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/observability/blob");
    await screen.findByRole("main");
    expect(await screen.findByRole("region", { name: "Operations" })).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "Data Transfer" })).toBeInTheDocument();
    await user.click(await main().findByText("docs-assets"));
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme/stores/blob/st-1"));
  });

  it("Observability → Blob under a service shows only its project's stores", async () => {
    openApp("/acme/p/p-1/s/se-1/observability/blob");
    await screen.findByRole("main");
    expect(await main().findByText("No blob stores are connected to this project.")).toBeInTheDocument();
  });

  it("Open in Observability goes to the Blob page", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/stores/blob/st-1");
    await screen.findByRole("main");
    await user.click(await main().findByRole("button", { name: "Open in Observability" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme/observability/blob"));
    fireEvent.scroll(window);
  });
});
