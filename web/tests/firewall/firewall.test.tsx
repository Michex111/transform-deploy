import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { mockFetch, resetMock, setMockRole } from "@/api/mock";
import { db } from "@/api/mock/data";
import { diffConfig, emptyConfig, hostError, hostMatches, ipError, ipIn, ruleError, type FwBots, type FwConfig, type FwRule, type FwState, type FwTraffic } from "@/lib/firewall";
import { openApp } from "../support/app";

const PATH = "/acme/p/p-1/s/se-1/firewall";
const U = "/api/v1/orgs/acme/service-envs/se-1/firewall";
const main = () => within(screen.getByRole("main"));
const at = Math.floor(Date.now() / 60_000) * 60;
const json = async <T,>(r: Response) => (await r.json()) as T;
const state = async () => json<FwState>(await mockFetch("GET", `${U}/config`));
const put = (c: FwConfig) => mockFetch("PUT", `${U}/config`, { config: c });
const rule = (o: Partial<FwRule> = {}): FwRule => ({ id: "x", name: "Rule X", description: "", conditions: [[{ id: "c", attr: "path", op: "eq", value: "/admin" }]], action: { action: "deny", params: {} }, enabled: true, ...o });

describe("firewall helpers", () => {
  it("checks addresses and ranges", () => {
    expect(ipError("203.0.113.7")).toBeUndefined();
    expect(ipError("10.0.0.0/8")).toBeUndefined();
    expect(ipError("300.1.1.1")).toBe("That is not an IPv4 address.");
    expect(ipError("10.0.0.0/4")).toBe("The range length must be between /8 and /32.");
    expect(ipError("")).toMatch(/Enter an IP address/);
    expect(ipError("1.2.3.4/24/8")).toMatch(/Enter an IP address/);
  });

  it("matches addresses against ranges and hosts against patterns", () => {
    expect(ipIn("10.1.0.0/16", "10.1.200.9")).toBe(true);
    expect(ipIn("10.1.0.0/16", "10.2.0.1")).toBe(false);
    expect(ipIn("203.0.113.7", "203.0.113.7")).toBe(true);
    expect(hostMatches("*", "a.b")).toBe(true);
    expect(hostMatches("*.example.com", "api.example.com")).toBe(true);
    expect(hostMatches("*.example.com", "example.org")).toBe(false);
    expect(hostError("*.example.com")).toBeUndefined();
    expect(hostError("not a host")).toMatch(/Use \*/);
  });

  it("names what is wrong with a rule", () => {
    expect(ruleError(rule())).toBeUndefined();
    expect(ruleError(rule({ name: " " }))).toBe("Give the rule a name.");
    expect(ruleError(rule({ conditions: [[{ id: "c", attr: "path", op: "eq", value: "" }]] }))).toMatch(/needs a value/);
    const rl = (p: Record<string, string>) => rule({ action: { action: "ratelimit", params: { requests: "100", window: "60", key: "ip", then: "deny", ...p } } });
    expect(ruleError(rl({}))).toBeUndefined();
    expect(ruleError(rl({ requests: "0" }))).toMatch(/requests must be a whole number/);
    expect(ruleError(rl({ window: "99999" }))).toMatch(/window must be between/);
    expect(ruleError(rl({ persist: "x" }))).toMatch(/keep-for/);
    expect(ruleError(rule({ action: { action: "redirect", params: { location: "nowhere", status: "302" } } }))).toMatch(/must start with/);
  });

  it("says what changed between live and draft", () => {
    const live: FwConfig = { ...emptyConfig(), rules: [rule({ id: "a", name: "A" }), rule({ id: "b", name: "B" })] };
    const d = (f: (c: FwConfig) => void) => { const c = JSON.parse(JSON.stringify(live)) as FwConfig; f(c); return diffConfig(live, c).map((x) => x.text); };
    expect(d(() => {})).toEqual([]);
    expect(d((c) => c.rules.push(rule({ id: "n", name: "N" })))).toEqual(["You created rule “N”"]);
    expect(d((c) => c.rules.pop())).toEqual(["You deleted rule “B”"]);
    expect(d((c) => (c.rules[0]!.enabled = false))).toEqual(["You disabled rule “A”"]);
    expect(d((c) => (c.rules[0]!.name = "A2"))).toEqual(["You updated rule “A2”"]);
    expect(d((c) => c.rules.reverse())).toEqual(["You changed the order of the rules"]);
    expect(d((c) => c.ip_blocks.push({ id: "i", ip: "1.2.3.4", host: "*", note: "" }))).toEqual(["You created IP Blocking Rule for host * on IP 1.2.3.4"]);
    expect(d((c) => { c.bots.protection = "challenge"; c.bots.ai = "deny"; })).toEqual(["You set Bot Protection to Challenge", "You set AI Bots to Deny"]);
  });
});

