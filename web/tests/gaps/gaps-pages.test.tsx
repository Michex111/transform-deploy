import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { db } from "@/api/mock/data";
import { openApp } from "../support/app";

const main = () => within(screen.getByRole("main"));
const ready = async () => (await screen.findByRole("main"), main());
type U = ReturnType<typeof userEvent.setup>;
/** Open a Select with the keyboard and choose by position: a mouse click does not reach a menu opened inside a popover in jsdom. */
async function pick(user: U, button: HTMLElement, name: string, steps: number) {
  button.focus();
  await user.keyboard("{Enter}");
  await screen.findByRole("menuitem", { name });
  await user.keyboard("{ArrowDown}".repeat(steps) + "{Enter}");
}

describe("sandbox environment tab", () => {
  it("shows the variables, hides a secret's value, and saves edits without losing the secret", async () => {
    const user = userEvent.setup();
    openApp("/acme/sandboxes/sb-1?tab=env");
    await ready();
    const name = await main().findByRole("textbox", { name: "Variable name 1" });
    expect(name).toHaveValue("NODE_ENV");
    expect(main().getByLabelText("Variable value 1")).toHaveValue("development");
    const secret = main().getByLabelText("Variable value 2");
    expect(secret).toHaveValue("");
    expect(secret).toHaveAttribute("type", "password");
    expect(secret).toHaveAttribute("placeholder", "Unchanged");
    expect(main().getByRole("button", { name: "Save" })).toBeDisabled();

    await user.clear(main().getByLabelText("Variable value 1"));
    await user.type(main().getByLabelText("Variable value 1"), "test");
    await user.click(main().getByRole("button", { name: "Add variable" }));
    await user.type(main().getByLabelText("Variable name 3"), "FEATURE");
    await user.type(main().getByLabelText("Variable value 3"), "on");
    await user.click(main().getByRole("button", { name: "Save" }));
    await waitFor(() => expect(db.sandbox.env["sb-1"]!.map((v) => `${v.key}=${v.value}`)).toEqual(["NODE_ENV=test", "API_TOKEN=s3cr3t-value", "FEATURE=on"]));
    expect(await main().findByRole("textbox", { name: "Variable name 3" })).toHaveValue("FEATURE");
    expect(main().getByRole("button", { name: "Save" })).toBeDisabled(); // back to what is saved
  });

  it("a bad or repeated name is explained and cannot be saved", async () => {
    const user = userEvent.setup();
    openApp("/acme/sandboxes/sb-1?tab=env");
    await ready();
    await user.click(await main().findByRole("button", { name: "Add variable" }));
    await user.type(main().getByLabelText("Variable name 3"), "NODE_ENV");
    expect(await main().findByRole("alert")).toHaveTextContent("NODE_ENV is listed twice");
    expect(main().getByRole("button", { name: "Save" })).toBeDisabled();
    await user.click(main().getByRole("button", { name: "Discard" }));
    expect(main().queryByLabelText("Variable name 3")).not.toBeInTheDocument();
  });

  it("removing a row removes the variable", async () => {
    const user = userEvent.setup();
    openApp("/acme/sandboxes/sb-1?tab=env");
    await ready();
    await user.click(await main().findByRole("button", { name: "Remove variable 1" }));
    await user.click(main().getByRole("button", { name: "Save" }));
    await waitFor(() => expect(db.sandbox.env["sb-1"]!.map((v) => v.key)).toEqual(["API_TOKEN"]));
  });

  it("pasting .env text into a name fills several rows, marking likely secrets", async () => {
    const user = userEvent.setup();
    openApp("/acme/sandboxes/sb-2?tab=env");
    await ready();
    await user.click(await main().findByRole("button", { name: "Add variable" }));
    await user.click(main().getByLabelText("Variable name 1"));
    await user.paste("# comment\nREGION=eu\nSTRIPE_SECRET_KEY=sk_test_1\n");
    expect(main().getByLabelText("Variable name 1")).toHaveValue("REGION");
    expect(main().getByLabelText("Variable name 2")).toHaveValue("STRIPE_SECRET_KEY");
    expect(main().getByLabelText("Variable value 2")).toHaveAttribute("type", "password");
    expect(main().getByRole("switch", { name: "Secret 2" })).toBeChecked();
    expect(main().getByRole("switch", { name: "Secret 1" })).not.toBeChecked();
  });

  it("a viewer can read but not edit", async () => {
    openApp("/acme/sandboxes/sb-1?tab=env", "viewer");
    await ready();
    expect(await main().findByLabelText("Variable name 1")).toBeDisabled();
    expect(main().getByRole("button", { name: "Add variable" })).toBeDisabled();
  });

  it("Create Sandbox can set variables at the start", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/sandboxes");
    await ready();
    await user.click(await main().findByRole("button", { name: "Create Sandbox" }));
    const sheet = within(await screen.findByRole("dialog", { name: "Create Sandbox" }));
    await user.type(sheet.getByRole("textbox", { name: "Name" }), "with-vars");
    await user.click(sheet.getByRole("button", { name: "Add variable" }));
    await user.type(sheet.getByLabelText("Variable name 1"), "MODE");
    await user.type(sheet.getByLabelText("Variable value 1"), "fast");
    await user.click(sheet.getByRole("button", { name: "Create Sandbox" }));
    await waitFor(() => expect(router.state.location.pathname).toMatch(/\/acme\/sandboxes\/sb-3$/));
    expect(db.sandbox.env["sb-3"]).toEqual([{ key: "MODE", value: "fast", secret: false }]);
  });

  it("the Create Sandbox timeouts stop at the plan's longest", async () => {
    const user = userEvent.setup();
    openApp("/acme/sandboxes", undefined, (d) => { d.planId = "hobby"; d.sandbox.items.forEach((s) => (s.status = "stopped")); });
    await ready();
    await user.click(await main().findByRole("button", { name: "Create Sandbox" }));
    const sheet = within(await screen.findByRole("dialog", { name: "Create Sandbox" }));
    const timeout = sheet.getByRole("button", { name: "Timeout" });
    timeout.focus();
    await user.keyboard("{Enter}");
    await waitFor(() => expect(screen.getAllByRole("menuitem").map((m) => m.textContent)).toEqual(["5 minutes", "15 minutes", "30 minutes", "1 hour"])); // once the plan has loaded
  });
});

