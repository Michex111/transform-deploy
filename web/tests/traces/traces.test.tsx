import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { mockFetch } from "@/api/mock";
import { matchSpan, parseTraceQuery, spanTree, type Span, type Trace, type TraceList, type TraceRow } from "@/lib/traces";
import { openApp } from "../support/app";

const PATH = "/acme/p/p-1/s/se-1/traces";
const main = () => within(screen.getByRole("main"));
const panel = () => screen.getByLabelText("Panel", { selector: "div", exact: true });
const U = "/api/v1/orgs/acme/service-envs/se-1";
const at = Math.floor(Date.now() / 60_000) * 60;
const list = async (q: string) => (await (await mockFetch("GET", `${U}/traces?${q}`)).json()) as TraceList;

const span = (o: Partial<Span>): Span => ({ trace_id: "t", span_id: "s", parent_id: null, name: "GET /x", service: "api", kind: "server", status: "ok", start: 0, duration_ms: 10, attributes: {}, ...o });

describe("trace search text", () => {
  it("reads key:value words, durations and bare words", () => {
    expect(parseTraceQuery("service:postgres status:error duration>100 checkout")).toEqual({ terms: [{ key: "service", op: ":", value: "postgres" }, { key: "status", op: ":", value: "error" }, { key: "duration", op: ">", value: "100" }, { op: ":", value: "checkout" }] });
    expect(parseTraceQuery('span:"auth verify"')).toEqual({ terms: [{ key: "span", op: ":", value: "auth verify" }] });
    expect(parseTraceQuery("")).toEqual({ terms: [] });
  });

  it("says what is wrong", () => {
    expect(parseTraceQuery("nope:1")).toEqual({ error: "“nope” is not something spans can be searched by." });
    expect(parseTraceQuery("duration:5")).toEqual({ error: "duration needs > or < and a number of milliseconds, like duration>100." });
    expect(parseTraceQuery("service>3")).toEqual({ error: "service takes a value after a colon, like service:value." });
    expect(parseTraceQuery("service:")).toEqual({ error: "service needs a value." });
  });

  it("matches spans", () => {
    const root = { method: "GET", route: "/v1/orders", path: "/v1/orders" };
    const m = (q: string, s = span({})) => { const p = parseTraceQuery(q); return "terms" in p && matchSpan(s, root, p.terms); };
    expect(m("orders")).toBe(true);
    expect(m("duration>5 duration<20")).toBe(true);
    expect(m("duration>50")).toBe(false);
    expect(m("service:API")).toBe(true);
    expect(m("status:error", span({ status: "error" }))).toBe(true);
    expect(m("method:post")).toBe(false);
  });

  it("orders a tree: parents first, children by start, and keeps spans whose parent is missing", () => {
    const spans = [span({ span_id: "c2", parent_id: "r", start: 5 }), span({ span_id: "r" }), span({ span_id: "c1", parent_id: "r", start: 2 }), span({ span_id: "g", parent_id: "c1", start: 3 }), span({ span_id: "lost", parent_id: "gone", start: 9 })];
    expect(spanTree(spans).map((x) => `${x.span.span_id}:${x.depth}`)).toEqual(["r:0", "c1:1", "g:2", "c2:1", "lost:0"]);
  });
});

