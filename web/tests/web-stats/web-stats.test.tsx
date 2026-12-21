import { screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { mockFetch, resetMock, setMockRole } from "@/api/mock";
import { db } from "@/api/mock/data";
import { change, decodeFilters, demoAnalytics, encodeFilters, kpiText, parseUa, type Analytics } from "@/lib/analytics";
import { METRIC_DEFS, ratingOfScore, resOf, scoreOf, snippetFor, valueText, type Insights } from "@/lib/insights";
import { openApp } from "../support/app";

const SE1 = "/api/v1/orgs/acme/service-envs/se-1";
const SE2 = "/api/v1/orgs/acme/service-envs/se-2";
const at = Math.floor(Date.now() / 60_000) * 60;
const win = `from=${at - 7 * 86400}&to=${at}`;
const json = async <T,>(r: Response) => (await r.json()) as T;
const main = () => within(screen.getByRole("main"));

describe("analytics helpers", () => {
  it("keeps filters in a short text and gets them back", () => {
    const fs = [{ dim: "country" as const, value: "US" }, { dim: "page" as const, value: "/a,b?x=1" }];
    expect(encodeFilters(fs)).toBe("country:US,page:%2Fa%2Cb%3Fx%3D1");
    expect(decodeFilters(encodeFilters(fs))).toEqual(fs);
    expect(decodeFilters("nope:1,country:DE,:x,page")).toEqual([{ dim: "country", value: "DE" }]);
    expect(encodeFilters([])).toBeUndefined();
  });

  it("shows changes and numbers", () => {
    expect(change(110, 100)).toEqual({ text: "+10%", up: true });
    expect(change(90, 100)).toEqual({ text: "-10%", up: false });
    expect(change(5, 0)).toEqual({ text: "new", up: true });
    expect(change(0, 0)).toBeUndefined();
    expect(kpiText("visitors", 14_900)).toBe("14.9K");
    expect(kpiText("bounce_rate", 0.456)).toBe("46%");
  });

  it("reads the browser, device and system from a User-Agent", () => {
    expect(parseUa("Mozilla/5.0 (iPhone; CPU iPhone OS 17_5) Mobile Safari/604.1")).toEqual({ device: "Mobile", browser: "Safari", os: "iOS" });
    expect(parseUa("Mozilla/5.0 (Windows NT 10.0; Win64; x64) Chrome/126.0")).toEqual({ device: "Desktop", browser: "Chrome", os: "Windows" });
    expect(parseUa("Mozilla/5.0 (X11; Linux x86_64) Firefox/127.0")).toEqual({ device: "Desktop", browser: "Firefox", os: "Linux" });
    expect(parseUa("curl/8.7.1")).toEqual({ device: "Other", browser: "Other", os: "Other" });
  });

  it("has demo numbers that add up", () => {
    const d = demoAnalytics();
    expect(d.series.reduce((a, s) => a + s.visitors, 0)).toBe(d.totals.visitors);
  });
});

describe("speed insights helpers", () => {
  it("scores each timing: 90+ is good, 50 to 90 needs improvement, under 50 is poor", () => {
    const { good, poor } = METRIC_DEFS.lcp;
    expect(scoreOf("lcp", 0)).toBe(100);
    expect(scoreOf("lcp", good)).toBe(90);
    expect(scoreOf("lcp", poor)).toBe(50);
    expect(scoreOf("lcp", poor * 3)).toBe(0);
    expect(scoreOf("lcp", 3000)).toBeGreaterThan(50);
    expect(scoreOf("lcp", 3000)).toBeLessThan(90);
    expect(ratingOfScore(90)).toBe("good");
    expect(ratingOfScore(89)).toBe("ni");
    expect(ratingOfScore(49)).toBe("poor");
  });

  it("blends the five into the Real Experience Score", () => {
    expect(resOf({ fcp: 0, lcp: 0, inp: 0, cls: 0, ttfb: 0 })).toBe(100);
    expect(resOf({ fcp: 99999, lcp: 99999, inp: 99999, cls: 9, ttfb: 99999 })).toBe(0);
    const weights = Object.values(METRIC_DEFS).reduce((a, d) => a + d.weight, 0);
    expect(weights).toBeCloseTo(1);
  });

  it("writes values the way the cards show them", () => {
    expect(valueText("lcp", 2190)).toBe("2.19s");
    expect(valueText("inp", 248.4)).toBe("248ms");
    expect(valueText("cls", 0.1234)).toBe("0.12");
    expect(valueText("res", 72.6)).toBe("73");
  });

  it("gives a snippet for every framework", () => {
    expect(snippetFor("Next.js")).toContain("next/script");
    expect(snippetFor("SvelteKit")).toMatch(/SvelteKit.*\n.*insights\.js/);
  });
});

describe("mock analytics", () => {
  beforeEach(() => {
    localStorage.setItem("mock_session", "1");
    resetMock();
    setMockRole("owner");
  });

  it("starts off for the API and on for the web service, and refuses data while off", async () => {
    expect(await json(await mockFetch("GET", `${SE1}/analytics/config`))).toMatchObject({ enabled: false });
    expect(await json(await mockFetch("GET", `${SE2}/analytics/config`))).toMatchObject({ enabled: true });
    expect((await mockFetch("GET", `${SE1}/analytics?${win}`)).status).toBe(409);
    expect((await mockFetch("GET", `${SE2}/analytics?${win}`)).status).toBe(200);
    expect((await mockFetch("GET", "/api/v1/orgs/acme/service-envs/nope/analytics/config")).status).toBe(404);
    expect((await mockFetch("GET", `${SE2}/analytics?from=10&to=5`)).status).toBe(400);
  });

  it("turning it on needs admin and a plan that has it, and is logged", async () => {
    setMockRole("developer");
    expect((await mockFetch("PUT", `${SE1}/analytics/config`, { enabled: true })).status).toBe(403);
    setMockRole("owner");
    expect((await mockFetch("PUT", `${SE1}/analytics/config`, { enabled: "yes" })).status).toBe(400);
    db.planId = "hobby";
    const no = await mockFetch("PUT", `${SE1}/analytics/config`, { enabled: true });
    expect(no.status).toBe(409);
    expect(await no.json()).toMatchObject({ detail: "Web Analytics is part of Pro." });
    db.planId = "team";
    const on = await json<{ enabled: boolean; since: string }>(await mockFetch("PUT", `${SE1}/analytics/config`, { enabled: true }));
    expect(on.enabled).toBe(true);
    expect(db.audit[0]).toMatchObject({ action: "analytics.enable" });
    expect((await json<Analytics>(await mockFetch("GET", `${SE1}/analytics?${win}`))).totals.visitors).toBe(0); // nothing is counted from before
    expect((await json(await mockFetch("PUT", `${SE1}/analytics/config`, { enabled: false })))).toMatchObject({ enabled: false });
  });

  it("counts visitors and page views, with the totals matching the chart and a filter narrowing everything", async () => {
    const a = await json<Analytics>(await mockFetch("GET", `${SE2}/analytics?${win}`));
    expect(a.totals.visitors).toBeGreaterThan(10);
    expect(a.series.reduce((s, b) => s + b.page_views, 0)).toBe(a.totals.page_views);
    expect(a.totals.bounce_rate).toBeGreaterThan(0.2);
    expect(a.totals.bounce_rate).toBeLessThan(0.8);
    expect(a.previous.page_views).toBeGreaterThan(0);
    expect(a.rows.page.map((r) => r.key)).not.toContain("/assets/app.4f1c.js"); // files are not pages
    expect(a.rows.browser.map((r) => r.key)).not.toContain("curl");
    expect(a.rows.country.length).toBeGreaterThan(2);
    const top = a.rows.country[0]!.key;
    const f = await json<Analytics>(await mockFetch("GET", `${SE2}/analytics?${win}&filter=${encodeURIComponent(`country:${top}`)}`));
    expect(f.rows.country.map((r) => r.key)).toEqual([top]);
    expect(f.totals.page_views).toBeLessThan(a.totals.page_views);
    expect(f.totals.visitors).toBeLessThanOrEqual(a.totals.visitors);
  });
});

describe("mock speed insights", () => {
  beforeEach(() => {
    localStorage.setItem("mock_session", "1");
    resetMock();
    setMockRole("owner");
  });
  const get = async (q = "") => json<Insights>(await mockFetch("GET", `${SE2}/insights?${win}${q}`));

  it("is off until enabled, enabling needs admin and a plan that has it", async () => {
    expect((await mockFetch("GET", `${SE1}/insights?${win}`)).status).toBe(409);
    setMockRole("developer");
    expect((await mockFetch("PUT", `${SE1}/insights/config`, { enabled: true })).status).toBe(403);
    setMockRole("owner");
    db.planId = "hobby";
    expect((await mockFetch("PUT", `${SE1}/insights/config`, { enabled: true })).status).toBe(409);
    db.planId = "team";
    expect((await mockFetch("PUT", `${SE1}/insights/config`, { enabled: true })).status).toBe(200);
    expect((await mockFetch("GET", `${SE1}/insights?${win}`)).status).toBe(200);
  });

  it("summarizes the six metrics, each splitting its visits into good, needs improvement and poor", async () => {
    const d = await get();
    expect(d.metrics.map((m) => m.id)).toEqual(["res", "fcp", "lcp", "inp", "cls", "ttfb"]);
    for (const m of d.metrics) expect(m.dist.good + m.dist.ni + m.dist.poor).toBeCloseTo(1);
    const lcp = d.metrics.find((m) => m.id === "lcp")!;
    expect(lcp.score).toBe(scoreOf("lcp", lcp.value));
    const res = d.metrics.find((m) => m.id === "res")!;
    expect(res.value).toBe(resOf(Object.fromEntries(d.metrics.filter((m) => m.id !== "res").map((m) => [m.id, m.value])) as never));
    expect(d.samples).toBeGreaterThan(100);
    expect(d.series.length).toBeGreaterThan(5);
  });

  it("phones are slower, a higher percentile is slower, soft navigations are faster", async () => {
    const lcp = async (q: string) => (await get(`&metric=lcp${q}`)).metrics.find((m) => m.id === "lcp")!.value;
    const desk = await lcp("&device=desktop");
    expect(await lcp("&device=mobile")).toBeGreaterThan(desk);
    expect(await lcp("&device=desktop&pct=95")).toBeGreaterThan(desk);
    expect(await lcp("&device=desktop&nav=soft")).toBeLessThan(await lcp("&device=desktop&nav=hard"));
    expect((await get("&nav=soft")).samples).toBeLessThan((await get()).samples);
  });

  it("breaks the chosen metric down by route, path and country, busiest first", async () => {
    const d = await get("&metric=lcp");
    expect(d.routes.map((r) => r.key)).toContain("/pricing");
    expect(d.routes.map((r) => r.samples)).toEqual([...d.routes.map((r) => r.samples)].sort((a, b) => b - a));
    expect(d.paths.length).toBeGreaterThanOrEqual(d.routes.length);
    expect(d.routes[0]!.score).toBe(scoreOf("lcp", d.routes[0]!.value));
    expect(d.countries.map((c) => c.key)).toContain("US");
  });

  it("refuses what it does not know", async () => {
    for (const q of ["&device=tablet", "&metric=fps", "&pct=80", "&nav=sideways"]) expect((await mockFetch("GET", `${SE2}/insights?${win}${q}`)).status).toBe(400);
  });
});

describe("analytics page", () => {
  it("off: says what it is, shows demo data behind, and Enable turns it on", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/s/se-1/analytics");
    await screen.findByRole("main");
    expect(await screen.findByRole("heading", { name: "Web Analytics" })).toBeInTheDocument();
    expect(screen.getByText("Demo Data")).toBeInTheDocument();
    expect(screen.queryByRole("tablist", { name: "Metric" })).not.toBeInTheDocument(); // the demo is hidden from assistive tech and unclickable
    await user.click(main().getByRole("button", { name: "Enable" }));
    expect(await screen.findByRole("tablist", { name: "Metric" })).toBeInTheDocument();
    expect(db.web["se-1"]!.analytics.enabled).toBe(true);
  });

  it("off on a plan without it: says so and the button is off", async () => {
    openApp("/acme/p/p-1/s/se-1/analytics", undefined, (d) => { d.planId = "hobby"; });
    await screen.findByRole("main");
    expect(await screen.findByText("Upgrade to Pro to enable Web Analytics.")).toBeInTheDocument();
    expect(main().getByRole("button", { name: "Enable" })).toBeDisabled();
  });

  it("only an admin can enable it", async () => {
    openApp("/acme/p/p-1/s/se-1/analytics", "developer");
    await screen.findByRole("main");
    expect(await main().findByRole("button", { name: "Enable" })).toBeDisabled();
  });

  it("on: three numbers with changes, the chart follows the tab you pick", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/s/se-2/analytics");
    await screen.findByRole("main");
    const tabs = await screen.findByRole("tablist", { name: "Metric" });
    expect(within(tabs).getAllByRole("tab").map((t) => t.textContent!.replace(/[\d.%KM+-]+$/g, "").trim())).toEqual(["Visitors", "Page Views", "Bounce Rate"]);
    expect(screen.getByRole("region", { name: "Visitors" })).toBeInTheDocument();
    await user.click(within(tabs).getByRole("tab", { name: /Page Views/ }));
    expect(screen.getByRole("region", { name: "Page Views" })).toBeInTheDocument();
    expect(within(tabs).getByRole("tab", { name: /Page Views/ })).toHaveAttribute("aria-selected", "true");
  });

  it("clicking a row filters everything, and the chip takes it off again", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/p/p-1/s/se-2/analytics");
    await screen.findByRole("main");
    const countries = within(await screen.findByRole("region", { name: "Countries" }));
    const rows = await countries.findAllByRole("button");
    const name = rows[0]!.textContent!.replace(/\d+$/, "").trim().slice(-2);
    await user.click(rows[0]!);
    await waitFor(() => expect(router.state.location.search).toMatchObject({ filter: `country:${name}` }));
    expect(await screen.findByRole("button", { name: `Remove filter Countries: ${name}` })).toBeInTheDocument();
    await waitFor(() => expect(within(screen.getByRole("region", { name: "Countries" })).getAllByRole("button")).toHaveLength(1));
    await user.click(screen.getByRole("button", { name: `Remove filter Countries: ${name}` }));
    await waitFor(() => expect(router.state.location.search).not.toHaveProperty("filter"));
    await waitFor(() => expect(within(screen.getByRole("region", { name: "Countries" })).getAllByRole("button").length).toBeGreaterThan(1));
  });

  it("a card with tabs switches what it lists, and Clear all drops every filter", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/p/p-1/s/se-2/analytics?filter=country:US,browser:Chrome");
    await screen.findByRole("main");
    expect(await screen.findByRole("button", { name: "Remove filter Browsers: Chrome" })).toBeInTheDocument();
    const pages = within(await screen.findByRole("region", { name: "Pages" }));
    await user.click(pages.getByRole("tab", { name: "Routes" }));
    expect(pages.getByRole("tab", { name: "Routes" })).toHaveAttribute("aria-selected", "true");
    await user.click(screen.getByRole("button", { name: "Clear all" }));
    await waitFor(() => expect(router.state.location.search).not.toHaveProperty("filter"));
  });

  it("can be turned off from the menu, after asking", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/s/se-2/analytics");
    await screen.findByRole("main");
    await user.click(await main().findByRole("button", { name: "More Web Analytics actions" }));
    await user.click(await screen.findByRole("menuitem", { name: "Disable Web Analytics" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Disable" }));
    await waitFor(() => expect(db.web["se-2"]!.analytics.enabled).toBe(false));
    expect(await screen.findByRole("heading", { name: "Web Analytics" })).toBeInTheDocument();
  });
});