describe("extend and agent prompt", () => {
  it("Extend adds time, and says so", async () => {
    const user = userEvent.setup();
    openApp("/acme/sandboxes/sb-1");
    await ready();
    const before = Date.parse(db.sandbox.items[0]!.expires_at);
    await user.click(await main().findByRole("button", { name: /Extend/ }));
    await user.click(await screen.findByRole("menuitem", { name: "Add 15 minutes" }));
    await waitFor(() => expect(Date.parse(db.sandbox.items[0]!.expires_at)).toBe(before + 15 * 60_000));
  });

  it("an option past the plan's longest is off", async () => {
    const user = userEvent.setup();
    openApp("/acme/sandboxes/sb-1", undefined, (d) => void (d.planId = "hobby"));
    await ready();
    await user.click(await main().findByRole("button", { name: /Extend/ }));
    expect(await screen.findByRole("menuitem", { name: "Add 15 minutes" })).toHaveAttribute("aria-disabled", "true");
    expect(screen.getByRole("menuitem", { name: "Add 1 hour" })).toHaveAttribute("aria-disabled", "true");
  });

  it("a stopped sandbox cannot be extended", async () => {
    openApp("/acme/sandboxes/sb-2");
    await ready();
    expect(await main().findByRole("button", { name: /Extend/ })).toBeDisabled();
  });

  it("Copy Prompt for Agent puts the sandbox's details on the clipboard", async () => {
    const user = userEvent.setup();
    openApp("/acme/sandboxes/sb-1");
    await ready();
    await user.click(await main().findByRole("button", { name: "More sandbox actions" }));
    await user.click(await screen.findByRole("menuitem", { name: /Copy Prompt for Agent/ }));
    const text = await navigator.clipboard.readText();
    expect(text).toContain("transform sandbox shell sb-1");
    expect(text).not.toContain("s3cr3t-value");
  });

  it("Get Started has its own prompt for agents", async () => {
    const user = userEvent.setup();
    openApp("/acme/sandboxes", undefined, (d) => void (d.sandbox.items = []));
    await ready();
    await user.click(await main().findByRole("button", { name: "Copy Prompt for Agent" }));
    expect(await navigator.clipboard.readText()).toContain("transform sandbox create");
  });
});