describe("mock firewall", () => {
  beforeEach(() => {
    localStorage.setItem("mock_session", "1");
    localStorage.removeItem("mock_role");
    resetMock();
  });

  it("stages a change in the draft, discards it, or publishes it with an audit trail", async () => {
    const s0 = await state();
    expect(s0.changes).toEqual([]);
    const draft = { ...s0.draft, ip_blocks: [...s0.draft.ip_blocks, { id: "ip-9", ip: "198.51.100.5", host: "*", note: "test" }] };
    const s1 = await json<FwState>(await put(draft));
    expect(s1.changes.map((c) => c.text)).toEqual(["You created IP Blocking Rule for host * on IP 198.51.100.5"]);
    expect(s1.live.ip_blocks).toHaveLength(1); // not live yet
    expect((await json<FwState>(await mockFetch("POST", `${U}/discard`))).changes).toEqual([]);
    await put(draft);
    const pub = await json<FwState>(await mockFetch("POST", `${U}/publish`));
    expect(pub.live.ip_blocks).toHaveLength(2);
    expect(pub.changes).toEqual([]);
    const audit = await json<{ items: { text: string; kind: string }[] }>(await mockFetch("GET", `${U}/audit?from=${at - 3600}&to=${at + 60}`));
    expect(audit.items.map((e) => e.text)).toEqual(expect.arrayContaining(["You created IP Blocking Rule for host * on IP 198.51.100.5", expect.stringMatching(/published 1 change/)]));
    expect((await mockFetch("POST", `${U}/publish`)).status).toBe(409);
    expect(db.audit.some((a) => a.action === "firewall.publish")).toBe(true);
  });

  it("refuses bad input and what the plan does not include", async () => {
    const s = await state();
    expect((await put({ ...s.draft, ip_blocks: [{ id: "i", ip: "nope", host: "*", note: "" }] })).status).toBe(400);
    expect((await put({ ...s.draft, rules: [rule({ name: "" })] })).status).toBe(400);
    db.planId = "hobby";
    const entries = (n: number) => Array.from({ length: n }, (_, i) => ({ id: `i${i}`, ip: `10.0.0.${i + 1}`, host: "*", note: "" }));
    expect((await put({ ...s.draft, ip_blocks: entries(10) })).status).toBe(200);
    const over = await put({ ...s.draft, ip_blocks: entries(11) });
    expect(over.status).toBe(409);
    expect(await over.json()).toMatchObject({ detail: "Your plan allows 10 IP blocks." });
    expect((await put({ ...s.draft, bypasses: entries(1) })).status).toBe(409);
  });

  it("needs developer to stage and admin to publish", async () => {
    const s = await state();
    const draft = { ...s.draft, ip_blocks: [...s.draft.ip_blocks, { id: "i", ip: "198.51.100.9", host: "*", note: "" }] };
    setMockRole("viewer");
    expect((await put(draft)).status).toBe(403);
    setMockRole("developer");
    expect((await put(draft)).status).toBe(200);
    expect((await mockFetch("POST", `${U}/publish`)).status).toBe(403);
    expect((await mockFetch("PUT", `${U}/attack-mode`, { enabled: true, hours: 1 })).status).toBe(403);
  });

  it("Attack Mode challenges visitors at once, for a while or until turned off", async () => {
    const traffic = async () => json<FwTraffic>(await mockFetch("GET", `${U}/traffic?from=${at - 7200}&to=${at}&group=rule`));
    expect((await traffic()).totals.challenged).toBe(0);
    expect((await mockFetch("PUT", `${U}/attack-mode`, { enabled: true, hours: 5 })).status).toBe(400);
    const on = await json<FwState>(await mockFetch("PUT", `${U}/attack-mode`, { enabled: true, hours: 1 }));
    expect(on.attack.enabled).toBe(true);
    expect(on.attack.until).not.toBeNull();
    expect((await traffic()).totals.challenged).toBeGreaterThan(10);
    const off = await json<FwState>(await mockFetch("PUT", `${U}/attack-mode`, { enabled: false }));
    expect(off.attack).toEqual({ enabled: false, until: null });
    expect((await traffic()).totals.challenged).toBe(0);
  });

  it("applies the live rules to the traffic, not the draft", async () => {
    const q = `from=${at - 12 * 3600}&to=${at}`;
    const t = await json<FwTraffic>(await mockFetch("GET", `${U}/traffic?${q}&group=ip&action=denied`));
    expect(t.groups.map((g) => g.key)).toContain("203.0.113.7"); // the seeded IP block
    expect(t.series.reduce((s, b) => s + b.allowed + b.denied + b.challenged + b.logged + b.rate_limited, 0)).toBe(Object.values(t.totals).reduce((a, b) => a + b, 0));
    const s = await state();
    await put({ ...s.draft, ip_blocks: [] }); // staged only
    const same = await json<FwTraffic>(await mockFetch("GET", `${U}/traffic?${q}&group=ip&action=denied`));
    expect(same.totals.denied).toBe(t.totals.denied);
    const byRule = await json<FwTraffic>(await mockFetch("GET", `${U}/traffic?${q}&group=rule&action=denied`));
    expect(byRule.groups.map((g) => g.key)).toEqual(expect.arrayContaining(["IP Blocking"]));
    expect((await mockFetch("GET", `${U}/traffic?group=nope`)).status).toBe(400);
  });

  it("summarizes bots, and lists and removes persistent actions", async () => {
    const b = await json<FwBots>(await mockFetch("GET", `${U}/bots?from=${at - 12 * 3600}&to=${at}`));
    expect(b.bot_requests).toBeGreaterThan(0);
    expect(b.verified.map((x) => x.name)).toContain("Googlebot");
    expect(b.unknown.map((x) => x.name)).toContain("ai_scraper");
    const list = await json<{ items: { id: string }[] }>(await mockFetch("GET", `${U}/persistent-actions?from=${at - 12 * 3600}&to=${at}`));
    expect(list.items).toHaveLength(3);
    expect((await mockFetch("DELETE", `${U}/persistent-actions/pa-1`)).status).toBe(204);
    expect((await mockFetch("DELETE", `${U}/persistent-actions/pa-1`)).status).toBe(404);
    expect((await mockFetch("GET", "/api/v1/orgs/acme/service-envs/nope/firewall/config")).status).toBe(404);
  });
});

