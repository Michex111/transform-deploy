import { RouterProvider, Outlet, createMemoryHistory, createRootRoute, createRoute, createRouter } from "@tanstack/react-router";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState, type ReactNode } from "react";
import { mockFetch } from "@/api/mock";
import { db } from "@/api/mock/data";
import { ActionBuilder, ConditionBuilder } from "@/components/app/condition-builder";
import { BarList } from "@/components/app/bar-list";
import { ChartCard } from "@/components/app/chart-card";
import { CodeTabs } from "@/components/app/code-tabs";
import { ResourceTable } from "@/components/app/resource-table";
import { StatStrip } from "@/components/app/stat-strip";
import { StagedChanges, type StagedChange } from "@/components/app/staged-changes";
import { Steps } from "@/components/app/steps";
import { TimeRange, useUrlRange } from "@/components/app/time-range";
import { TopNCard } from "@/components/app/top-n-card";
import { UpsellBanner } from "@/components/app/upsell-banner";
import { PlaceholderPage } from "@/features/platform/placeholder";
import { PLATFORM_PANELS } from "@/components/app/sidebar/platform";
import { ConfirmDialog } from "@/components/ui/confirm";
import { actionError, defaultAction, groupsError, newCondition, type ActionDef, type Attr, type Groups } from "@/lib/conditions";
import { timeWindow } from "@/lib/timerange";
import { openApp } from "../support/app";

const mainNav = () => screen.getByRole("navigation", { name: "Main", hidden: true });
const panel = () => screen.getByLabelText("Panel", { selector: "div", exact: true });

/** A one-page router around a component, for the pieces that read the URL. */
function harness(ui: () => ReactNode, path = "/") {
  const root = createRootRoute({ component: Outlet });
  const idx = createRoute({ getParentRoute: () => root, path: "/", component: ui });
  const router = createRouter({ routeTree: root.addChildren([idx]), history: createMemoryHistory({ initialEntries: [path] }) });
  render(<QueryClientProvider client={new QueryClient()}><RouterProvider router={router} /></QueryClientProvider>);
  return router;
}

describe("platform navigation", () => {
  it("adds the platform rows to each scope", async () => {
    openApp("/acme");
    await screen.findByRole("heading", { level: 1, name: "Projects" });
    expect(within(mainNav()).getAllByRole("link").map((a) => a.textContent)).toEqual(["Projects", "Activity", "Observability", "Storage", "Sandboxes", "Drives", "Members", "Usage", "Audit log", "Settings"]);
  });

  it("lists the service's platform pages", async () => {
    openApp("/acme/p/p-1/s/se-1");
    await screen.findByRole("heading", { level: 1, name: /Overview|api/i });
    const names = within(mainNav()).getAllByRole("link").map((a) => a.textContent);
    for (const n of ["Traces", "Analytics", "Speed Insights", "Observability", "Firewall", "CDN"]) expect(names).toContain(n);
  });

  it("drills into a panel with section headings and shows the Panel / Page crumb", async () => {
    const router = openApp("/acme/p/p-1/s/se-1/observability/query");
    await screen.findByRole("heading", { level: 1, name: "Query" });
    expect(panel()).not.toHaveAttribute("inert");
    for (const h of ["Compute", "Edge", "Deployments", "Storage"]) expect(within(panel()).getByText(h)).toBeInTheDocument();
    expect(within(panel()).getByRole("link", { name: "Query" })).toHaveAttribute("aria-current", "page");
    // Sandboxes is an org-level page of this panel; a service does not have it.
    expect(within(panel()).queryByRole("link", { name: "Sandboxes" })).not.toBeInTheDocument();
    const crumb = screen.getByRole("navigation", { name: "Breadcrumb" });
    expect(crumb).toHaveTextContent("Observability/Query");
    expect(within(crumb).getByText("Query")).toHaveAttribute("aria-current", "page");
    expect(router.state.location.pathname).toBe("/acme/p/p-1/s/se-1/observability/query");
  });

  it("shows only the panel name on a panel's overview, and has Sandboxes in the org's observability", async () => {
    openApp("/acme/observability");
    await screen.findByRole("heading", { level: 1, name: "Observability" });
    expect(screen.queryByRole("navigation", { name: "Breadcrumb" })).not.toBeInTheDocument();
    expect(within(panel()).getByRole("link", { name: "Sandboxes" })).toBeInTheDocument();
  });

  it("opens a nested panel and Back pops one level before the root list", async () => {
    const user = userEvent.setup();
    const saved = PLATFORM_PANELS.firewall!;
    PLATFORM_PANELS.firewall = { ...saved, links: [...saved.links, { label: "More CDN", panel: "cdn" }] };
    try {
      openApp("/acme/p/p-1/s/se-1/firewall");
      await screen.findByRole("heading", { level: 1, name: "Firewall" });
      await user.click(within(panel()).getByRole("button", { name: "More CDN" }));
      expect(within(panel()).getByText("Routing Rules")).toBeInTheDocument();
      await user.click(screen.getByRole("button", { name: "Back" }));
      expect(within(panel()).getByText("Persistent Actions")).toBeInTheDocument();
      expect(mainNav()).toHaveAttribute("inert");
      await user.click(screen.getByRole("button", { name: "Back" }));
      expect(mainNav()).not.toHaveAttribute("inert");
    } finally {
      PLATFORM_PANELS.firewall = saved;
    }
  });

  it("every area has a built page: none of them still says Coming soon", async () => {
    for (const path of ["/acme/drives", "/acme/sandboxes/snapshots", "/acme/observability/notebooks", "/acme/observability/disks", "/acme/p/p-1/s/se-1/observability/disks", "/acme/p/p-1/daemons", "/acme/p/p-1/stores"]) {
      const { unmount } = render(<></>);
      unmount();
      const router = openApp(path);
      await screen.findByRole("main");
      await waitFor(() => expect(router.state.status).toBe("idle"));
      expect(screen.queryByText("Coming soon")).not.toBeInTheDocument();
      cleanup();
    }
  });

  it("a row without a page of its own says Coming soon", async () => {
    harness(() => <PlaceholderPage />);
    expect((await screen.findAllByText("Coming soon")).length).toBeGreaterThan(0);
    expect(document.body.textContent).not.toMatch(/PLATFORM_PLAN|\.md/); // our file names mean nothing to a customer
  });
});

