import { useState } from "react";
import { BarList } from "@/components/app/bar-list";
import { ChartCard } from "@/components/app/chart-card";
import { ActionBuilder, ConditionBuilder } from "@/components/app/condition-builder";
import { CodeTabs } from "@/components/app/code-tabs";
import { EnvSelect } from "@/components/app/env-select";
import { PillCell, ResourceTable } from "@/components/app/resource-table";
import { StagedChanges, type StagedChange } from "@/components/app/staged-changes";
import { StatStrip } from "@/components/app/stat-strip";
import { Steps } from "@/components/app/steps";
import { TimeRange, useUrlRange } from "@/components/app/time-range";
import { TopNCard } from "@/components/app/top-n-card";
import { UpsellBanner } from "@/components/app/upsell-banner";
import { defaultAction, newCondition, type ActionDef, type Attr, type Groups } from "@/lib/conditions";

const ATTRS: Attr[] = [
  { id: "path", label: "Request Path", hint: "Normalized URL path of the request excluding query" },
  { id: "method", label: "Method", hint: "HTTP method of the incoming request", options: ["GET", "POST", "PUT", "DELETE"] },
  { id: "header", label: "Request Header", hint: "HTTP header key and value from request", keyed: true },
  { id: "country", label: "Country", hint: "Client country derived from IP address" },
];
const ACTIONS: ActionDef[] = [
  { id: "log", label: "Log", hint: "Log traffic without taking further action", fields: [] },
  { id: "deny", label: "Deny", hint: "Block traffic from accessing your site", fields: [] },
  { id: "redirect", label: "Redirect", hint: "Send the client elsewhere", fields: [{ id: "to", label: "to", placeholder: "https://example.com/:path*" }, { id: "status", label: "with", options: [{ value: "302", label: "302 - Found" }, { value: "301", label: "301 - Moved Permanently" }] }] },
];
const DATA = Array.from({ length: 48 }, (_, t) => ({ t: 1_000_000 + t * 900, ok: 20 + ((t * 7) % 13), err: t % 11 === 0 ? 3 : 0 }));
const ROWS = Array.from({ length: 14 }, (_, i) => ({ id: `r${i}`, route: ["/v1/orders", "/v1/users/:id", "/healthz", "/v1/catalog"][i % 4]! + (i > 3 ? `/${i}` : ""), n: 900 - i * 47 }));

/** The pieces the platform pages share, in one place (phase 12). Not routed anywhere else. */
export function PlatformShowcase() {
  const range = useUrlRange("12h");
  const [env, setEnv] = useState<string>();
  const [groups, setGroups] = useState<Groups>([[newCondition("path")]]);
  const [action, setAction] = useState(defaultAction(ACTIONS[2]!));
  const [by, setBy] = useState("routes");
  const [staged, setStaged] = useState<StagedChange[]>([{ id: "1", text: "You created IP Blocking Rule for host * on IP 203.0.113.7", at: "Just now" }]);
  return (
    <section aria-label="Platform pieces" className="space-y-6">
      <h2 className="text-xl font-semibold tracking-[var(--tracking-ui)]">Platform pieces</h2>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <EnvSelect envs={["production", "staging"]} value={env} onChange={setEnv} />
        <div className="flex items-center gap-2">
          <StagedChanges changes={staged} onPublish={() => setStaged([])} onDiscard={() => setStaged([])} />
          <TimeRange {...range} gates={{ pro: false, plus: false }} />
        </div>
      </div>
      <UpsellBanner actionLabel="Upgrade" onAction={() => {}}><b>Upgrade to Pro</b> to get custom alerts, custom queries and 30-day retention.</UpsellBanner>
      <div className="grid gap-3 md:grid-cols-2">
        <ChartCard title="Invocations" legend expandable onExplore={() => {}} data={DATA} series={[{ key: "ok", label: "2XX", value: "1.2K", color: "var(--ds-blue-700)" }, { key: "err", label: "5XX", value: "12", color: "var(--ds-red-700)" }]} />
        <TopNCard title="Top IPs" rows={Array.from({ length: 7 }, (_, i) => ({ key: `i${i}`, label: `54.183.149.${10 + i}`, count: 90 - i * 9, series: [1, 3, 2, 6, 4, 8, 5, 9, 4, 3, 6, 2] }))} actions={(r) => [{ label: "Add rule for this value", onSelect: () => void r }, { label: "Copy", onSelect: () => void r }]} />
      </div>
      <StatStrip stats={[{ label: "Active CPU", tag: "P75", value: "30ms" }, { label: "Memory Usage", tag: "Avg", value: "212 MB / 2.05 GB" }, { label: "CPU Throttle", tag: "P75", value: "–" }, { label: "Time to First Byte", tag: "P75", value: "9ms", locked: true }, { label: "Restarts", tag: "%", value: "100%" }]} more={[{ label: "Disk", tag: "Avg", value: "42%" }]} />
      <div className="grid gap-3 md:grid-cols-2">
        <div className="rounded-md bg-surface p-2 shadow-card"><BarList valueLabel="Visitors" onSelect={() => {}} rows={[{ key: "1", label: "/", value: 4400, display: "4.4K" }, { key: "2", label: "/pricing", value: 2500, display: "2.5K" }, { key: "3", label: "/blog", value: 1900, display: "1.9K" }, { key: "4", label: "/docs", value: 1500, display: "1.5K" }]} /></div>
        <CodeTabs title="Sandbox Shell" tabs={[{ label: "npm", code: "npm i @transform/insights" }, { label: "pnpm", code: "pnpm add @transform/insights" }, { label: "yarn", code: "yarn add @transform/insights" }]} />
      </div>
      <ResourceTable
        columns={[{ id: "route", header: "Routes", sort: (r: (typeof ROWS)[number]) => r.route, cell: (r) => <span className="font-mono">{r.route}</span> }, { id: "n", header: "Requests", sort: (r) => r.n, cell: (r) => <PillCell value={r.n} series={[1, 4, 2, 6, 3, 8, 5]} /> }]}
        rows={ROWS}
        getKey={(r) => r.id}
        search={{ placeholder: "Search", text: (r) => r.route }}
        groupBy={{ value: by, onChange: setBy, pills: 3, options: [{ value: "routes", label: "Routes" }, { value: "paths", label: "Paths" }, { value: "bot", label: "Bot Name" }, { value: "ua", label: "User Agent" }, { value: "ip", label: "Client IP" }] }}
        onRowClick={() => {}}
      />
      <div className="rounded-md bg-surface p-4 shadow-card">
        <Steps steps={[{ title: "Create the Sandbox", description: "One command creates a sandbox and opens its shell." }, { title: "Start the Coding Agent", description: "Claude, Codex and OpenCode are pre-installed." }]} />
      </div>
      <div className="space-y-3">
        <ConditionBuilder attrs={ATTRS} groups={groups} onChange={setGroups} />
        <ActionBuilder actions={ACTIONS} value={action} onChange={setAction} />
      </div>
    </section>
  );
}
