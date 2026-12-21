import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { openApp } from "../support/app";

const base = "/acme/p/p-1/s/se-1";
const list = async (name: string) => within(await screen.findByRole("list", { name }));
const row = (l: ReturnType<typeof within>, text: string) => l.getByText(text).closest("li")!;

describe("environment variables", () => {
  it("lists them by name, masks secrets and lets a config value be revealed", async () => {
    const user = userEvent.setup();
    openApp(`${base}/env`);
    const l = await list("Environment variables");
    expect(l.getAllByRole("listitem")).toHaveLength(4);
    expect(within(row(l, "DATABASE_URL")).getByText("Secret")).toBeInTheDocument();
    expect(l.getByTestId("value-DATABASE_URL")).toHaveTextContent("••••");
    expect(l.getByTestId("value-LOG_LEVEL")).toHaveTextContent("••••");
    await user.click(l.getByRole("button", { name: "Show LOG_LEVEL" }));
    expect(l.getByTestId("value-LOG_LEVEL")).toHaveTextContent("info");
    expect(l.queryByRole("button", { name: "Show DATABASE_URL" })).not.toBeInTheDocument(); // a secret has no eye
  });

  it("searches by name and filters by type", async () => {
    const user = userEvent.setup();
    openApp(`${base}/env`);
    await list("Environment variables");
    await user.type(screen.getByLabelText("Search variables"), "stripe");
    const l = await list("Environment variables");
    expect(l.getAllByRole("listitem")).toHaveLength(1);
    await user.clear(screen.getByLabelText("Search variables"));
    await user.click(screen.getByRole("radio", { name: "Config" }));
    expect((await list("Environment variables")).getAllByRole("listitem")).toHaveLength(2);
    await user.type(screen.getByLabelText("Search variables"), "zzz");
    expect(await screen.findByText("No variables match")).toBeInTheDocument();
  });

  it("adds a variable from the sheet", async () => {
    const user = userEvent.setup();
    openApp(`${base}/env`);
    await list("Environment variables");
    await user.click(screen.getByRole("button", { name: /Add$/ }));
    const sheet = await screen.findByRole("dialog", { name: "Add Environment Variable" });
    expect(within(sheet).queryByText("Project")).not.toBeInTheDocument(); // the page already says which service
    await user.click(within(sheet).getByRole("radio", { name: /Config/ }));
    await user.type(within(sheet).getByLabelText("Key"), "REGION");
    await user.type(within(sheet).getByLabelText("Value"), "eu-west");
    await user.click(within(sheet).getByRole("button", { name: "Save" }));
    const l = await list("Environment variables");
    await waitFor(() => expect(l.getAllByRole("listitem")).toHaveLength(5));
    expect(l.getByText("REGION")).toBeInTheDocument();
  });

  it("edits a secret by typing a new value, and removes a variable after a confirm", async () => {
    const user = userEvent.setup();
    openApp(`${base}/env`);
    const l = await list("Environment variables");
    await user.click(l.getByRole("button", { name: "Actions for DATABASE_URL" }));
    await user.click(await screen.findByRole("menuitem", { name: "Edit" }));
    const sheet = await screen.findByRole("dialog", { name: "Edit DATABASE_URL" });
    expect(within(sheet).getByLabelText("Key")).toHaveAttribute("readonly");
    const save = within(sheet).getByRole("button", { name: "Save" });
    expect(save).toBeDisabled(); // a secret's old value can't be read back
    await user.type(within(sheet).getByLabelText("Value"), "postgres://new");
    await user.click(save);
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "Edit DATABASE_URL" })).not.toBeInTheDocument());

    await user.click(l.getByRole("button", { name: "Actions for PORT" }));
    await user.click(await screen.findByRole("menuitem", { name: "Remove" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Remove" }));
    await waitFor(() => expect(l.queryByText("PORT")).not.toBeInTheDocument());
  });

  it("offers a redeploy when the running service has older values", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/s/se-3/env");
    const banner = await screen.findByText(/not applied yet/);
    await user.click(within(banner.closest("div")!).getByRole("button", { name: "Redeploy" }));
    await waitFor(() => expect(screen.queryByText(/not applied yet/)).not.toBeInTheDocument());
  });

  it("a viewer can read but not change", async () => {
    openApp(`${base}/env`, "viewer");
    await list("Environment variables");
    expect(screen.queryByRole("button", { name: /Add$/ })).not.toBeInTheDocument();
    await userEvent.click(screen.getByRole("button", { name: "Actions for PORT" }));
    expect(await screen.findByRole("menuitem", { name: "Copy Name" })).toBeInTheDocument();
    expect(screen.queryByRole("menuitem", { name: "Edit" })).not.toBeInTheDocument();
  });

  it("says so when there are none", async () => {
    openApp("/acme/p/p-2/s/se-4/env", undefined, (d) => { d.env["se-4"]!.vars = []; }); // the docs project starts with a blob store connected
    expect(await screen.findByText("No environment variables")).toBeInTheDocument();
  });
});