describe("TimeRange", () => {
  const Page = ({ gates }: { gates?: { pro?: boolean; plus?: boolean } }) => <TimeRange {...useUrlRange("12h")} gates={gates} />;

  it("writes the range to the URL and does not write the default", async () => {
    const user = userEvent.setup();
    const router = harness(() => <Page />);
    await user.click(await screen.findByRole("button", { name: "Time range" }));
    await user.click(screen.getByRole("menuitem", { name: "Last 6 hours" }));
    await waitFor(() => expect((router.state.location.search as Record<string, unknown>).range).toBe("6h"));
    await user.click(screen.getByRole("button", { name: "Time range" }));
    await user.click(screen.getByRole("menuitem", { name: "Last 12 hours" }));
    await waitFor(() => expect((router.state.location.search as Record<string, unknown>).range).toBeUndefined());
  });

  it("shows plan-gated ranges locked under their heading", async () => {
    const user = userEvent.setup();
    harness(() => <Page gates={{ pro: false, plus: false }} />);
    await user.click(await screen.findByRole("button", { name: "Time range" }));
    expect(screen.getByText("Upgrade to Pro")).toBeInTheDocument();
    expect(screen.getByText("Observability Plus")).toBeInTheDocument();
    expect(screen.getByRole("menuitem", { name: "Last 24 hours" })).toHaveAttribute("aria-disabled", "true");
    expect(screen.getByRole("menuitem", { name: "Last 30 days" })).toHaveAttribute("aria-disabled", "true");
    expect(screen.getByRole("menuitem", { name: "Last hour" })).not.toHaveAttribute("aria-disabled");
  });

  it("applies a custom range", async () => {
    const user = userEvent.setup();
    const router = harness(() => <Page />);
    await user.click(await screen.findByRole("button", { name: "Custom range" }));
    await user.type(screen.getByLabelText("From"), "2026-12-01T10:00");
    await user.type(screen.getByLabelText("To"), "2026-12-02T10:00");
    await user.click(screen.getByRole("button", { name: "Apply" }));
    await waitFor(() => expect((router.state.location.search as Record<string, unknown>).range).toBe("custom"));
    expect((router.state.location.search as Record<string, unknown>).since).toMatch(/^2026-12-01T/);
  });

  it("turns a range into a window", () => {
    expect(timeWindow("1h", undefined, undefined, 10_000_000)).toEqual({ from: 10_000_000 - 3_600_000, to: 10_000_000 });
    expect(timeWindow("custom", "2026-01-01T00:00:00Z", "2026-01-02T00:00:00Z")).toEqual({ from: Date.parse("2026-01-01T00:00:00Z"), to: Date.parse("2026-01-02T00:00:00Z") });
  });
});