describe("firewall", () => {
  const PATH = "/acme/p/p-1/s/se-1/firewall";

  it("overview: the alerts card lists this service's alerts, and Configure opens the new-alert sheet", async () => {
    const user = userEvent.setup();
    const router = openApp(PATH);
    await ready();
    const card = within(await screen.findByRole("region", { name: "Alerts" }));
    expect(await card.findByText("High 5xx count")).toBeInTheDocument();
    expect(card.getByText("OK")).toBeInTheDocument();
    await user.click(card.getByRole("button", { name: "Configure alerts" }));
    await waitFor(() => expect(router.state.location.pathname).toBe(`${PATH.replace("firewall", "observability")}/alerts`));
    expect(await screen.findByRole("dialog", { name: "Create Alert" })).toBeInTheDocument();
  });

  it("overview: no alerts, or no plan for them, says so", async () => {
    openApp(PATH, undefined, (d) => void (d.alerts = []));
    await ready();
    const card = within(await screen.findByRole("region", { name: "Alerts" }));
    expect(await card.findByText("No alerts")).toBeInTheDocument();
    expect(card.getByRole("button", { name: "Configure alerts" })).toBeEnabled();
  });

  it("overview on Hobby: Configure alerts is off", async () => {
    openApp(PATH, undefined, (d) => { d.planId = "hobby"; d.alerts = []; });
    await ready();
    const card = within(await screen.findByRole("region", { name: "Alerts" }));
    await waitFor(() => expect(card.getByRole("button", { name: "Configure alerts" })).toBeDisabled());
  });

  it("traffic: Add Filter narrows every card, shows a pill, and Clear all brings everything back", async () => {
    const user = userEvent.setup();
    const router = openApp(`${PATH}/traffic`);
    await ready();
    await user.click(await main().findByRole("button", { name: "Add Filter" }));
    const pop = within(await screen.findByRole("dialog"));
    await pick(user, pop.getByRole("button", { name: "Filter by" }), "Country", 5);
    await user.type(pop.getByRole("textbox", { name: "Value" }), "US");
    await user.click(pop.getByRole("button", { name: "Apply" }));
    await waitFor(() => expect(router.state.location.search).toMatchObject({ filter: "country:US" }));
    const pill = await main().findByRole("button", { name: "Remove filter Country: US" });
    expect(pill).toBeInTheDocument();
    await user.click(main().getByRole("button", { name: "Clear all" }));
    await waitFor(() => expect(router.state.location.search).not.toHaveProperty("filter"));
    expect(main().queryByRole("button", { name: /Remove filter/ })).not.toBeInTheDocument();
  });

  it("traffic: a filter in the URL is applied and a pill removes it", async () => {
    const user = userEvent.setup();
    const router = openApp(`${PATH}/traffic?filter=${encodeURIComponent("country:ZZ")}`);
    await ready();
    expect(await main().findAllByText("No traffic in this time range")).not.toHaveLength(0); // nothing is from ZZ
    await user.click(main().getByRole("button", { name: "Remove filter Country: ZZ" }));
    await waitFor(() => expect(router.state.location.search).not.toHaveProperty("filter"));
    expect((await main().findAllByText(/^\d{1,3}(\.\d+){3}$/, undefined, { timeout: 4000 })).length).toBeGreaterThan(0); // an IP is back in Top IPs
  });
});

describe("storage", () => {
  it("the stores page has a Type filter", async () => {
    const user = userEvent.setup();
    openApp("/acme/stores");
    await ready();
    expect(await main().findByText("docs-assets")).toBeInTheDocument();
    await pick(user, main().getByRole("button", { name: "Type" }), "Blob", 1);
    expect(main().getByRole("button", { name: "Type" })).toHaveTextContent("Blob");
    expect(main().getByText("docs-assets")).toBeInTheDocument(); // a Blob store is still listed
  });

  it("Upload has a menu with files and folder", async () => {
    const user = userEvent.setup();
    openApp("/acme/stores/blob/st-1");
    await ready();
    await user.click(await main().findByRole("button", { name: "More upload options" }));
    expect(await screen.findByRole("menuitem", { name: "Upload files" })).toBeInTheDocument();
    expect(screen.getByRole("menuitem", { name: "Upload folder" })).toBeInTheDocument();
  });

  it("uploading a folder keeps its structure under where you are", async () => {
    const user = userEvent.setup();
    openApp("/acme/stores/blob/st-1?prefix=images/");
    await ready();
    await main().findByText("hero.png");
    const file = (name: string, rel: string) => Object.defineProperty(new File(["x"], name, { type: "text/plain" }), "webkitRelativePath", { value: rel });
    await user.upload(main().getByLabelText("Upload folder"), [file("index.html", "site/index.html"), file("a.css", "site/css/a.css")]);
    await waitFor(() => expect(db.blob.stores[0]!.objects.map((o) => o.pathname)).toEqual(expect.arrayContaining(["images/site/index.html", "images/site/css/a.css"])));
  });
});

describe("daemons", () => {
  it("the range changes what Restarts counts", async () => {
    const router = openApp("/acme/p/p-1/daemons");
    const prod = (await (await ready()).findByText("· production")).closest("tr")!;
    await waitFor(() => expect(within(prod).getAllByRole("cell").at(-1)).toHaveTextContent("1"));
    await router.navigate({ to: "/acme/p/p-1/daemons", search: { range: "7d" } as never });
    await waitFor(() => expect(within(main().getByText("· production").closest("tr")!).getAllByRole("cell").at(-1)).toHaveTextContent("3"));
  });

  it("has a time range control", async () => {
    openApp("/acme/p/p-1/daemons");
    await ready();
    expect(await main().findByRole("button", { name: "Time range" })).toBeInTheDocument();
  });
});

describe("analytics UTM card", () => {
  it("shows UTM Parameters with a tab for each, and a click filters", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/p/p-1/s/se-2/analytics");
    await ready();
    const card = within(await screen.findByRole("region", { name: "UTM Parameters" }));
    for (const t of ["Source", "Medium", "Campaign", "Term", "Content"]) expect(card.getByRole("tab", { name: t })).toBeInTheDocument();
    const first = (await card.findAllByText(/^(newsletter|twitter|producthunt)$/))[0]!;
    await user.click(first);
    await waitFor(() => expect(String(router.state.location.search.filter)).toContain("utm_source:"));
    expect(await main().findByRole("button", { name: /Remove filter UTM Source/ })).toBeInTheDocument();
    await user.click(card.getByRole("tab", { name: "Campaign" }));
    expect((await card.findAllByText(/^(launch|spring-sale)$/)).length).toBeGreaterThan(0);
  });
});
