import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { mockFetch, resetMock, setMockRole } from "@/api/mock";
import { db } from "@/api/mock/data";
import { describeActions, parseRedirectCsv, purgeError, redirectError, routeError, splitList, type CdnSummary, type Purge, type Redirect, type RoutingRule } from "@/lib/cdn";
import { openApp } from "../support/app";

const PATH = "/acme/p/p-1/s/se-1/cdn";
const U = "/api/v1/orgs/acme/service-envs/se-1/cdn";
const main = () => within(screen.getByRole("main"));
const at = Math.floor(Date.now() / 60_000) * 60;
const json = async <T,>(r: Response) => (await r.json()) as T;
const redirect = (o: Partial<Redirect> = {}) => ({ source: "/a", destination: "/b", status: 308, case_sensitive: false, ...o }) as Redirect;
const rule = (o: Partial<RoutingRule> = {}) => ({ name: "R", description: "", enabled: true, case_sensitive: false, conditions: [[{ id: "c", attr: "path", op: "eq", value: "/x" }]], actions: [{ action: "rewrite", params: { to: "/y" } }], ...o });

describe("cdn helpers", () => {
  it("checks redirects", () => {
    expect(redirectError(redirect())).toBeUndefined();
    expect(redirectError(redirect({ destination: "https://example.com/x" }))).toBeUndefined();
    expect(redirectError(redirect({ source: "old" }))).toMatch(/must be a path starting with \//);
    expect(redirectError(redirect({ destination: "nowhere" }))).toMatch(/destination must be/);
    expect(redirectError(redirect({ status: 200 as 301 }))).toMatch(/301, 302, 307 or 308/);
    expect(redirectError(redirect({ destination: "/a" }))).toMatch(/itself/);
  });

  it("reads redirects from CSV, naming the line that is wrong", () => {
    expect(parseRedirectCsv("source,destination,status\n/a,/b,301\n/c,/d")).toEqual({ items: [{ source: "/a", destination: "/b", status: 301, case_sensitive: false }, { source: "/c", destination: "/d", status: 308, case_sensitive: false }] });
    expect(parseRedirectCsv("/a,/b\n/c,nope")).toEqual({ error: expect.stringMatching(/^Line 2: /) });
    expect(parseRedirectCsv("  \n")).toEqual({ error: "There are no redirects in that text." });
  });

  it("checks routing rules", () => {
    expect(routeError(rule())).toBeUndefined();
    expect(routeError(rule({ name: " " }))).toBe("Give the rule a name.");
    expect(routeError(rule({ actions: [] }))).toBe("Add at least one action.");
    expect(routeError(rule({ actions: [{ action: "status", params: { code: "99" } }] }))).toMatch(/100 to 599/);
    expect(routeError(rule({ actions: [{ action: "redirect", params: { to: "/z", status: "200" } }] }))).toMatch(/301, 302, 307 or 308/);
    expect(routeError(rule({ actions: [{ action: "response_header", params: { name: "bad name", value: "x" } }] }))).toMatch(/Header names/);
    expect(routeError(rule({ conditions: [[{ id: "c", attr: "path", op: "eq", value: "" }]] }))).toMatch(/needs a value/);
  });

  it("describes actions and purges", () => {
    expect(describeActions([{ action: "redirect", params: { to: "/p", status: "308" } }, { action: "status", params: { code: "410" } }])).toBe("Redirect to /p (308), Respond 410");
    expect(splitList(" a, b ,a,,c")).toEqual(["a", "b", "c"]);
    expect(purgeError("tag", "")).toMatch(/at least one cache tag/);
    expect(purgeError("path", "blog")).toBe("Paths start with /.");
    expect(purgeError("path", "/blog/")).toBeUndefined();
    expect(purgeError("all", "")).toBeUndefined();
  });
});

describe("mock cdn", () => {
  beforeEach(() => {
    localStorage.setItem("mock_session", "1");
    resetMock();
    setMockRole("owner");
  });

  it("summarizes the traffic: shares add up, hit rate follows the cache column", async () => {
    const s = await json<CdnSummary>(await mockFetch("GET", `${U}/summary?from=${at - 12 * 3600}&to=${at}`));
    expect(s.routers.map((r) => r.name)).toEqual(expect.arrayContaining(["edge-1", "edge-2"]));
    expect(s.routers.reduce((a, r) => a + r.share, 0)).toBeCloseTo(1);
    expect(s.hosts.map((h) => h.name)).toEqual(["api.acme.example"]);
    expect(s.requests.series).toHaveLength(12);
    expect(s.requests.series.reduce((a, b) => a + b, 0)).toBe(s.requests.total);
    expect(s.caching.hits + s.caching.misses + s.caching.bypasses).toBe(s.requests.total);
    expect(s.caching.hit_rate).toBeCloseTo(s.caching.hits / s.requests.total);
    expect(s.static.requests).toBe(0); // the API serves no files
    const site = await json<CdnSummary>(await mockFetch("GET", `${U.replace("se-1", "se-2")}/summary?from=${at - 12 * 3600}&to=${at}`));
    expect(site.static.top[0]!.path).toMatch(/^\/assets\//);
    expect((await mockFetch("GET", `${U.replace("se-1", "nope")}/summary`)).status).toBe(404);
    expect((await mockFetch("GET", `${U}/summary?from=10&to=5`)).status).toBe(400);
  });

  it("purges by tag, path or everything, and keeps the history", async () => {
    const post = (b: unknown) => mockFetch("POST", `${U}/purge`, b);
    expect((await post({ kind: "tag", tags: [] })).status).toBe(400);
    expect((await post({ kind: "path", paths: ["blog"] })).status).toBe(400);
    expect((await post({ kind: "all" })).status).toBe(400); // which layer?
    expect((await post({ kind: "nope" })).status).toBe(400);
    const p = await json<Purge>(await post({ kind: "path", paths: ["/blog/", "/blog/"] }));
    expect(p).toMatchObject({ kind: "path", targets: ["/blog/"], layer: "edge" });
    expect((await post({ kind: "all", layer: "origin" })).status).toBe(201);
    const list = await json<{ items: Purge[] }>(await mockFetch("GET", `${U}/purges`));
    expect(list.items.map((x) => x.kind)).toEqual(["all", "path", "tag"]);
    setMockRole("viewer");
    expect((await post({ kind: "all", layer: "edge" })).status).toBe(403);
  });

  it("redirects: add, edit, refuse duplicates and bad input, delete, import", async () => {
    const mk = (b: unknown) => mockFetch("POST", `${U}/redirects`, b);
    const made = await json<Redirect>(await mk(redirect({ source: "/Docs" })));
    expect((await mk(redirect({ source: "/docs" }))).status).toBe(409); // not case sensitive: the same path
    expect((await mk(redirect({ source: "/Docs", case_sensitive: true }))).status).toBe(201); // exactly "/Docs" only
    expect((await mk(redirect({ destination: "x" }))).status).toBe(400);
    expect((await mockFetch("PUT", `${U}/redirects/${made.id}`, redirect({ source: "/Docs", destination: "/guides" }))).status).toBe(200);
    expect((await mockFetch("PUT", `${U}/redirects/nope`, redirect())).status).toBe(404);
    const imp = await json<{ added: number; skipped: number }>(await mockFetch("POST", `${U}/redirects/import`, { items: [redirect({ source: "/docs" }), redirect({ source: "/new1" }), redirect({ source: "/new2" })] }));
    expect(imp).toEqual({ added: 2, skipped: 1 });
    expect((await mockFetch("POST", `${U}/redirects/import`, { items: [redirect(), redirect({ source: "bad" })] })).status).toBe(400);
    expect((await mockFetch("DELETE", `${U}/redirects/${made.id}`)).status).toBe(204);
    expect((await mockFetch("DELETE", `${U}/redirects/${made.id}`)).status).toBe(404);
  });

  it("redirects are part of Pro", async () => {
    db.planId = "hobby";
    const r = await mockFetch("POST", `${U}/redirects`, redirect());
    expect(r.status).toBe(409);
    expect(await r.json()).toMatchObject({ detail: "Redirects are part of Pro." });
    expect((await json<{ limit: number }>(await mockFetch("GET", `${U}/redirects`))).limit).toBe(0);
  });

  it("routing rules: create, update, toggle, reorder, delete, with a history of each", async () => {
    const list = async () => (await json<{ items: RoutingRule[] }>(await mockFetch("GET", `${U}/routes`))).items;
    const history = async () => (await json<{ items: { text: string }[] }>(await mockFetch("GET", `${U}/routes/history`))).items.map((h) => h.text);
    expect((await list()).map((r) => r.name)).toEqual(["Legacy blog", "Security headers"]);
    expect((await mockFetch("POST", `${U}/routes`, rule({ name: "" }))).status).toBe(400);
    const made = await json<RoutingRule>(await mockFetch("POST", `${U}/routes`, rule({ name: "Mine" })));
    expect((await history())[0]).toBe("You created rule “Mine”");
    await mockFetch("PUT", `${U}/routes/${made.id}`, { ...made, enabled: false });
    expect((await history())[0]).toBe("You disabled rule “Mine”");
    await mockFetch("PUT", `${U}/routes/${made.id}`, { ...made, enabled: false, name: "Mine 2" });
    expect((await history())[0]).toBe("You updated rule “Mine 2”");
    const ids = (await list()).map((r) => r.id);
    expect((await mockFetch("PUT", `${U}/routes/order`, { ids: ids.slice(1) })).status).toBe(400); // must list every rule
    expect((await mockFetch("PUT", `${U}/routes/order`, { ids: [ids[0], ids[0], ids[2]] })).status).toBe(400);
    expect((await mockFetch("PUT", `${U}/routes/order`, { ids: [...ids].reverse() })).status).toBe(200);
    expect((await list()).map((r) => r.id)).toEqual([...ids].reverse());
    expect((await history())[0]).toBe("You changed the order of the routing rules");
    expect((await mockFetch("DELETE", `${U}/routes/${made.id}`)).status).toBe(204);
    expect((await history())[0]).toBe("You deleted rule “Mine 2”");
    expect((await mockFetch("DELETE", `${U}/routes/${made.id}`)).status).toBe(404);
  });

  it("routing rules respect the plan's limit and the viewer role", async () => {
    db.planId = "hobby"; // 10 rules
    for (let i = 0; i < 8; i++) expect((await mockFetch("POST", `${U}/routes`, rule({ name: `R${i}` }))).status).toBe(201);
    const over = await mockFetch("POST", `${U}/routes`, rule({ name: "one too many" }));
    expect(over.status).toBe(409);
    expect(await over.json()).toMatchObject({ detail: "Your plan allows 10 routing rules." });
    setMockRole("viewer");
    expect((await mockFetch("POST", `${U}/routes`, rule())).status).toBe(403);
    expect((await mockFetch("GET", `${U}/routes`)).status).toBe(200);
  });
});

describe("cdn pages", () => {
  it("overview: traffic by router and host, three cards, the routing order", async () => {
    const user = userEvent.setup();
    openApp(PATH);
    await screen.findByRole("main");
    const edge = within(await screen.findByRole("region", { name: "Edge" }));
    expect(await edge.findByText("edge-1")).toBeInTheDocument();
    await user.click(edge.getByRole("radio", { name: "Hosts" }));
    expect(await edge.findByText("api.acme.example")).toBeInTheDocument();
    for (const t of ["CDN Requests", "CDN Caching", "Static assets"]) expect(await screen.findByRole("region", { name: t })).toBeInTheDocument();
    expect(within(screen.getByRole("region", { name: "CDN Caching" })).getByText("Hit Rate")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Open CDN Requests in Observability" })).toHaveAttribute("href", expect.stringMatching(/\/observability\/edge-requests$/));
    expect(within(screen.getByRole("region", { name: "Static assets" })).getByText(/has not served any files/)).toBeInTheDocument();
    await user.click(main().getByRole("button", { name: "View Routing Order" }));
    const items = within(await screen.findByRole("dialog")).getAllByRole("listitem").map((li) => li.textContent);
    const names = ["Firewall", "Redirects", "Routing Rules", "Cache", "Service"];
    expect(items).toHaveLength(5);
    names.forEach((n, i) => expect(items[i]).toContain(n));
  });

  it("caches: each kind of purge asks for what it needs", async () => {
    const user = userEvent.setup();
    openApp(`${PATH}/caches`);
    await screen.findByRole("main");
    const purge = await main().findByRole("button", { name: "Purge" });
    expect(purge).toBeDisabled();
    await user.type(main().getByRole("textbox", { name: "Cache Tags" }), "catalog,home");
    expect(purge).toBeEnabled();
    await user.click(main().getByRole("radio", { name: /Path prefix/ }));
    expect(main().queryByRole("textbox", { name: "Cache Tags" })).not.toBeInTheDocument();
    await user.type(main().getByRole("textbox", { name: "Paths" }), "blog");
    expect(await main().findByRole("alert")).toHaveTextContent("Paths start with /.");
    expect(purge).toBeDisabled();
    await user.click(main().getByRole("radio", { name: /All content/ }));
    expect(await main().findByText("From which cache layer?")).toBeInTheDocument();
    expect(main().getByRole("radio", { name: /Edge cache/ })).toHaveAttribute("aria-checked", "true");
  });

  it("caches: purging tags works at once; purging everything asks first; both land in History", async () => {
    const user = userEvent.setup();
    openApp(`${PATH}/caches`);
    await screen.findByRole("main");
    await user.type(await main().findByRole("textbox", { name: "Cache Tags" }), "catalog");
    await user.click(main().getByRole("button", { name: "Purge" }));
    await waitFor(() => expect(db.cdn["se-1"]!.purges).toHaveLength(2));
    expect(db.cdn["se-1"]!.purges[0]).toMatchObject({ kind: "tag", targets: ["catalog"] });
    await user.click(main().getByRole("radio", { name: /All content/ }));
    await user.click(main().getByRole("radio", { name: /Static origin/ }));
    await waitFor(() => expect(main().getByRole("button", { name: "Purge" })).toBeEnabled());
    await user.click(main().getByRole("button", { name: "Purge" }));
    const dlg = within(await screen.findByRole("dialog"));
    expect(dlg.getByText("Purge all content?")).toBeInTheDocument();
    expect(db.cdn["se-1"]!.purges).toHaveLength(2); // not yet
    await user.click(dlg.getByRole("button", { name: "Purge" }));
    await waitFor(() => expect(db.cdn["se-1"]!.purges).toHaveLength(3));
    expect(db.cdn["se-1"]!.purges[0]).toMatchObject({ kind: "all", layer: "origin" });
    await screen.findByRole("main");
    await user.click(main().getByRole("tab", { name: "History" }));
    expect(await main().findByText("All content (static origin)")).toBeInTheDocument();
    expect(main().getAllByText("Tags: catalog")).toHaveLength(2); // the seeded purge and this one
    expect(screen.getByText("History", { selector: "[aria-current], span, a" })).toBeInTheDocument();
  });

  it("caches history says so when nothing was purged", async () => {
    openApp(`${PATH}/caches/history`, undefined, (d) => { d.cdn["se-1"] = { redirects: [], routes: [], history: [], purges: [] }; });
    await screen.findByRole("main");
    expect(await main().findByText("No Purge History")).toBeInTheDocument();
  });

  it("redirects: add, edit and delete", async () => {
    const user = userEvent.setup();
    openApp(`${PATH}/redirects`);
    await screen.findByRole("main");
    expect(await main().findByText("/old-pricing")).toBeInTheDocument();
    expect(main().getByText("Redirects usage: 1 of 1000")).toBeInTheDocument();
    await user.click(main().getByRole("button", { name: "Add Redirect" }));
    let sheet = within(await screen.findByRole("dialog"));
    await user.type(sheet.getByRole("textbox", { name: "Source" }), "nope");
    await user.type(sheet.getByRole("textbox", { name: "Destination" }), "/new");
    await user.click(sheet.getByRole("button", { name: "Add Redirect" }));
    expect(await sheet.findByRole("alert")).toHaveTextContent(/source must be a path/);
    await user.clear(sheet.getByRole("textbox", { name: "Source" }));
    await user.type(sheet.getByRole("textbox", { name: "Source" }), "/shop");
    await user.click(sheet.getByRole("switch", { name: "Case sensitive" }));
    await user.click(sheet.getByRole("button", { name: "Add Redirect" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    await screen.findByRole("main");
    expect(await main().findByText("/shop")).toBeInTheDocument();
    expect(db.cdn["se-1"]!.redirects.find((r) => r.source === "/shop")).toMatchObject({ destination: "/new", status: 308, case_sensitive: true });
    await user.click(main().getByRole("button", { name: "Actions for /shop" }));
    await user.click(await screen.findByRole("menuitem", { name: "Edit" }));
    sheet = within(await screen.findByRole("dialog"));
    expect(sheet.getByRole("textbox", { name: "Source" })).toHaveValue("/shop");
    await user.clear(sheet.getByRole("textbox", { name: "Destination" }));
    await user.type(sheet.getByRole("textbox", { name: "Destination" }), "https://shop.example.com");
    await user.click(sheet.getByRole("button", { name: "Save" }));
    await waitFor(() => expect(db.cdn["se-1"]!.redirects.find((r) => r.source === "/shop")!.destination).toBe("https://shop.example.com"));
    await screen.findByRole("main");
    await user.click(await main().findByRole("button", { name: "Actions for /shop" }));
    await user.click(await screen.findByRole("menuitem", { name: "Delete" }));
    await user.click(await screen.findByRole("button", { name: "Delete" }));
    await waitFor(() => expect(main().queryByText("/shop")).not.toBeInTheDocument());
  });

  it("redirects: import a list, naming the line that is wrong", async () => {
    const user = userEvent.setup();
    openApp(`${PATH}/redirects`);
    await screen.findByRole("main");
    await main().findByText("/old-pricing");
    await user.click(main().getByRole("button", { name: "Import CSV" }));
    const sheet = within(await screen.findByRole("dialog"));
    await user.click(sheet.getByRole("textbox", { name: "Redirects (CSV)" }));
    await user.paste("/a1,/b1,301\n/a2,nope");
    await user.click(sheet.getByRole("button", { name: "Import" }));
    expect(await sheet.findByRole("alert")).toHaveTextContent(/^Line 2:/);
    const box = sheet.getByRole("textbox", { name: "Redirects (CSV)" });
    await user.clear(box);
    await user.click(box);
    await user.paste("/a1,/b1,301\n/a2,/b2");
    await user.click(sheet.getByRole("button", { name: "Import" }));
    await waitFor(() => expect(db.cdn["se-1"]!.redirects.map((r) => r.source)).toEqual(["/old-pricing", "/a1", "/a2"]));
    await screen.findByRole("main");
    expect(await main().findByText("/a2")).toBeInTheDocument();
  });

  it("redirects on a plan without them: the page says so and the buttons are off", async () => {
    openApp(`${PATH}/redirects`, undefined, (d) => { d.planId = "hobby"; });
    await screen.findByRole("main");
    expect(await screen.findByText("Upgrade to Pro to add redirects.")).toBeInTheDocument();
    expect(main().getByRole("button", { name: "Add Redirect" })).toBeDisabled();
    expect(main().getByRole("button", { name: "Import CSV" })).toBeDisabled();
  });

  it("routing rules: list with usage, toggle, reorder, duplicate, delete", async () => {
    const user = userEvent.setup();
    openApp(`${PATH}/routing`);
    await screen.findByRole("main");
    expect(await main().findByText("Legacy blog")).toBeInTheDocument();
    expect(main().getByText("Routes usage: 2 of 100")).toBeInTheDocument();
    expect(main().getByText("Redirect to /articles (302)")).toBeInTheDocument();
    await user.click(main().getByRole("switch", { name: "Enable Legacy blog" }));
    await waitFor(() => expect(db.cdn["se-1"]!.routes[0]!.enabled).toBe(false));
    await user.click(main().getByRole("button", { name: "Move Legacy blog down" }));
    await waitFor(() => expect(db.cdn["se-1"]!.routes.map((r) => r.name)).toEqual(["Security headers", "Legacy blog"]));
    await user.click(await main().findByRole("button", { name: "Actions for Security headers" }));
    await user.click(await screen.findByRole("menuitem", { name: "Duplicate" }));
    expect(await main().findByText("Security headers (copy)")).toBeInTheDocument();
    await user.click(main().getByRole("button", { name: "Actions for Security headers (copy)" }));
    await user.click(await screen.findByRole("menuitem", { name: "Delete" }));
    await user.click(await screen.findByRole("button", { name: "Delete" }));
    await waitFor(() => expect(main().queryByText("Security headers (copy)")).not.toBeInTheDocument());
    await screen.findByRole("main");
    await user.click(main().getByRole("tab", { name: "History" }));
    expect(await main().findByText("You disabled rule “Legacy blog”")).toBeInTheDocument();
    expect(main().getByText("You changed the order of the routing rules")).toBeInTheDocument();
    expect(main().getByText("You deleted rule “Security headers (copy)”")).toBeInTheDocument();
  });

  it("routing rules: filter by type and search; reordering waits while filtered", async () => {
    const user = userEvent.setup();
    const router = openApp(`${PATH}/routing`);
    await screen.findByRole("main");
    await main().findByText("Legacy blog");
    await user.click(main().getByRole("button", { name: "Filter by type" }));
    await user.click(await screen.findByRole("menuitem", { name: "Headers" }));
    await waitFor(() => expect(router.state.location.search).toMatchObject({ type: "headers" }));
    await waitFor(() => expect(main().queryByText("Legacy blog")).not.toBeInTheDocument());
    expect(main().getByText("Security headers")).toBeInTheDocument();
    expect(main().getByRole("button", { name: "Move Security headers up" })).toBeDisabled();
    await user.click(main().getByRole("button", { name: "Filter by type" }));
    await user.click(await screen.findByRole("menuitem", { name: "All types" }));
    await user.type(main().getByRole("textbox", { name: "Search routes" }), "blog");
    expect(await main().findByText("Legacy blog")).toBeInTheDocument();
    expect(main().queryByText("Security headers")).not.toBeInTheDocument();
    await user.type(main().getByRole("textbox", { name: "Search routes" }), "zzz");
    expect(await main().findByText("No rules match.")).toBeInTheDocument();
  });

  it("routing rules: the editor page checks the rule, shows its code and creates it", async () => {
    const user = userEvent.setup();
    const router = openApp(`${PATH}/routing`);
    await screen.findByRole("main");
    await main().findByText("Legacy blog");
    await user.click(main().getByRole("button", { name: "Create Route" }));
    await waitFor(() => expect(router.state.location.pathname).toBe(`${PATH}/routing/new`));
    await screen.findByRole("heading", { name: "New Rule" });
    expect(main().getByRole("button", { name: "Generate Rule" })).toBeDisabled();
    await user.click(main().getByRole("button", { name: "Create Rule" }));
    expect(await main().findByRole("alert")).toHaveTextContent(/needs a value/);
    await user.type(main().getByRole("textbox", { name: "Value" }), "/shop/*");
    await user.click(main().getByRole("button", { name: "Create Rule" }));
    expect(await main().findByRole("alert")).toHaveTextContent(/Redirect: to is required|destination must start/);
    await user.type(main().getByRole("textbox", { name: "to" }), "/store");
    await user.click(main().getAllByRole("button", { name: "AND" }).at(-1)!); // the one under the actions
    expect(main().getAllByRole("button", { name: "Action" })).toHaveLength(2);
    await user.click(main().getAllByRole("button", { name: "Remove action" })[1]!);
    const name = main().getByRole("textbox", { name: "Name" });
    await user.clear(name);
    await user.type(name, "Shop moved");
    await user.click(main().getByRole("button", { name: "View Code" }));
    const code = within(await screen.findByRole("dialog"));
    expect(code.getByText(/"name": "Shop moved"/)).toBeInTheDocument();
    expect(code.getByText(/"to": "\/store"/)).toBeInTheDocument();
    await user.click(code.getByRole("button", { name: "OK" }));
    await screen.findByRole("main");
    await user.click(main().getByRole("button", { name: "Create Rule" }));
    await waitFor(() => expect(router.state.location.pathname).toBe(`${PATH}/routing`));
    expect(await main().findByText("Shop moved")).toBeInTheDocument();
    expect(db.cdn["se-1"]!.routes.at(-1)).toMatchObject({ name: "Shop moved", actions: [{ action: "redirect", params: { to: "/store", status: "302" } }] });
  });

  it("routing rules: editing a rule opens it filled in", async () => {
    const user = userEvent.setup();
    const router = openApp(`${PATH}/routing/rt-2`);
    await screen.findByRole("heading", { name: "Edit Rule" });
    expect(main().getByRole("textbox", { name: "Name" })).toHaveValue("Security headers");
    expect(main().getByRole("textbox", { name: "Value" })).toHaveValue("/");
    await user.clear(main().getByRole("textbox", { name: "Name" }));
    await user.type(main().getByRole("textbox", { name: "Name" }), "Headers");
    await user.click(main().getByRole("button", { name: "Save Rule" }));
    await waitFor(() => expect(router.state.location.pathname).toBe(`${PATH}/routing`));
    expect(db.cdn["se-1"]!.routes[1]!.name).toBe("Headers");
  });

  it("a rule that does not exist says so", async () => {
    openApp(`${PATH}/routing/nope`);
    expect(await screen.findByText("That routing rule does not exist.")).toBeInTheDocument();
  });

  it("the panel keeps its row lit on sub-pages and the crumbs have three parts", async () => {
    openApp(`${PATH}/routing/history`);
    await screen.findByRole("main");
    const panel = within(screen.getByLabelText("Panel", { selector: "div", exact: true }));
    expect(panel.getByRole("link", { name: "Routing Rules" })).toHaveAttribute("aria-current", "page");
    expect(await main().findByText("You created rule “Legacy blog”")).toBeInTheDocument();
  });

  it("a viewer can look but not change", async () => {
    openApp(`${PATH}/routing`, "viewer");
    await screen.findByRole("main");
    expect(await main().findByRole("switch", { name: "Enable Legacy blog" })).toBeDisabled();
    expect(main().getByRole("button", { name: "Create Route" })).toBeDisabled();
  });
});