describe("StagedChanges", () => {
  function Harness({ canPublish = true }: { canPublish?: boolean }) {
    const [changes, setChanges] = useState<StagedChange[]>([{ id: "1", text: "You created IP Blocking Rule for host * on IP 203.0.113.7", at: "Just now" }]);
    return (
      <div>
        <StagedChanges changes={changes} canPublish={canPublish} onPublish={() => { setChanges([]); }} onDiscard={() => { setChanges([]); }} />
        <button onClick={() => setChanges([...changes, { id: String(changes.length + 1), text: "You deleted a rule", at: "Just now" }])}>stage another</button>
        <span data-testid="count">{changes.length}</span>
      </div>
    );
  }

  it("counts the changes, reminds, lists them and publishes", async () => {
    const user = userEvent.setup();
    render(<Harness />);
    expect(screen.getByLabelText("1 staged")).toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent("Review changes to publish the updated Firewall configuration to production");
    await user.click(screen.getAllByRole("button", { name: /Review Changes/ })[0]!);
    const dlg = await screen.findByRole("dialog", { name: "Review Change" });
    expect(within(dlg).getByText(/IP Blocking Rule for host \* on IP 203.0.113.7/)).toBeInTheDocument();
    await user.click(within(dlg).getByRole("button", { name: "Publish" }));
    await waitFor(() => expect(screen.getByTestId("count")).toHaveTextContent("0"));
    expect(screen.queryByRole("button", { name: /Review Changes/ })).not.toBeInTheDocument();
  });

  it("discards everything", async () => {
    const user = userEvent.setup();
    render(<Harness />);
    await user.click(screen.getAllByRole("button", { name: /Review Changes/ })[0]!);
    await user.click(await screen.findByRole("button", { name: "Discard All Changes" }));
    await waitFor(() => expect(screen.getByTestId("count")).toHaveTextContent("0"));
  });

  it("dismisses the reminder, and shows it again for the next change", async () => {
    const user = userEvent.setup();
    render(<Harness />);
    await user.click(screen.getByRole("button", { name: "Dismiss" }));
    expect(screen.queryByRole("status")).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "stage another" }));
    expect(screen.getByRole("status")).toBeInTheDocument();
    expect(screen.getByLabelText("2 staged")).toBeInTheDocument();
  });

  it("disables Publish for someone who may not publish", async () => {
    const user = userEvent.setup();
    render(<Harness canPublish={false} />);
    await user.click(screen.getAllByRole("button", { name: /Review Changes/ })[0]!);
    expect(await screen.findByRole("button", { name: "Publish" })).toBeDisabled();
  });
});

describe("ConfirmDialog with several phrases", () => {
  it("stays disabled until every phrase is typed", async () => {
    const user = userEvent.setup();
    render(<ConfirmDialog open onOpenChange={() => {}} title="Delete Blob" requireText={["acme-blob", "delete my blob"]} confirmLabel="Delete" onConfirm={() => {}} />);
    const del = screen.getByRole("button", { name: "Delete" });
    expect(del).toBeDisabled();
    await user.type(screen.getByLabelText("Type acme-blob to confirm"), "acme-blob");
    expect(del).toBeDisabled();
    await user.type(screen.getByLabelText("Type delete my blob to confirm"), "delete my blob");
    expect(del).toBeEnabled();
  });
});

const ATTRS: Attr[] = [
  { id: "path", label: "Request Path", hint: "Normalized URL path" },
  { id: "method", label: "Method", hint: "HTTP method", options: ["GET", "POST"] },
  { id: "header", label: "Request Header", hint: "HTTP header", keyed: true },
];
const ACTIONS: ActionDef[] = [
  { id: "log", label: "Log", hint: "Log traffic", fields: [] },
  { id: "redirect", label: "Redirect", hint: "Redirect", fields: [{ id: "to", label: "to", placeholder: "https://example.com/:path*" }, { id: "status", label: "with", options: [{ value: "302", label: "302 - Found" }, { value: "301", label: "301 - Moved" }] }] },
];