describe("domains", () => {
  it("lists the platform name and a custom domain waiting for DNS", async () => {
    openApp(`${base}/domains`);
    const l = await list("Domains");
    expect(l.getAllByRole("listitem")).toHaveLength(2);
    const platform = row(l, "api.storefront.acme.app");
    expect(within(platform).getByText("Platform")).toBeInTheDocument();
    expect(within(platform).getByRole("img", { name: "Verified" })).toBeInTheDocument();
    expect(within(platform).getByRole("link", { name: "Visit api.storefront.acme.app" })).toHaveAttribute("href", "https://api.storefront.acme.app");
    const custom = row(l, "api.acme.example");
    expect(within(custom).getByRole("img", { name: "Waiting for DNS" })).toBeInTheDocument();
    expect(within(custom).getByRole("button", { name: "Verify api.acme.example" })).toBeInTheDocument();
  });

  it("verifies on the second check (the mock's DNS takes a moment)", async () => {
    const user = userEvent.setup();
    openApp(`${base}/domains`);
    const l = await list("Domains");
    const verify = () => l.getByRole("button", { name: "Verify api.acme.example" });
    await user.click(verify());
    await waitFor(() => expect(verify()).not.toBeDisabled());
    expect(l.getByRole("img", { name: "Waiting for DNS" })).toBeInTheDocument();
    await user.click(verify());
    await waitFor(() => expect(l.queryByRole("button", { name: "Verify api.acme.example" })).not.toBeInTheDocument());
    expect(l.getAllByRole("img", { name: "Verified" })).toHaveLength(2);
  });

  it("shows the DNS records of a waiting domain from its menu", async () => {
    const user = userEvent.setup();
    openApp(`${base}/domains`);
    const l = await list("Domains");
    await user.click(l.getByRole("button", { name: "Actions for api.acme.example" }));
    await user.click(await screen.findByRole("menuitem", { name: "DNS Records" }));
    const sheet = await screen.findByRole("dialog", { name: "Verify api.acme.example" });
    expect(within(sheet).getByText("_transform-challenge.api.acme.example")).toBeInTheDocument();
    expect(within(sheet).getByText("edge.transform.example")).toBeInTheDocument();
  });

  it("adds a domain, which then waits for DNS", async () => {
    const user = userEvent.setup();
    openApp(`${base}/domains`);
    const l = await list("Domains");
    await user.click(screen.getByRole("button", { name: /Add Domain/ }));
    const sheet = await screen.findByRole("dialog", { name: "Add Domain" });
    await user.type(within(sheet).getByLabelText("Domain"), "app.acme.example");
    await user.click(within(sheet).getByRole("button", { name: "Add Domain" }));
    await within(await screen.findByRole("dialog", { name: "Verify app.acme.example" })).findByText(/_transform-challenge/);
    await user.click(screen.getByRole("button", { name: "Verify later" }));
    await waitFor(() => expect(l.getAllByRole("listitem")).toHaveLength(3));
  });

  it("removes a custom domain after a confirm; the platform name has no Remove", async () => {
    const user = userEvent.setup();
    openApp(`${base}/domains`);
    const l = await list("Domains");
    await user.click(l.getByRole("button", { name: "Actions for api.storefront.acme.app" }));
    expect(screen.queryByRole("menuitem", { name: "Remove" })).not.toBeInTheDocument();
    await user.keyboard("{Escape}");
    await user.click(l.getByRole("button", { name: "Actions for api.acme.example" }));
    await user.click(await screen.findByRole("menuitem", { name: "Remove" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Remove" }));
    await waitFor(() => expect(l.queryByText("api.acme.example")).not.toBeInTheDocument());
  });

  it("searches, and a developer cannot add", async () => {
    const user = userEvent.setup();
    openApp(`${base}/domains`, "developer");
    const l = await list("Domains");
    expect(screen.queryByRole("button", { name: /Add Domain/ })).not.toBeInTheDocument();
    await user.type(screen.getByLabelText("Search domains"), "storefront");
    expect(l.getAllByRole("listitem")).toHaveLength(1);
  });
});

describe("connect", () => {
  it("shows the address, the DNS records still to add, hooks and copyable commands", async () => {
    const user = userEvent.setup();
    openApp(`${base}/connect`);
    const addr = within(await screen.findByRole("region", { name: "Address" }));
    expect(addr.getByText("https://api.storefront.acme.app")).toBeInTheDocument();
    expect(addr.getByText("8000")).toBeInTheDocument();
    expect(addr.getByText("HTTP")).toBeInTheDocument();
    const dns = within(screen.getByRole("region", { name: "DNS records to add" }));
    expect(dns.getByText("_transform-challenge.api.acme.example")).toBeInTheDocument();
    const hooks = within(screen.getByRole("region", { name: "Deploy hooks" }));
    expect(hooks.getByText("ci")).toBeInTheDocument();

    const cmds = within(screen.getByRole("region", { name: "Commands" }));
    expect(cmds.getByText("curl -i https://api.storefront.acme.app/")).toBeInTheDocument();
    await user.click(cmds.getByRole("tab", { name: "Follow what it prints" }));
    expect(cmds.getByText("transform logs api --env production -f")).toBeInTheDocument();
  });

  it("hides deploy hooks from a viewer", async () => {
    openApp(`${base}/connect`, "viewer");
    await screen.findByRole("region", { name: "Address" });
    expect(screen.queryByRole("region", { name: "Deploy hooks" })).not.toBeInTheDocument();
  });

  it("a static site has no port", async () => {
    openApp("/acme/p/p-1/s/se-2/connect");
    const addr = within(await screen.findByRole("region", { name: "Address" }));
    expect(addr.getByText("Served from the edge")).toBeInTheDocument();
  });
});