describe("speed insights page", () => {
  it("off: Get Started has a snippet per framework and Enable starts measuring", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/s/se-1/speed-insights");
    await screen.findByRole("main");
    const card = within(await screen.findByRole("region", { name: "Get Started" }));
    expect(card.getByText(/next\/script/)).toBeInTheDocument();
    await user.click(card.getByRole("button", { name: "Framework" }));
    await user.click(await screen.findByRole("menuitem", { name: "SvelteKit" }));
    expect(await card.findByText(/SvelteKit: add this/)).toBeInTheDocument();
    expect(card.getAllByRole("heading", { level: 4 }).map((h) => h.textContent)).toEqual(["Add the script", "Enable Speed Insights", "Deploy & visit your site"]);
    await user.click(card.getByRole("button", { name: "Enable Speed Insights" }));
    expect(await screen.findByText("No visits measured in this time range yet.")).toBeInTheDocument(); // nothing is measured from before it was on
    expect(db.web["se-1"]!.insights.enabled).toBe(true);
  });

  it("off on a plan without it: says so", async () => {
    openApp("/acme/p/p-1/s/se-1/speed-insights", undefined, (d) => { d.planId = "hobby"; });
    await screen.findByRole("main");
    expect(await screen.findByText("Upgrade to Pro to enable Speed Insights.")).toBeInTheDocument();
    expect(main().getByRole("button", { name: "Enable Speed Insights" })).toBeDisabled();
  });

  it("on: six metric cards, the score first and active, and a card to pick another", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/p/p-1/s/se-2/speed-insights");
    await screen.findByRole("main");
    const cards = within(await screen.findByRole("group", { name: "Metrics" }));
    expect(cards.getAllByRole("button").map((b) => b.getAttribute("aria-label"))).toEqual(["Real Experience Score", "First Contentful Paint", "Largest Contentful Paint", "Interaction to Next Paint", "Cumulative Layout Shift", "Time to First Byte"]);
    expect(cards.getByRole("button", { name: "Real Experience Score" })).toHaveAttribute("aria-pressed", "true");
    await user.click(cards.getByRole("button", { name: "Largest Contentful Paint" }));
    await waitFor(() => expect(router.state.location.search).toMatchObject({ metric: "lcp" }));
    expect(await screen.findByRole("region", { name: "Largest Contentful Paint" })).toBeInTheDocument();
    await waitFor(() => expect(within(screen.getByRole("group", { name: "Metrics" })).getByRole("button", { name: "Largest Contentful Paint" })).toHaveAttribute("aria-pressed", "true"));
  });

  it("device, percentile and navigation type go in the URL and change the numbers", async () => {
    const user = userEvent.setup();
    const router = openApp("/acme/p/p-1/s/se-2/speed-insights?metric=lcp");
    await screen.findByRole("main");
    const card = await screen.findByRole("region", { name: "Largest Contentful Paint" });
    const lcpValue = () => within(screen.getByRole("group", { name: "Metrics" })).getByRole("button", { name: "Largest Contentful Paint" }).textContent;
    await waitFor(() => expect(lcpValue()).toMatch(/\d/));
    const before = lcpValue();
    expect(within(card).getByText("Desktop")).toBeInTheDocument();
    await user.click(main().getByRole("radio", { name: "Mobile" }));
    await waitFor(() => expect(router.state.location.search).toMatchObject({ device: "mobile" }));
    await waitFor(() => expect(within(card).getByText("Mobile")).toBeInTheDocument());
    await waitFor(() => expect(lcpValue()).not.toBe(before));
    await user.click(within(card).getByRole("radio", { name: "P95" }));
    await waitFor(() => expect(router.state.location.search).toMatchObject({ pct: "95" }));
    await user.click(within(card).getByRole("radio", { name: "Soft" }));
    await waitFor(() => expect(router.state.location.search).toMatchObject({ nav: "soft" }));
  });

  it("lists routes and paths in three columns by how well they do, and countries below", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/s/se-2/speed-insights?metric=lcp");
    await screen.findByRole("main");
    const card = within(await screen.findByRole("region", { name: "Largest Contentful Paint" }));
    for (const h of ["Poor <50", "Needs Improvement 50–90", "Great >90"]) expect(await card.findByRole("region", { name: h })).toBeInTheDocument();
    expect(card.getAllByText("/pricing").length).toBeGreaterThan(0);
    await user.click(card.getByRole("tab", { name: "Paths" }));
    expect(card.getByRole("tab", { name: "Paths" })).toHaveAttribute("aria-selected", "true");
    expect(await card.findAllByText(/^\/blog\//)).not.toHaveLength(0);
    expect(within(screen.getByRole("region", { name: "Countries" })).getByText("US")).toBeInTheDocument();
  });

  it("can be turned off from the menu, after asking", async () => {
    const user = userEvent.setup();
    openApp("/acme/p/p-1/s/se-2/speed-insights");
    await screen.findByRole("main");
    await user.click(await main().findByRole("button", { name: "More Speed Insights actions" }));
    await user.click(await screen.findByRole("menuitem", { name: "Disable Speed Insights" }));
    await user.click(within(await screen.findByRole("dialog")).getByRole("button", { name: "Disable" }));
    await waitFor(() => expect(db.web["se-2"]!.insights.enabled).toBe(false));
    expect(await screen.findByRole("region", { name: "Get Started" })).toBeInTheDocument();
  });
});