describe("mock traces", () => {
  beforeEach(() => localStorage.setItem("mock_session", "1"));

  it("is repeatable, newest first, and a smaller window is a subset", async () => {
    const q = `from=${at - 3600}&to=${at}&list=traces&limit=200`;
    const a = await list(q);
    const b = await list(q);
    expect(a.items.length).toBeGreaterThan(20);
    expect(b.items).toEqual(a.items);
    const rows = a.items as TraceRow[];
    expect(rows.every((r, i) => i === 0 || rows[i - 1]!.start >= r.start)).toBe(true);
    const half = (await list(`from=${at - 1800}&to=${at}&list=traces&limit=200`)).items as TraceRow[];
    const ids = new Set(rows.map((r) => r.trace_id));
    expect(half.length).toBeGreaterThan(0);
    expect(half.every((r) => ids.has(r.trace_id))).toBe(true);
  });

  it("counts spans in facets and narrows by them", async () => {
    const all = await list(`from=${at - 43200}&to=${at}&limit=200`);
    expect(Object.keys(all.facets.service)).toEqual(expect.arrayContaining(["api", "postgres"]));
    expect(Object.values(all.facets.status).reduce((a, b) => a + b, 0)).toBe(all.total);
    const err = await list(`from=${at - 43200}&to=${at}&status=error&limit=200`);
    expect(err.total).toBe(all.facets.status.error);
    expect((err.items as Span[]).every((s) => s.status === "error")).toBe(true);
    expect(err.facets.status.ok).toBe(all.facets.status.ok); // the facets still show what else could be picked
    const db = await list(`from=${at - 3600}&to=${at}&service=postgres&kind=client&limit=200`);
    expect(db.total).toBeGreaterThan(0);
    expect((db.items as Span[]).every((s) => s.service === "postgres" && s.kind === "client")).toBe(true);
  });

  it("searches, and refuses a bad search", async () => {
    const r = await list(`from=${at - 3600}&to=${at}&q=${encodeURIComponent("service:postgres duration>1")}&limit=200`);
    expect(r.total).toBeGreaterThan(0);
    expect((r.items as Span[]).every((s) => s.service === "postgres" && s.duration_ms > 1)).toBe(true);
    expect((await mockFetch("GET", `${U}/traces?q=nope:1`)).status).toBe(400);
    expect((await mockFetch("GET", `${U}/traces?from=${at}&to=${at - 5}`)).status).toBe(400);
    expect((await mockFetch("GET", "/api/v1/orgs/acme/service-envs/nope/traces")).status).toBe(404);
  });

  it("gives a whole trace back by its id, with one root and consistent timing", async () => {
    const row = ((await list(`from=${at - 3600}&to=${at}&list=traces`)).items as TraceRow[]).find((r) => r.span_count > 2)!;
    const t = (await (await mockFetch("GET", `${U}/traces/${row.trace_id}`)).json()) as Trace;
    expect(t.spans).toHaveLength(row.span_count);
    expect(t.spans.filter((s) => s.parent_id === null)).toHaveLength(1);
    const root = t.spans[0]!;
    expect(root.duration_ms).toBe(row.duration_ms);
    for (const s of t.spans.slice(1)) {
      expect(s.start).toBeGreaterThanOrEqual(root.start);
      expect(s.start + s.duration_ms).toBeLessThanOrEqual(root.start + root.duration_ms + 0.5);
    }
    expect((await mockFetch("GET", `${U}/traces/00000000nope`)).status).toBe(404);
  });

  it("says where to send spans", async () => {
    const c = (await (await mockFetch("GET", `${U}/tracing/config`)).json()) as { endpoint: string; token: string };
    expect(c.endpoint).toMatch(/\/v1\/traces$/);
    expect(c.token).toMatch(/^otlp_/);
  });
});