describe("condition builder", () => {
  function Rule() {
    const [groups, setGroups] = useState<Groups>([[newCondition("path")]]);
    return <ConditionBuilder attrs={ATTRS} groups={groups} onChange={setGroups} />;
  }

  it("adds a condition with AND and a group with the menu, and removes one", async () => {
    const user = userEvent.setup();
    render(<Rule />);
    expect(screen.getAllByLabelText("Attribute")).toHaveLength(1);
    expect(screen.getByText("If")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "AND" }));
    expect(screen.getAllByLabelText("Attribute")).toHaveLength(2);
    expect(screen.getByText("And")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "More ways to add" }));
    await user.click(await screen.findByRole("menuitem", { name: "Add condition group (OR)" }));
    expect(screen.getAllByLabelText("Attribute")).toHaveLength(3);
    expect(screen.getByText("OR")).toBeInTheDocument();
    await user.click(screen.getAllByRole("button", { name: "Remove condition" })[0]!);
    expect(screen.getAllByLabelText("Attribute")).toHaveLength(2);
  });

  it("asks for a name for header attributes and a list for 'is any of'", async () => {
    const user = userEvent.setup();
    render(<Rule />);
    await user.click(screen.getByRole("button", { name: "Attribute" }));
    await user.click(await screen.findByRole("menuitem", { name: /Request Header/ }));
    expect(screen.getByLabelText("Name")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Operator" }));
    await user.click(await screen.findByRole("menuitem", { name: "Is any of" }));
    expect(screen.getByLabelText("Value")).toHaveAttribute("placeholder", "a, b, c");
  });

  it("validates conditions and actions", () => {
    const c = newCondition("path");
    expect(groupsError([[c]], ATTRS)).toBe("Request Path needs a value.");
    expect(groupsError([[{ ...c, value: "/api" }]], ATTRS)).toBeUndefined();
    expect(groupsError([[{ ...c, op: "regex", value: "(" }]], ATTRS)).toMatch(/regular expression/);
    expect(groupsError([[{ ...newCondition("header"), value: "x" }]], ATTRS)).toBe("Request Header needs a name.");
    expect(groupsError([], ATTRS)).toBe("Add at least one condition.");
    expect(actionError(defaultAction(ACTIONS[1]!), ACTIONS)).toBe("Redirect: to is required.");
    expect(actionError({ action: "redirect", params: { to: "https://x.test", status: "301" } }, ACTIONS)).toBeUndefined();
  });

  it("changes an action's fields when another action is picked", async () => {
    const user = userEvent.setup();
    function Then() {
      const [v, setV] = useState(defaultAction(ACTIONS[0]!));
      return <ActionBuilder actions={ACTIONS} value={v} onChange={setV} />;
    }
    render(<Then />);
    expect(screen.queryByLabelText("to")).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Action" }));
    await user.click(await screen.findByRole("menuitem", { name: /Redirect/ }));
    expect(screen.getByLabelText("to")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "with" })).toHaveTextContent("302 - Found");
  });
});

