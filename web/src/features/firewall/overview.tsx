import { LoadErrorCard } from "@/components/app/load-error";
import { Bell, ShieldAlert, ShieldCheck } from "lucide-react";
import { ChartCard } from "@/components/app/chart-card";
import { EmptyState } from "@/components/app/empty-state";
import { NavLink } from "@/components/app/nav-link";
import { Pill } from "@/components/app/pill";
import { Button } from "@/components/ui/button";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { number } from "@/lib/format";
import { FW_ACTIONS_SERIES, actionLabel, isRateLimit } from "@/lib/firewall";
import { useFwTraffic } from "@/api/firewall";
import { useAlerts } from "@/api/observability";
import { paths } from "@/lib/paths";
import { when } from "@/lib/format";
import { FwHeader, FwRange, useFw } from "./shared";

export const BOT_LABEL = { off: "Inactive", log: "Log", challenge: "Challenge" } as const;

function Row({ href, label, value, tone }: { href: string; label: string; value: string; tone?: "ok" | "warn" }) {
  return (
    <NavLink href={href} className="flex h-10 items-center justify-between rounded-md px-2 hover:bg-hover">
      <span>{label}</span>
      <span className={tone === "ok" ? "text-teal" : tone === "warn" ? "text-amber" : "text-muted"}>{value}</span>
    </NavLink>
  );
}

export function FirewallOverview() {
  const fw = useFw();
  const t = useFwTraffic(fw.org, fw.se, fw.range, "rule");
  const live = fw.live;
  const attack = fw.state?.attack.enabled;
  const alerts = useAlerts(fw.org);
  const mine = (alerts.data ?? []).filter((a) => a.query.service_env === fw.se);
  const noAlerts = fw.limits?.alerts === 0;
  const alertsHref = paths.serviceArea(fw.org, fw.projectId, fw.se, "observability", "alerts");
  const hits = new Map((t.data?.groups ?? []).map((g) => [g.key, g.count]));
  const enforced = (live?.rules ?? []).filter((r) => r.enabled);
  const ax = { startLabel: fw.range.value === "custom" ? "Start" : `${fw.range.value} ago` };
  return (
    <div className="mx-auto max-w-6xl p-6">
      <FwHeader fw={fw} title="Firewall" extra={<FwRange fw={fw} />} />
      {attack && (
        <div role="alert" className="mb-4 flex items-center gap-3 rounded-md bg-red/10 p-3 text-red">
          <ShieldAlert className="size-5" strokeWidth={1.5} />
          <span className="flex-1"><b>Attack Mode is on.</b> Every visitor is challenged{fw.state?.attack.until ? ` until ${new Date(fw.state.attack.until).toLocaleString("en", { hour: "2-digit", minute: "2-digit", hour12: false, month: "short", day: "numeric" })}` : " until you turn it off"}.</span>
        </div>
      )}
      <div className="grid gap-4 lg:grid-cols-[320px_1fr]">
        <Card>
          <div className="flex items-center gap-3 p-4">
            <span className={`flex size-10 items-center justify-center rounded-full ${attack ? "bg-red/15 text-red" : "bg-teal/15 text-teal"}`}><ShieldCheck className="size-5" strokeWidth={1.5} /></span>
            <div>
              <div className="font-semibold">{attack ? "Attack Mode is on" : "Firewall is active"}</div>
              <div className="text-muted">{attack ? "Visitors are being challenged" : "All systems normal"}</div>
            </div>
          </div>
          <div className="border-t border-line p-2">
            <Row href={`${fw.base}/rules`} label="System Mitigations" value="Active" tone="ok" />
            <Row href={`${fw.base}/rules`} label="Custom Rules" value={String((live?.rules ?? []).filter((r) => !isRateLimit(r)).length)} />
            <Row href={`${fw.base}/rules`} label="Rate Limits" value={String((live?.rules ?? []).filter(isRateLimit).length)} />
            <Row href={`${fw.base}/bot-management`} label="Bot Protection" value={BOT_LABEL[live?.bots.protection ?? "off"]} tone={live?.bots.protection === "off" ? undefined : "ok"} />
          </div>
        </Card>
        {t.isLoadingError ? <LoadErrorCard query={t} what="traffic" /> : t.isLoading ? (
          <Skeleton className="h-60" />
        ) : (
          <ChartCard title="Traffic" legend expandable height={190} data={(t.data?.series ?? []) as unknown as Record<string, number>[]} series={FW_ACTIONS_SERIES.map((s) => ({ key: s.key, label: s.label, color: s.color, value: number(t.data?.totals[s.key] ?? 0) }))} yFormat={(n) => number(n)} {...ax} withDate={["24h", "3d", "7d", "14d", "30d"].includes(fw.range.value)} />
        )}
      </div>
      <div className="mt-4 grid gap-4 md:grid-cols-2">
        <Card role="region" aria-label="Rules">
          <CardHeader><CardTitle>Rules</CardTitle><NavLink href={`${fw.base}/rules`} className="text-muted hover:text-fg">Manage</NavLink></CardHeader>
          {enforced.length === 0 && !(live?.ip_blocks.length) ? (
            <p className="px-4 pb-6 pt-2 text-center text-muted">There are no enforced rules</p>
          ) : (
            <ul>
              {(live?.ip_blocks.length ?? 0) > 0 && (
                <li className="flex h-11 items-center gap-3 px-4"><span className="flex-1">IP Blocking</span><Pill>Deny</Pill><span className="num w-12 text-right text-muted">{number(hits.get("IP Blocking") ?? 0)}</span></li>
              )}
              {enforced.map((r) => (
                <li key={r.id} className="flex h-11 items-center gap-3 px-4"><span className="flex-1 truncate">{r.name}</span><Pill>{actionLabel(r.action.action)}</Pill><span className="num w-12 text-right text-muted">{number(hits.get(r.name) ?? 0)}</span></li>
              ))}
            </ul>
          )}
        </Card>
        <Card role="region" aria-label="Alerts">
          <CardHeader>
            <CardTitle>Alerts</CardTitle>
            <Button variant="secondary" size="sm" disabled={noAlerts} title={noAlerts ? "Alerts are part of Observability Plus." : undefined} onClick={() => void fw.router.history.push(`${alertsHref}?new=1`)}><Bell strokeWidth={1.5} /> Configure alerts</Button>
          </CardHeader>
          {mine.length === 0 ? (
            <EmptyState icon={<Bell strokeWidth={1.5} />} title="No alerts">{noAlerts ? "Alerts are part of Observability Plus." : "Get told when requests to this service jump or drop, for example when the firewall starts denying a lot of traffic."}</EmptyState>
          ) : (
            <ul>
              {mine.map((a) => (
                <li key={a.id} className="flex h-11 items-center gap-3 px-4">
                  <span className="flex-1 truncate">{a.name}</span>
                  <span className="text-muted">{a.last_fired_at ? when(a.last_fired_at) : "Never fired"}</span>
                  <Pill className={a.state === "firing" ? "text-red" : a.state === "ok" ? "text-teal" : "text-muted"}>{a.state === "ok" ? "OK" : a.state === "firing" ? "Firing" : "Disabled"}</Pill>
                </li>
              ))}
              <li className="px-4 py-2"><NavLink href={alertsHref} className="text-muted hover:text-fg">Manage alerts</NavLink></li>
            </ul>
          )}
        </Card>
      </div>
    </div>
  );
}