describe("traces page", () => {
  it("lists spans, and the panel offers Spans | Traces and filter groups with counts", async () => {
    openApp(PATH);
    await screen.findByRole("main");
    const table = await main().findByRole("table");
    for (const h of ["Time", "Span", "Service", "Duration"]) expect(await within(table).findByRole("columnheader", { name: new RegExp(h) })).toBeInTheDocument();
    expect((await within(table).findAllByText(/^(GET|POST) \//)).length).toBeGreaterThan(5);
    const p = within(panel());
    expect(p.getByRole("radio", { name: "Spans" })).toBeChecked();
    for (const g of ["Timeline", "Status", "Kind", "Service", "Span"]) expect(p.getByRole("button", { name: g })).toBeInTheDocument();
    expect(await p.findByRole("checkbox", { name: /postgres/ })).toBeInTheDocument();
  });

  it("a status filter narrows the rows and goes in the URL; Reset clears it", async () => {
    const user = userEvent.setup();
    const router = openApp(`${PATH}?range=12h`);
    await screen.findByRole("main");
    const p = within(panel());
    await user.click(await p.findByRole("checkbox", { name: /Error/ }));
    await waitFor(() => expect(router.state.location.search).toMatchObject({ status: "error" }));
    await waitFor(async () => expect((await main().findAllByLabelText("Error")).length).toBeGreaterThan(0));
    const rows = within(await main().findByRole("table")).getAllByRole("row").slice(1);
    for (const r of rows) expect(within(r).getByLabelText("Error")).toBeInTheDocument();
    await user.click(p.getByRole("button", { name: "Reset" }));
    await waitFor(() => expect(router.state.location.search).not.toHaveProperty("status"));
  });

  it("switches to one row per trace", async () => {
    const user = userEvent.setup();
    const router = openApp(PATH);
    await screen.findByRole("main");
    await main().findByRole("table");
    await user.click(within(panel()).getByRole("radio", { name: "Traces" }));
    await waitFor(() => expect(router.state.location.search).toMatchObject({ list: "traces" }));
    const table = await main().findByRole("table");
    for (const h of ["Trace", "Status", "Spans", "Duration"]) expect(await within(table).findByRole("columnheader", { name: new RegExp(h) })).toBeInTheDocument();
    expect(await within(panel()).findByRole("checkbox", { name: /GET/ })).toBeInTheDocument();
    expect(within(panel()).queryByRole("button", { name: "Kind" })).not.toBeInTheDocument();
  });

  it("searches on Enter and names a bad search without sending it", async () => {
    const user = userEvent.setup();
    const router = openApp(PATH);
    await screen.findByRole("main");
    const box = await main().findByRole("textbox", { name: "Search spans" });
    await user.type(box, "nope:1");
    expect(await main().findByRole("alert")).toHaveTextContent("“nope” is not something spans can be searched by.");
    await user.clear(box);
    await user.type(box, "service:postgres{Enter}");
    await waitFor(() => expect(router.state.location.search).toMatchObject({ q: "service:postgres" }));
    await waitFor(() => expect(within(screen.getByRole("main")).queryAllByText("api").length).toBe(0));
    expect((await main().findAllByText("postgres")).length).toBeGreaterThan(0);
  });

  it("says so when nothing matches, and offers Configure Tracing", async () => {
    openApp(`${PATH}?q=zzzzzz`);
    await screen.findByRole("main");
    expect(await screen.findByText("No Spans in This Time Range")).toBeInTheDocument();
    expect(screen.getByText(/Nothing matches the search/)).toBeInTheDocument();
  });

  it("opens a trace as a waterfall with attributes, and links to its logs", async () => {
    const user = userEvent.setup();
    const router = openApp(`${PATH}?list=traces`);
    await screen.findByRole("main");
    const table = await main().findByRole("table");
    await user.click((await within(table).findAllByText(/^(GET|POST) \//))[0]!);
    await waitFor(() => expect(router.state.location.search).toHaveProperty("trace"));
    const sheet = within(await screen.findByRole("dialog"));
    const spans = await sheet.findByRole("list", { name: "Spans" });
    expect(within(spans).getAllByRole("button").length).toBeGreaterThanOrEqual(1);
    const attrs = sheet.getByRole("region", { name: "Span attributes" });
    expect(within(attrs).getByText("http.route")).toBeInTheDocument();
    const second = within(spans).getAllByRole("button")[1];
    if (second) {
      await user.click(second);
      expect(second).toHaveAttribute("aria-pressed", "true");
    }
    await user.click(sheet.getByRole("button", { name: "View logs for this trace" }));
    await waitFor(() => expect(router.state.location.pathname).toBe("/acme/p/p-1/s/se-1/logs"));
    expect(router.state.location.search).toHaveProperty("since");
    expect(router.state.location.search).toHaveProperty("until");
  });

  it("closing the sheet takes the trace out of the URL", async () => {
    const user = userEvent.setup();
    const router = openApp(`${PATH}?list=traces`);
    await screen.findByRole("main");
    await user.click((await within(await main().findByRole("table")).findAllByText(/^(GET|POST) \//))[0]!);
    const sheet = await screen.findByRole("dialog");
    await user.click(within(sheet).getAllByRole("button", { name: "Close" })[0]!);
    await waitFor(() => expect(router.state.location.search).not.toHaveProperty("trace"));
  });

  it("an unknown trace says so", async () => {
    openApp(`${PATH}?trace=ffffffffnothing`);
    expect(await screen.findByText("No such trace")).toBeInTheDocument();
  });

  it("Live is a toggle kept in the URL", async () => {
    const user = userEvent.setup();
    const router = openApp(PATH);
    await screen.findByRole("main");
    const live = await main().findByRole("button", { name: "Live" });
    expect(live).toHaveAttribute("aria-pressed", "false");
    await user.click(live);
    await waitFor(() => expect(router.state.location.search).toMatchObject({ live: 1 }));
    expect(await main().findByRole("button", { name: "Live" })).toHaveAttribute("aria-pressed", "true");
  });

  it("Configure Tracing shows the endpoint, a token and install steps", async () => {
    const user = userEvent.setup();
    openApp(PATH);
    await screen.findByRole("main");
    await user.click(await main().findByRole("button", { name: "Configure Tracing" }));
    const sheet = within(await screen.findByRole("dialog"));
    expect(await sheet.findByText(/otel\.acme\.example\/v1\/traces/)).toBeInTheDocument();
    expect(await sheet.findByText(/^otlp_/)).toBeInTheDocument();
    expect(sheet.getByRole("tab", { name: "Python" })).toBeInTheDocument();
    await user.click(sheet.getByRole("tab", { name: "Go" }));
    expect(sheet.getByText(/otlptracehttp/)).toBeInTheDocument();
  });

  it("the Traces row opens its own panel in the service nav", async () => {
    openApp(PATH);
    await screen.findByRole("main");
    await main().findByRole("table");
    expect(screen.getByRole("navigation", { name: "Main", hidden: true })).toHaveAttribute("inert");
    expect(within(panel()).getByText("Filters")).toBeInTheDocument();
  });
});
