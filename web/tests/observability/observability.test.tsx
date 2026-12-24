import { cleanup, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { mockFetch, resetMock } from "@/api/mock";
import { db } from "@/api/mock/data";
import { matchGroups, testCondition } from "@/lib/conditions";
import { filterToText, parseFilter, resultCsv, type QueryResult } from "@/lib/observability";
import { openApp } from "../support/app";

const main = () => within(screen.getByRole("main"));
const panel = () => screen.getByLabelText("Panel", { selector: "div", exact: true });
const O = "/api/v1/orgs/acme/observability";
const at = Math.floor(Date.now() / 60_000) * 60;
const range = `from=${at - 6 * 3600}&to=${at}`;
const post = async (path: string, body: unknown) => mockFetch("POST", path, body);
const json = async <T,>(r: Response) => (await r.json()) as T;

describe("filter text", () => {
  it("parses words as AND, OR as a new group, and writes them back the same", () => {
    const p = parseFilter("status:500 route:/v1/orders OR status:429");
    expect("groups" in p && p.groups.map((g) => g.map((c) => `${c.attr}${c.op}${c.value}`))).toEqual([["statuseq500", "routeeq/v1/orders"], ["statuseq429"]]);
    expect(filterToText((p as { groups: never }).groups)).toBe("status:500 route:/v1/orders OR status:429");
  });

  it("parses the same text to the same conditions (a query key is made of them)", () => {
    expect(parseFilter("status:500 OR bot?")).toEqual(parseFilter("status:500 OR bot?"));
  });

  it("knows the operators", () => {
    const ops = (t: string) => { const p = parseFilter(t); return "groups" in p ? p.groups[0]!.map((c) => c.op) : p.error; };
    expect(ops("status:500,502")).toEqual(["in"]);
    expect(ops("status!:200,201")).toEqual(["nin"]);
    expect(ops("path~order path!~admin path^/v1 path$.json path=~^/v[0-9]")).toEqual(["contains", "ncontains", "starts", "ends", "regex"]);
    expect(ops("bot?")).toEqual(["exists"]);
  });

  it("keeps quoted values with spaces and says what is wrong with nonsense", () => {
    const p = parseFilter('ua:"Mozilla 5.0"');
    expect("groups" in p && p.groups[0]![0]!.value).toBe("Mozilla 5.0");
    expect(filterToText((p as { groups: never }).groups)).toBe('ua:"Mozilla 5.0"');
    expect(parseFilter("nope:1")).toEqual({ error: "“nope” is not something results can be filtered by." });
    expect(parseFilter("status")).toEqual({ error: "“status” needs an operator, like status:value." });
    expect(parseFilter("status:")).toEqual({ error: "status needs a value." });
    expect(parseFilter("")).toEqual({ groups: [] });
  });

  it("tests values, and an empty filter matches everything", () => {
    expect(testCondition("/v1/orders", { op: "starts", value: "/v1" })).toBe(true);
    expect(testCondition("GET", { op: "in", value: "GET, HEAD" })).toBe(true);
    expect(testCondition("x", { op: "regex", value: "(" })).toBe(false);
    expect(testCondition("", { op: "exists", value: "" })).toBe(false);
    expect(matchGroups([], () => "")).toBe(true);
    const g = [[{ id: "1", attr: "status", op: "eq", value: "500" }], [{ id: "2", attr: "status", op: "eq", value: "429" }]];
    expect(matchGroups(g, () => "429")).toBe(true);
    expect(matchGroups(g, () => "200")).toBe(false);
  });

  it("writes a result as CSV with quoting", () => {
    const r: QueryResult = { metric: "requests", agg: "sum", by: ["path"], from: 0, to: 1, step: 60, ts: [0], rows: [{ key: { path: "/a,b" }, total: 3, values: [3] }] };
    expect(resultCsv(r)).toBe('Request Path,Requests Count (Sum)\n"/a,b",3\n');
  });
});

describe("mock observability", () => {
  beforeEach(() => {
    localStorage.setItem("mock_session", "1");
    localStorage.removeItem("mock_role");
    resetMock();
  });

  it("adds up the services of the org", async () => {
    const org = await json<{ total: number; groups: { key: string; requests: number; ref?: string; project_id?: string }[]; environments: string[] }>(await mockFetch("GET", `${O}/summary?${range}&group=service`));
    const one = await json<{ total: number }>(await mockFetch("GET", `${O}/summary?${range}&group=service&service_env=se-1`));
    expect(org.groups.map((g) => g.key)).toContain("api · production");
    expect(org.groups.find((g) => g.key === "api · production")).toMatchObject({ ref: "se-1", project_id: "p-1" });
    expect(org.groups.reduce((s, g) => s + g.requests, 0)).toBe(org.total);
    expect(one.total).toBe(org.groups.find((g) => g.ref === "se-1")!.requests);
    expect(org.environments).toContain("production");
    expect((await mockFetch("GET", `${O}/summary?${range}&group=nope`)).status).toBe(400);
  });

  it("answers a query: totals add up, a filter narrows, bad input is refused", async () => {
    const base = { metric: "requests", agg: "sum", by: ["status"], filter: [], from: at - 6 * 3600, to: at };
    const all = await json<QueryResult>(await post(`${O}/query`, base));
    expect(all.rows.reduce((s, r) => s + r.total, 0)).toBe(all.rows.reduce((s, r) => s + r.values.reduce((a, b) => a + b, 0), 0));
    const noBy = await json<QueryResult>(await post(`${O}/query`, { ...base, by: [] }));
    expect(noBy.rows[0]!.total).toBe(all.rows.reduce((s, r) => s + r.total, 0));
    const f = parseFilter("status:500");
    const five = await json<QueryResult>(await post(`${O}/query`, { ...base, filter: (f as { groups: never }).groups }));
    expect(five.rows.every((r) => r.key.status === "500")).toBe(true);
    expect(five.rows[0]!.total).toBeLessThan(noBy.rows[0]!.total);
    const p95 = await json<QueryResult>(await post(`${O}/query`, { ...base, metric: "latency", agg: "p95", by: [] }));
    const avg = await json<QueryResult>(await post(`${O}/query`, { ...base, metric: "latency", agg: "avg", by: [] }));
    expect(p95.rows[0]!.total).toBeGreaterThanOrEqual(avg.rows[0]!.total);
    expect((await post(`${O}/query`, { ...base, agg: "p95" })).status).toBe(400); // requests only sums
    expect((await post(`${O}/query`, { ...base, metric: "nope" })).status).toBe(400);
    expect((await post(`${O}/query`, { ...base, by: ["a", "b", "c", "d"] })).status).toBe(400);
  });

  it("keeps notebooks, and refuses them on a plan without", async () => {
    const made = await json<{ id: string }>(await post(`${O}/notebooks`, { name: "Latency" }));
    expect((await json<{ items: unknown[] }>(await mockFetch("GET", `${O}/notebooks`))).items).toHaveLength(2);
    const upd = await mockFetch("PUT", `${O}/notebooks/${made.id}`, { name: "Renamed", cells: [{ id: "c", title: "t", query: { metric: "requests", agg: "sum", by: [], filter: [] } }] });
    expect(await json<{ name: string; cells: unknown[] }>(upd)).toMatchObject({ name: "Renamed", cells: [{}] });
    expect((await post(`${O}/notebooks`, { name: " " })).status).toBe(400);
    expect((await mockFetch("DELETE", `${O}/notebooks/${made.id}`)).status).toBe(204);
    expect((await mockFetch("GET", `${O}/notebooks/${made.id}`)).status).toBe(404);
    db.planId = "hobby";
    expect((await post(`${O}/notebooks`, { name: "x" })).status).toBe(403);
  });

  it("raises alert.fired when an alert starts firing, once", async () => {
    const body = { name: "Any traffic", query: { metric: "requests", agg: "sum", by: [], filter: [] }, window_min: 60, op: "gt", threshold: 0 };
    const a = await json<{ state: string; id: string }>(await post(`${O}/alerts`, body));
    expect(a.state).toBe("firing");
    await mockFetch("GET", `${O}/alerts`); // checking again does not raise it again
    const ev = await json<{ items: { kind: string; payload: { alert: string } }[] }>(await mockFetch("GET", "/api/v1/orgs/acme/events?kind=alert.fired"));
    expect(ev.items.filter((e) => e.payload.alert === "Any traffic")).toHaveLength(1);
    const off = await json<{ state: string }>(await mockFetch("PATCH", `${O}/alerts/${a.id}`, { enabled: false }));
    expect(off.state).toBe("disabled");
    expect((await post(`${O}/alerts`, { ...body, name: "" })).status).toBe(400);
    expect((await post(`${O}/alerts`, { ...body, window_min: 0 })).status).toBe(400);
    expect((await post(`${O}/alerts`, { ...body, threshold: "a" })).status).toBe(400);
  });

  it("leaves a healthy alert alone", async () => {
    const list = await json<{ items: { name: string; state: string }[] }>(await mockFetch("GET", `${O}/alerts`));
    expect(list.items.find((a) => a.name === "High 5xx count")!.state).toBe("ok");
  });
});

describe("observability pages", () => {
  it("org overview: charts, and a table of services whose row opens that service", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/observability");
    await screen.findByRole("main");
    expect(await screen.findByRole("heading", { level: 1, name: "Observability" })).toBeInTheDocument();
    for (const t of ["Edge Requests", "Data Transfer", "Service Requests", "Cache"]) expect(await screen.findByRole("region", { name: t })).toBeInTheDocument();
    await user.click(await main().findByText("api · production"));
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme/p/p-1/s/se-1/observability"));
    expect(await screen.findByText("/v1/orders")).toBeInTheDocument(); // the same page, now by route
  });

  it("org overview: the environment select narrows the services", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/observability");
    await screen.findByRole("main");
    await main().findByText("api · production");
    await user.click(main().getByRole("button", { name: "Environment" }));
    await user.click(await screen.findByRole("option", { name: "staging" }).catch(() => screen.findByRole("menuitem", { name: "staging" })));
    await waitFor(() => expect(router.state.location.search).toMatchObject({ env: "staging" }));
    await waitFor(() => expect(main().queryByText("api · production")).not.toBeInTheDocument());
  });

  it("services page (a service): a route opens its detail with Back and Logs", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/p/p-1/s/se-1/observability/services");
    await screen.findByRole("main");
    await user.click(await main().findByText("/v1/orders"));
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme/p/p-1/s/se-1/observability/services/route"));
    expect(router.state.location.search).toMatchObject({ path: "/v1/orders" });
    expect(await screen.findByRole("heading", { level: 1, name: "/v1/orders" })).toBeInTheDocument();
    expect(await screen.findByRole("region", { name: "Response Time" })).toBeInTheDocument();
    expect(main().getByRole("button", { name: "Logs" })).toBeInTheDocument();
    expect(screen.getByRole("navigation", { name: "Breadcrumb" })).toHaveTextContent("Observability/Services");
    await user.click(main().getByRole("link", { name: "Back" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme/p/p-1/s/se-1/observability/services"));
  });

  it("edge requests: the group-by switcher changes the table and the URL", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/p/p-1/s/se-1/observability/edge-requests");
    await screen.findByRole("main");
    expect(await main().findByRole("columnheader", { name: /Routes/ })).toBeInTheDocument();
    await user.click(main().getByRole("radio", { name: "Paths" }));
    await waitFor(() => expect(router.state.location.search).toMatchObject({ by: "path" }));
    expect(await main().findByRole("columnheader", { name: /Paths/ })).toBeInTheDocument();
    await user.click(main().getByRole("button", { name: "More group-by options" }));
    await user.click(await screen.findByRole("menuitem", { name: "Country" }));
    await waitFor(() => expect(router.state.location.search).toMatchObject({ by: "country" }));
  });

  it("caching and data transfer show their numbers", async () => {
    openApp("/acme/p/p-1/s/se-1/observability/caching");
    await screen.findByRole("main");
    expect((await main().findAllByText("Hit Rate")).length).toBeGreaterThan(1); // the stat and the column
    expect(await main().findByRole("columnheader", { name: /Hit Rate/ })).toBeInTheDocument();
  });

  it("builds lists the service's deployments", async () => {
    openApp("/acme/p/p-1/s/se-1/observability/builds");
    await screen.findByRole("main");
    expect(await main().findByRole("columnheader", { name: /Commit/ })).toBeInTheDocument();
    expect((await main().findAllByRole("row")).length).toBeGreaterThan(2);
  });

  it("Disks: the organization's, fullest first, and one service's own", async () => {
    openApp("/acme/observability/disks");
    await screen.findByRole("main");
    const rows = () => main().getAllByRole("row").slice(1).map((r) => r.textContent);
    expect(await main().findByText("· production")).toBeInTheDocument();
    expect(rows()[0]).toMatch(/^api · production.*86%/);
    expect(rows()[1]).toMatch(/^api · staging/);
    cleanup();
    openApp("/acme/p/p-1/s/se-1/observability/disks");
    await screen.findByRole("main");
    expect(await main().findByText("· production")).toBeInTheDocument();
    expect(main().queryByText("· staging")).not.toBeInTheDocument();
  });

  it("Builds and Instances of the organization lead to each service's own page", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/observability/builds");
    await screen.findByRole("main");
    await user.click(await main().findByText("web · production"));
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme/p/p-1/s/se-2/observability/builds"));
    cleanup();
    openApp("/acme/observability/instances");
    await screen.findByRole("main");
    expect(await main().findByText("api · production")).toBeInTheDocument();
    await waitFor(() => expect(main().queryByText("web · production")).not.toBeInTheDocument()); // static: it has no instances
  });
});