describe("display pieces", () => {
  it("StatStrip shows more on demand, and locks a gated value", async () => {
    const user = userEvent.setup();
    render(<StatStrip stats={[{ label: "Active CPU", tag: "P75", value: "30ms" }, { label: "Time to First Byte", tag: "P75", value: "9ms", locked: true }]} more={[{ label: "Cold Start", tag: "%", value: "100%" }]} />);
    expect(screen.getByText("30ms")).toBeInTheDocument();
    expect(screen.getByLabelText("Not in your plan")).toBeInTheDocument();
    expect(screen.queryByText("Cold Start")).not.toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Show more metrics" }));
    expect(screen.getByText("Cold Start")).toBeInTheDocument();
  });

  it("BarList sizes bars to the largest value and reports a click", async () => {
    const user = userEvent.setup();
    const picked: string[] = [];
    render(<BarList valueLabel="Visitors" rows={[{ key: "a", label: "/", value: 100 }, { key: "b", label: "/pricing", value: 50, display: "50" }]} onSelect={(r) => picked.push(r.key)} />);
    await user.click(screen.getByRole("button", { name: /\/pricing/ }));
    expect(picked).toEqual(["b"]);
    const bars = document.querySelectorAll<HTMLElement>("li span[aria-hidden]");
    expect(bars[0]!.style.width).toBe("100%");
    expect(bars[1]!.style.width).toBe("50%");
    expect(render(<BarList rows={[]} />).container).toHaveTextContent("No data");
  });

  it("TopNCard shows the biggest rows, a menu per row, and all of them when expanded", async () => {
    const user = userEvent.setup();
    const hit: string[] = [];
    const rows = Array.from({ length: 7 }, (_, i) => ({ key: `r${i}`, label: `10.0.0.${i}`, count: 70 - i }));
    render(<TopNCard title="Top IPs" rows={rows} limit={5} actions={(r) => [{ label: "Add rule", onSelect: () => hit.push(r.label) }]} />);
    const card = screen.getByRole("region", { name: "Top IPs" });
    expect(within(card).getAllByRole("listitem")).toHaveLength(5);
    await user.click(within(card).getByRole("button", { name: "Actions for 10.0.0.0" }));
    await user.click(await screen.findByRole("menuitem", { name: "Add rule" }));
    expect(hit).toEqual(["10.0.0.0"]);
    await user.click(within(card).getByRole("button", { name: "Expand Top IPs" }));
    expect(within(await screen.findByRole("dialog")).getAllByRole("listitem")).toHaveLength(7);
  });

  it("ResourceTable searches, pages, switches group-by and drills into a row", async () => {
    const user = userEvent.setup();
    const clicked: string[] = [];
    const rows = Array.from({ length: 12 }, (_, i) => ({ id: `r${i}`, name: i % 2 ? `blog-${i}` : `docs-${i}` }));
    function T() {
      const [by, setBy] = useState("routes");
      return (
        <ResourceTable
          columns={[{ id: "n", header: "Routes", cell: (r: { name: string }) => r.name }]}
          rows={rows}
          getKey={(r) => r.id}
          search={{ placeholder: "Search", text: (r) => r.name }}
          groupBy={{ value: by, onChange: setBy, pills: 2, options: [{ value: "routes", label: "Routes" }, { value: "paths", label: "Paths" }, { value: "bot", label: "Bot Name" }] }}
          onRowClick={(r) => clicked.push(r.id)}
        />
      );
    }
    render(<T />);
    expect(screen.getAllByRole("row")).toHaveLength(11); // header + 10
    expect(screen.getByText("1 of 2")).toBeInTheDocument();
    await user.click(screen.getByRole("button", { name: "Next page" }));
    expect(screen.getByText("2 of 2")).toBeInTheDocument();
    await user.type(screen.getByLabelText("Search"), "blog");
    expect(screen.getAllByRole("row")).toHaveLength(7); // header + 6
    await user.click(screen.getByText("blog-1"));
    expect(clicked).toEqual(["r1"]);
    await user.click(screen.getByRole("radio", { name: "Paths" }));
    expect(screen.getByRole("radio", { name: "Paths" })).toHaveAttribute("aria-checked", "true");
    await user.click(screen.getByRole("button", { name: "More group-by options" }));
    await user.click(await screen.findByRole("menuitem", { name: "Bot Name" }));
    expect(screen.getByRole("button", { name: "More group-by options" })).toHaveTextContent("Bot Name");
  });

  it("CodeTabs numbers the lines and switches tabs", async () => {
    const user = userEvent.setup();
    render(<CodeTabs title="Sandbox Shell" tabs={[{ label: "npm", code: "npm i @x/y" }, { label: "pnpm", code: "pnpm add @x/y\nline two" }]} />);
    expect(screen.getByText("npm i @x/y")).toBeInTheDocument();
    await user.click(screen.getByRole("tab", { name: "pnpm" }));
    expect(screen.getByText("pnpm add @x/y")).toBeInTheDocument();
    expect(screen.getByText("2")).toBeInTheDocument();
  });

  it("Steps numbers its steps and UpsellBanner remembers being dismissed", async () => {
    const user = userEvent.setup();
    localStorage.removeItem("upsell:t");
    render(<><Steps steps={[{ title: "Create the Sandbox" }, { title: "Start the agent" }]} /><UpsellBanner dismissKey="t" onAction={() => {}}>Upgrade to get more</UpsellBanner></>);
    expect(screen.getAllByRole("listitem").map((l) => l.textContent)).toEqual(["1Create the Sandbox", "2Start the agent"]);
    await user.click(screen.getByRole("button", { name: "Dismiss banner" }));
    expect(screen.queryByText("Upgrade to get more")).not.toBeInTheDocument();
    expect(localStorage.getItem("upsell:t")).toBe("1");
  });

  it("ChartCard hides a series from its legend and opens full size", async () => {
    const user = userEvent.setup();
    const data = Array.from({ length: 5 }, (_, i) => ({ t: 1000 + i * 60, a: i, b: 5 - i }));
    render(<ChartCard title="Errors" data={data} series={[{ key: "a", label: "Error", value: "0%", color: "red" }, { key: "b", label: "Timeout", value: "0%", color: "orange" }]} legend expandable onExplore={() => {}} />);
    const card = screen.getByRole("region", { name: "Errors" });
    const legend = within(card).getByRole("button", { name: "Error" });
    expect(legend).toHaveAttribute("aria-pressed", "true");
    await user.click(legend);
    expect(legend).toHaveAttribute("aria-pressed", "false");
    expect(within(card).getByRole("button", { name: "Explore query" })).toBeInTheDocument();
    await user.click(within(card).getByRole("button", { name: "Expand Errors" }));
    expect(await screen.findByRole("dialog", { name: "Errors" })).toBeInTheDocument();
  });
});