describe("firewall pages", () => {
  it("overview: status, rule counts, the traffic chart and the enforced rules", async () => {
    openApp(PATH);
    await screen.findByRole("main");
    expect(await screen.findByText("Firewall is active")).toBeInTheDocument();
    expect(main().getByRole("link", { name: /Custom Rules/ })).toHaveAttribute("href", `${PATH}/rules`);
    expect(await screen.findByRole("region", { name: "Traffic" })).toBeInTheDocument();
    const rules = within(screen.getByRole("region", { name: "Rules" }));
    expect(await rules.findByText("Block scrapers")).toBeInTheDocument();
    expect(rules.getByText("IP Blocking")).toBeInTheDocument();
    expect(within(screen.getByLabelText("Panel", { selector: "div", exact: true })).getByRole("link", { name: "Overview" })).toHaveAttribute("aria-current", "page");
  });

  it("Add New shows how much of the plan each kind has used", async () => {
    const user = userEvent.setup();
    openApp(PATH);
    await screen.findByRole("main");
    await user.click(await main().findByRole("button", { name: /Add New/ }));
    expect(await screen.findByRole("menuitem", { name: /Rule\s*1 \/ 40/ })).toBeEnabled();
    expect(screen.getByRole("menuitem", { name: /Rate Limit\s*0 \/ 5/ })).toBeEnabled();
    expect(screen.getByRole("menuitem", { name: /IP Block\s*1 \/ 100/ })).toBeEnabled();
    expect(screen.getByRole("menuitem", { name: /System Bypass\s*0 \/ 10/ })).toBeEnabled();
  });

  it("on a plan without bypasses the menu says Upgrade to Pro and the button is disabled", async () => {
    const user = userEvent.setup();
    openApp(`${PATH}/rules`, undefined, (d) => { d.planId = "hobby"; });
    await screen.findByRole("main");
    await user.click(await main().findByRole("button", { name: /Add New/ }));
    expect(await screen.findByText("Upgrade to Pro")).toBeInTheDocument();
    expect(screen.getByRole("menuitem", { name: /System Bypass/ })).toHaveAttribute("data-disabled");
    await user.keyboard("{Escape}");
    expect(main().getByRole("button", { name: "Add Bypass Rule" })).toBeDisabled();
  });

  it("adding an IP block stages it: Review Changes (1), then Discard puts it back", async () => {
    const user = userEvent.setup();
    openApp(`${PATH}/rules`);
    await screen.findByRole("main");
    await user.click(await main().findByRole("button", { name: "Add IP" }));
    const dlg = within(await screen.findByRole("dialog"));
    await user.type(dlg.getByRole("textbox", { name: "IP Address or CIDR" }), "nope");
    await user.click(dlg.getByRole("button", { name: "Add IP Block Rule" }));
    expect(await dlg.findByRole("alert")).toHaveTextContent("That is not an IPv4 address.");
    const ip = dlg.getByRole("textbox", { name: "IP Address or CIDR" });
    await user.clear(ip);
    await user.type(ip, "198.51.100.0/24");
    await user.type(dlg.getByRole("textbox", { name: "Note" }), "scanner range");
    await user.click(dlg.getByRole("button", { name: "Add IP Block Rule" }));
    expect(await screen.findByLabelText("1 staged")).toBeInTheDocument();
    await screen.findByRole("main");
    expect(await main().findByText("198.51.100.0/24")).toBeInTheDocument();
    await user.click((await screen.findAllByRole("button", { name: /Review Changes/ }))[0]!);
    const review = within(await screen.findByRole("dialog"));
    expect(review.getByText("You created IP Blocking Rule for host * on IP 198.51.100.0/24")).toBeInTheDocument();
    await user.click(review.getByRole("button", { name: "Discard All Changes" }));
    await waitFor(() => expect(screen.queryByLabelText("1 staged")).not.toBeInTheDocument());
    await waitFor(() => expect(screen.queryByText("198.51.100.0/24")).not.toBeInTheDocument());
  });

  it("publishing makes it live and writes the audit log", async () => {
    const user = userEvent.setup();
    openApp(`${PATH}/rules`);
    await screen.findByRole("main");
    await user.click(await main().findByRole("button", { name: "Add IP" }));
    const dlg = within(await screen.findByRole("dialog"));
    await user.type(dlg.getByRole("textbox", { name: "IP Address or CIDR" }), "198.51.100.9");
    await user.click(dlg.getByRole("button", { name: "Add IP Block Rule" }));
    await user.click((await screen.findAllByRole("button", { name: /Review Changes/ }))[0]!);
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Publish" }));
    await waitFor(() => expect(screen.queryByLabelText("1 staged")).not.toBeInTheDocument());
    expect(db.firewall["se-1"]!.live.ip_blocks.map((e) => e.ip)).toContain("198.51.100.9");
  });

  it("adds a rule through the editor, which checks it first", async () => {
    const user = userEvent.setup();
    openApp(`${PATH}/rules?rule=new`);
    const dlg = within(await screen.findByRole("dialog"));
    expect(dlg.getByRole("heading", { name: "New Rule" })).toBeInTheDocument();
    expect(dlg.getByRole("button", { name: "Generate Rule" })).toBeDisabled();
    await user.click(dlg.getByRole("button", { name: "Add Rule" }));
    expect(await dlg.findByRole("alert")).toHaveTextContent(/needs a value/);
    await user.type(dlg.getByPlaceholderText(/e\.g\. \/api/), "/admin");
    const name = dlg.getByRole("textbox", { name: "Name" });
    await user.clear(name);
    await user.type(name, "Block admin");
    await user.click(dlg.getByRole("button", { name: "Add Rule" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(await main().findByText("Block admin")).toBeInTheDocument();
    expect(main().getByText("Request Path equals /admin")).toBeInTheDocument();
    expect(await screen.findByLabelText("1 staged")).toBeInTheDocument();
  });

  it("a rate limit asks for its numbers", async () => {
    const user = userEvent.setup();
    openApp(`${PATH}/rules?rule=new&kind=ratelimit&attr=path&value=/login`);
    const dlg = within(await screen.findByRole("dialog"));
    expect(dlg.getByRole("textbox", { name: "requests" })).toHaveValue("100");
    await user.clear(dlg.getByRole("textbox", { name: "requests" }));
    await user.type(dlg.getByRole("textbox", { name: "requests" }), "0");
    await user.click(dlg.getByRole("button", { name: "Add Rule" }));
    expect(await dlg.findByRole("alert")).toHaveTextContent("requests must be a whole number above zero");
  });

  it("toggles, reorders, duplicates and deletes a rule (each is a staged change)", async () => {
    const user = userEvent.setup();
    openApp(`${PATH}/rules?rule=new`);
    let dlg = within(await screen.findByRole("dialog"));
    await user.type(dlg.getByPlaceholderText(/e\.g\. \/api/), "/x");
    await user.click(dlg.getByRole("button", { name: "Add Rule" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    await user.click((await screen.findAllByRole("button", { name: /Review Changes/ }))[0]!);
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Publish" }));
    await waitFor(() => expect(screen.queryByLabelText("1 staged")).not.toBeInTheDocument());
    // two live rules now: "Block scrapers" then "New Rule"
    await user.click(await main().findByRole("switch", { name: "Enable Block scrapers" }));
    expect(await screen.findByLabelText("1 staged")).toBeInTheDocument();
    await user.click(main().getByRole("button", { name: "Move Block scrapers down" }));
    await user.click(await main().findByRole("button", { name: "Actions for New Rule" }));
    await user.click(await screen.findByRole("menuitem", { name: "Duplicate" }));
    expect(await main().findByText("New Rule (copy)")).toBeInTheDocument();
    await user.click(main().getByRole("button", { name: "Actions for New Rule (copy)" }));
    await user.click(await screen.findByRole("menuitem", { name: "Delete" }));
    await user.click(await screen.findByRole("button", { name: "Delete" }));
    await waitFor(() => expect(main().queryByText("New Rule (copy)")).not.toBeInTheDocument());
    await user.click((await screen.findAllByRole("button", { name: /Review Changes/ }))[0]!);
    dlg = within(await screen.findByRole("dialog"));
    expect(dlg.getByText("You disabled rule “Block scrapers”")).toBeInTheDocument();
    expect(dlg.getByText("You changed the order of the rules")).toBeInTheDocument();
    expect(dlg.queryByText(/copy/)).not.toBeInTheDocument(); // created and deleted in the same draft: nothing to publish
  });

  it("the Execution Order sheet lists the stages in order", async () => {
    const user = userEvent.setup();
    openApp(`${PATH}/rules`);
    await screen.findByRole("main");
    await user.click(await main().findByRole("button", { name: "View Execution Order" }));
    const sheet = within(await screen.findByRole("dialog"));
    const items = sheet.getAllByRole("listitem").map((li) => li.textContent);
    expect(items[0]).toMatch(/System Rules/);
    expect(items.findIndex((t) => /IP Blocking/.test(t!))).toBeLessThan(items.findIndex((t) => /Custom Firewall Rules/.test(t!)));
    expect(items.findIndex((t) => /Bot Management/.test(t!))).toBeGreaterThan(items.findIndex((t) => /Custom Firewall Rules/.test(t!)));
  });

  it("Attack Mode asks how long, applies at once, and shows on the overview", async () => {
    const user = userEvent.setup();
    openApp(PATH);
    await screen.findByRole("main");
    await user.click(await main().findByRole("button", { name: "More firewall actions" }));
    await user.click(await screen.findByRole("menuitem", { name: "Enable Attack Mode" }));
    const dlg = within(await screen.findByRole("dialog"));
    await user.click(dlg.getByRole("radio", { name: /6 hours/ }));
    await user.click(dlg.getByRole("button", { name: "Enable Attack Mode" }));
    await waitFor(() => expect(db.firewall["se-1"]!.attack.enabled).toBe(true));
    expect(await screen.findByText(/Attack Mode is on\./)).toBeInTheDocument();
  });

  it("a developer can stage but not publish; a viewer can only look", async () => {
    const user = userEvent.setup();
    openApp(`${PATH}/rules?rule=new`, "developer");
    const dlg = within(await screen.findByRole("dialog"));
    await user.type(dlg.getByPlaceholderText(/e\.g\. \/api/), "/y");
    await user.click(dlg.getByRole("button", { name: "Add Rule" }));
    await user.click((await screen.findAllByRole("button", { name: /Review Changes/ }))[0]!);
    expect(within(await screen.findByRole("dialog")).getByRole("button", { name: "Publish" })).toBeDisabled();
  });

  it("a viewer's buttons are disabled", async () => {
    openApp(`${PATH}/rules`, "viewer");
    await screen.findByRole("main");
    expect(await main().findByRole("button", { name: "Add IP" })).toBeDisabled();
    expect(main().getByRole("button", { name: "Add Rule" })).toBeDisabled();
    expect(await main().findByRole("switch", { name: "Enable Block scrapers" })).toBeDisabled();
  });

  it("traffic: cards of the biggest values, with a menu that starts a rule", async () => {
    const user = userEvent.setup();
    const router = openApp(`${PATH}/traffic`);
    await screen.findByRole("main");
    for (const t of ["Top IPs", "Top AS Names", "Top User Agents", "Top Request Paths", "Rules", "Top Hosts"]) expect(await screen.findByRole("region", { name: t })).toBeInTheDocument();
    const ips = within(screen.getByRole("region", { name: "Top IPs" }));
    await user.click((await ips.findAllByRole("button", { name: /^Actions for/ }))[0]!);
    await user.click(await screen.findByRole("menuitem", { name: "Add rule for this value" }));
    await waitFor(() => expect(router.state.location.pathname).toBe(`${PATH}/rules`));
    expect(router.state.location.search).toMatchObject({ rule: "new", attr: "ip" });
    const dlg = within(await screen.findByRole("dialog"));
    expect(dlg.getByRole("heading", { name: "New Rule" })).toBeInTheDocument();
    expect((dlg.getByPlaceholderText(/e\.g\. 203/) as HTMLInputElement).value).toMatch(/^\d+\.\d+\.\d+\.\d+$/);
  });

  it("traffic: the action buttons narrow the cards and go in the URL", async () => {
    const user = userEvent.setup();
    const router = openApp(`${PATH}/traffic`);
    await screen.findByRole("main");
    // The chart legend has a "Denied" button too once its data arrives; the action buttons are the first of them.
    await user.click((await main().findAllByRole("button", { name: "Denied" }))[0]!);
    await waitFor(() => expect(router.state.location.search).toMatchObject({ action: "denied" }));
    expect(main().getAllByRole("button", { name: "Denied" })[0]).toHaveAttribute("aria-pressed", "true");
  });

  it("bot management: the share of bot traffic, the lists, and Configure stages a setting", async () => {
    const user = userEvent.setup();
    openApp(`${PATH}/bot-management`);
    await screen.findByRole("main");
    const total = within(await screen.findByRole("region", { name: "Total Bot Traffic" }));
    expect(await total.findByText(/^\d+\.\d%$/)).toBeInTheDocument();
    expect(await within(screen.getByRole("region", { name: "Verified Bot Traffic" })).findByText("Googlebot")).toBeInTheDocument();
    expect(await within(screen.getByRole("region", { name: "Unknown Bot Traffic" })).findByText("ai_scraper")).toBeInTheDocument();
    await user.click(main().getByRole("button", { name: /Configure/ }));
    const sheet = within(await screen.findByRole("dialog"));
    // A menu opened from inside a sheet: pick with the keyboard (it is what a person without a mouse does, too).
    sheet.getByRole("button", { name: "Bot Protection" }).focus();
    await user.keyboard("{Enter}");
    await screen.findByRole("menuitem", { name: "Challenge" });
    await user.keyboard("{ArrowDown}{ArrowDown}{Enter}");
    await waitFor(() => expect(sheet.getByRole("button", { name: "Bot Protection" })).toHaveTextContent("Challenge"));
    await user.click(sheet.getByRole("button", { name: "Save" }));
    expect(await screen.findByLabelText("1 staged")).toBeInTheDocument();
  });

  it("audit log: filters by event type", async () => {
    const user = userEvent.setup();
    const router = openApp(`${PATH}/audit-log?range=3d`);
    await screen.findByRole("main");
    expect(await main().findByText("You created IP Blocking Rule for host * on IP 203.0.113.7")).toBeInTheDocument();
    await user.click(main().getByRole("button", { name: "Event type" }));
    await user.click(await screen.findByRole("menuitem", { name: "Publish" }));
    await waitFor(() => expect(router.state.location.search).toMatchObject({ kind: "publish" }));
    await waitFor(() => expect(main().queryByText(/IP Blocking Rule/)).not.toBeInTheDocument());
    expect(await main().findByText(/published 1 change/)).toBeInTheDocument();
  });

  it("persistent actions: lists, filters and removes", async () => {
    const user = userEvent.setup();
    openApp(`${PATH}/persistent-actions`);
    await screen.findByRole("main");
    expect(await main().findByText("54.183.149.10")).toBeInTheDocument();
    expect(main().getByText("18.46.211.77")).toBeInTheDocument();
    await user.click(main().getAllByRole("button", { name: "Action" }).find((b) => b.hasAttribute("aria-haspopup"))!);
    await user.click(await screen.findByRole("menuitem", { name: "Challenge" }));
    await waitFor(() => expect(main().queryByText("54.183.149.10")).not.toBeInTheDocument());
    expect(main().getByText("18.46.211.77")).toBeInTheDocument();
    await user.click(main().getByRole("button", { name: "Actions for 18.46.211.77" }));
    await user.click(await screen.findByRole("menuitem", { name: "Remove" }));
    await waitFor(() => expect(main().queryByText("18.46.211.77")).not.toBeInTheDocument());
    expect(await main().findByText("No persistent actions")).toBeInTheDocument();
  });
});