describe("query page", () => {
  const PATH = "/acme/observability/query";

  it("charts a query described by the URL, and editing the filter text updates it", async () => {
    const user = userEvent.setup();
    const router = openApp(`${PATH}?metric=requests&by=status`);
    await screen.findByRole("main");
    expect(await main().findByRole("columnheader", { name: /Status/ })).toBeInTheDocument();
    expect((await main().findAllByText("200")).length).toBeGreaterThan(0);
    await user.type(main().getByRole("textbox", { name: "Filter" }), "status:500{Enter}");
    await waitFor(() => expect(router.state.location.search).toMatchObject({ f: "status:500" }));
    await waitFor(() => expect(main().queryByText("200")).not.toBeInTheDocument());
    expect((await main().findAllByText("500")).length).toBeGreaterThan(0);
  });

  it("says what is wrong with a filter without changing the query", async () => {
    const user = userEvent.setup();
    const router = openApp(PATH);
    await screen.findByRole("main");
    await user.type(await main().findByRole("textbox", { name: "Filter" }), "nope:1");
    expect(await main().findByRole("alert")).toHaveTextContent("“nope” is not something results can be filtered by.");
    expect(router.state.location.search).not.toHaveProperty("f");
  });

  it("changes the metric (and falls back to an aggregation it has), and breaks down by more things", async () => {
    const user = userEvent.setup();
    const router = openApp(`${PATH}?metric=latency&agg=p95`);
    await screen.findByRole("main");
    expect(await main().findByRole("columnheader", { name: /Response Time \(P95\)/ })).toBeInTheDocument();
    await user.click(main().getByRole("button", { name: "Metric" }));
    await user.click(await screen.findByRole("option", { name: "Requests Count" }).catch(() => screen.findByRole("menuitem", { name: "Requests Count" })));
    await waitFor(() => expect(router.state.location.search).not.toHaveProperty("agg"));
    await user.click(main().getByRole("button", { name: "Add breakdown" }));
    await user.click(await screen.findByRole("menuitem", { name: "Route" }));
    await waitFor(() => expect(String((router.state.location.search as { by?: string }).by)).toBe("service,route"));
    await user.click(main().getByRole("button", { name: "Remove Service" }));
    await waitFor(() => expect(String((router.state.location.search as { by?: string }).by)).toBe("route"));
  });

  it("is read-only without Observability Plus", async () => {
    openApp(PATH, undefined, (d) => { d.planId = "hobby"; });
    await screen.findByRole("main");
    expect(await main().findByText(/Custom queries/)).toBeInTheDocument();
    expect(main().getByRole("textbox", { name: "Filter" })).toBeDisabled();
    expect(main().getByRole("button", { name: "Add to Notebook" })).toBeDisabled();
  });

  it("adds the query to a new notebook", async () => {
    const user = userEvent.setup();
    openApp(`${PATH}?by=route`);
    await screen.findByRole("main");
    await within(await main().findByRole("table")).findByText("/v1/orders");
    await user.click(main().getByRole("button", { name: "Add to Notebook" }));
    await user.click(await screen.findByRole("menuitem", { name: /New notebook/ }));
    await waitFor(() => expect(db.notebooks.some((n) => n.name === "Untitled notebook" && n.cells.length === 1)).toBe(true));
  });

  it("opens from a chart's Explore query button, with that chart's query", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/observability");
    await screen.findByRole("main");
    await user.click(await within(await screen.findByRole("region", { name: "Data Transfer" })).findByRole("button", { name: "Explore query" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme/observability/query"));
    expect(router.state.location.search).toMatchObject({ metric: "bytes_out" });
  });
});

describe("notebooks and alerts", () => {
  it("notebooks: lists, creates (and opens), renames and deletes", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/observability/notebooks");
    await screen.findByRole("main");
    expect(await main().findByText("Checkout latency")).toBeInTheDocument();
    await user.click(main().getAllByRole("button", { name: "New Notebook" })[0]!);
    await user.type(await screen.findByRole("textbox", { name: "Notebook name" }), "Errors");
    await user.click(screen.getByRole("button", { name: "Create" }));
    await waitFor(() => expect(router.state.location.pathname).toMatch(/\/observability\/notebooks\/nb-/));
    expect(await screen.findByRole("heading", { level: 1, name: "Errors" })).toBeInTheDocument();
    expect(await screen.findByText("No queries yet")).toBeInTheDocument();
    await user.click(main().getByRole("button", { name: "Notebook actions" }));
    await user.click(await screen.findByRole("menuitem", { name: "Rename" }));
    const name = await screen.findByRole("textbox", { name: "Notebook name" });
    await user.clear(name);
    await user.type(name, "Error budget");
    await user.click(screen.getByRole("button", { name: "Save" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Error budget" })).toBeInTheDocument();
    await user.click(main().getByRole("button", { name: "Notebook actions" }));
    await user.click(await screen.findByRole("menuitem", { name: "Delete" }));
    await user.click(await screen.findByRole("button", { name: "Delete" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme/observability/notebooks"));
    await waitFor(() => expect(main().queryByText("Error budget")).not.toBeInTheDocument());
  });

  it("a notebook shows its saved queries and opens one in Query", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/observability/notebooks/nb-1");
    await screen.findByRole("main");
    const cell = await screen.findByRole("region", { name: "Slowest routes (p95)" });
    expect(await within(await within(cell).findByRole("table")).findByText("/v1/orders")).toBeInTheDocument();
    await user.click(within(cell).getByRole("button", { name: "Actions for Slowest routes (p95)" }));
    await user.click(await screen.findByRole("menuitem", { name: "Open in Query" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme/observability/query"));
    expect(router.state.location.search).toMatchObject({ metric: "latency", agg: "p95", by: "route" });
  });

  it("notebooks: a plan without them shows the empty state with a disabled button", async () => {
    openApp("/acme/observability/notebooks", undefined, (d) => { d.planId = "hobby"; d.notebooks = []; });
    await screen.findByRole("main");
    expect(await screen.findByText("Notebooks are part of Observability Plus.")).toBeInTheDocument();
    for (const b of main().getAllByRole("button", { name: "New Notebook" })) expect(b).toBeDisabled();
  });

  it("alerts: lists, creates one that fires, disables and deletes it", async () => {
    const user = userEvent.setup();
    openApp("/acme/observability/alerts");
    await screen.findByRole("main");
    expect(await main().findByText("High 5xx count")).toBeInTheDocument();
    expect(main().getByText("OK")).toBeInTheDocument();
    await user.click(main().getAllByRole("button", { name: "Create Alert" })[0]!);
    const sheet = within(await screen.findByRole("dialog"));
    expect(sheet.getByRole("button", { name: "Create Alert" })).toBeDisabled();
    await user.type(sheet.getByRole("textbox", { name: "Name" }), "Any traffic");
    await user.type(sheet.getByRole("textbox", { name: "Threshold" }), "-1"); // above -1: always firing
    await user.click(sheet.getByRole("button", { name: "Create Alert" }));
    await screen.findByRole("main");
    expect(await main().findByText("Any traffic")).toBeInTheDocument();
    expect(await main().findByText("Firing")).toBeInTheDocument();
    await user.click(main().getByRole("button", { name: "Actions for Any traffic" }));
    await user.click(await screen.findByRole("menuitem", { name: "Disable" }));
    expect(await main().findByText("Disabled")).toBeInTheDocument();
    await user.click(main().getByRole("button", { name: "Actions for Any traffic" }));
    await user.click(await screen.findByRole("menuitem", { name: "Delete" }));
    await user.click(await screen.findByRole("button", { name: "Delete" }));
    await screen.findByRole("main");
    await waitFor(() => expect(main().queryByText("Any traffic")).not.toBeInTheDocument());
  });

  it("alerts: a bad filter is named before anything is sent", async () => {
    const user = userEvent.setup();
    openApp("/acme/observability/alerts");
    await screen.findByRole("main");
    await user.click((await main().findAllByRole("button", { name: "Create Alert" }))[0]!);
    const sheet = within(await screen.findByRole("dialog"));
    await user.type(sheet.getByRole("textbox", { name: "Name" }), "x");
    await user.type(sheet.getByRole("textbox", { name: "Threshold" }), "1");
    await user.type(sheet.getByRole("textbox", { name: "Filter" }), "nope:1");
    expect(sheet.getByText("“nope” is not something results can be filtered by.")).toBeInTheDocument();
    expect(sheet.getByRole("button", { name: "Create Alert" })).toBeDisabled();
  });

  it("a service's Observability panel is the one that replaced Metrics", async () => {
    openApp("/acme/p/p-1/s/se-1/observability/alerts");
    await screen.findByRole("main");
    await main().findByText("High 5xx count");
    expect(within(panel()).getByRole("link", { name: "Alerts" })).toHaveAttribute("aria-current", "page");
    expect(within(panel()).queryByRole("link", { name: "Metrics" })).not.toBeInTheDocument();
  });
});