describe("mock edge traffic and plan limits", () => {
  const url = (q: string) => `/api/v1/orgs/acme/service-envs/se-1/edge/summary?${q}`;
  const at = Math.floor(Date.now() / 60_000) * 60;

  it("is repeatable and adds up", async () => {
    const q = `from=${at - 3600 * 6}&to=${at}&group=route`;
    const a = (await (await mockFetch("GET", url(q))).json()) as { total: number; series: { requests: number }[]; groups: { key: string; requests: number }[] };
    const b = (await (await mockFetch("GET", url(q))).json()) as { total: number };
    expect(a.total).toBeGreaterThan(100);
    expect(b.total).toBe(a.total);
    expect(a.series.reduce((s, x) => s + x.requests, 0)).toBe(a.total);
    expect(a.groups.reduce((s, g) => s + g.requests, 0)).toBe(a.total);
    expect(a.groups.map((g) => g.key)).toContain("/v1/orders");
    expect(a.groups[0]!.requests).toBeGreaterThanOrEqual(a.groups[1]!.requests);
  });

  it("groups by another dimension and refuses nonsense", async () => {
    const byStatus = (await (await mockFetch("GET", url(`from=${at - 3600}&to=${at}&group=status`))).json()) as { groups: { key: string }[] };
    expect(byStatus.groups.map((g) => g.key)).toContain("200");
    expect((await mockFetch("GET", url(`from=${at - 3600}&to=${at}&group=nope`))).status).toBe(400);
    expect((await mockFetch("GET", url(`from=${at}&to=${at - 10}`))).status).toBe(400);
    expect((await mockFetch("GET", "/api/v1/orgs/acme/service-envs/nope/edge/summary")).status).toBe(404);
  });

  it("thins long ranges but keeps the totals in proportion", async () => {
    const day = (await (await mockFetch("GET", url(`from=${at - 86_400}&to=${at}`))).json()) as { total: number };
    const month = (await (await mockFetch("GET", url(`from=${at - 86_400 * 30}&to=${at}`))).json()) as { total: number };
    expect(month.total).toBeGreaterThan(day.total * 10);
  });

  it("says what each plan includes", async () => {
    db.planId = "hobby";
    const hobby = (await (await mockFetch("GET", "/api/v1/orgs/acme/platform-limits")).json()) as { limits: { pro_ranges: boolean; firewall: { rules: number } } };
    expect(hobby.limits.pro_ranges).toBe(false);
    expect(hobby.limits.firewall.rules).toBe(3);
    db.planId = "team";
    const team = (await (await mockFetch("GET", "/api/v1/orgs/acme/platform-limits")).json()) as { limits: { pro_ranges: boolean } };
    expect(team.limits.pro_ranges).toBe(true);
  });
});

describe("chart legends and empty charts", () => {
  it("has one legend entry per series, holding its value", () => {
    render(<ChartCard title="Errors" data={[{ t: 1, a: 3 }, { t: 2, a: 1 }]} series={[{ key: "a", label: "Error", value: "4", color: "red" }]} legend />);
    const card = screen.getByRole("region", { name: "Errors" });
    expect(within(card).getAllByText("Error")).toHaveLength(1);
    expect(within(card).getByRole("button", { name: "Error" })).toHaveAccessibleDescription("4");
  });

  it("says there is no data instead of drawing a line along zero", () => {
    render(<ChartCard title="Errors" expandable data={[{ t: 1, a: 0 }, { t: 2, a: 0 }]} series={[{ key: "a", label: "Error", value: "0", color: "red" }]} />);
    expect(screen.getByText("No data in this time range")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Expand Errors" })).not.toBeInTheDocument();
  });
});
