import type { ReactNode } from "react";
import { Area, AreaChart, CartesianGrid, ReferenceLine, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";

export interface Series {
  label: string;
  value: string;
  color: string; // CSS color, e.g. var(--ds-blue-700)
  key: string;
}

/** A deployment shown on the chart: a dashed line at `t` (Unix seconds) and a note in the tooltip. */
export interface Marker {
  t: number;
  label: string;
}

const timeText = (t: number, withDate: boolean) => {
  const d = new Date(t * 1000);
  const time = d.toLocaleTimeString("en", { hour: "2-digit", minute: "2-digit", second: "2-digit", hour12: false });
  return withDate ? `${d.toLocaleDateString("en", { month: "short", day: "numeric" })}, ${time}` : time;
};

interface TipProps {
  active?: boolean;
  label?: number | string;
  payload?: { dataKey?: string | number; value?: number | string }[];
  series: Series[];
  format: (v: number) => string;
  markers: Marker[];
  step: number;
  withDate: boolean;
}

/** The hover card: the time, then each series with its dot and value, then the deployment made at that moment. */
function Tip({ active, label, payload, series, format, markers, step, withDate }: TipProps) {
  if (!active || typeof label !== "number" || !payload?.length) return null;
  const near = markers.filter((m) => Math.abs(m.t - label) < step);
  return (
    <div role="tooltip" className="min-w-40 rounded-lg bg-surface p-2.5 text-[13px] shadow-popover">
      <div className="num mb-1.5 text-muted">{timeText(label, withDate)}</div>
      {series.map((s) => {
        const v = payload.find((p) => p.dataKey === s.key)?.value;
        return (
          <div key={s.key} className="flex items-center justify-between gap-6 py-0.5">
            <span className="flex items-center gap-2">
              <span aria-hidden className="size-2 rounded-full" style={{ background: s.color }} />
              {s.label}
            </span>
            <span className="num font-medium">{typeof v === "number" ? format(v) : "—"}</span>
          </div>
        );
      })}
      {near.map((m) => (
        <div key={m.t} className="mt-1.5 border-t border-[var(--ds-chart-grid)] pt-1.5 text-muted">
          Deployed <span className="num text-fg">{m.label}</span>
        </div>
      ))}
    </div>
  );
}

// Thin 1px lines, faint area fill, horizontal grid only, x-axis labelled at the two ends.
export function ChartCard({
  title,
  series,
  data,
  startLabel = "12h ago",
  endLabel = "Just now",
  yFormat,
  height = 160,
  action,
  markers = [],
  withDate = false,
  stat,
}: {
  title: string;
  series: Series[];
  data: Record<string, number>[];
  startLabel?: string;
  endLabel?: string;
  yFormat?: (v: number) => string;
  height?: number;
  /** What sits at the right of the header (a link to the chart's page). */
  action?: ReactNode;
  markers?: Marker[];
  /** Show the day in the tooltip (for ranges of a day or more). */
  withDate?: boolean;
  stat?: ReactNode;
}) {
  // Only the two ends of the time axis are labelled.
  const ends = data.length ? [data[0]!.t!, data[data.length - 1]!.t!] : [];
  const step = data.length > 1 ? data[1]!.t! - data[0]!.t! : 60;
  const fmt = yFormat ?? ((v: number) => String(v));
  const inRange = markers.filter((m) => ends.length === 2 && m.t >= ends[0]! && m.t <= ends[1]!);
  return (
    <Card role="region" aria-label={title}>
      <CardHeader>
        <CardTitle>{title}</CardTitle>
        {action}
      </CardHeader>
      <div className="flex gap-6 px-4 pb-2">
        {series.map((s) => (
          <div key={s.key}>
            <div className="text-muted">{s.label}</div>
            <div className="num flex items-center gap-2 font-semibold">
              <span aria-hidden className="size-2 rounded-full" style={{ background: s.color }} />
              {s.value}
            </div>
          </div>
        ))}
        {stat}
      </div>
      <div className="px-4 pb-3" style={{ height }}>
        <ResponsiveContainer width="100%" height="100%" minWidth={0}>
          <AreaChart data={data} margin={{ top: 8, right: 0, bottom: 0, left: 0 }}>
            <CartesianGrid vertical={false} stroke="var(--ds-chart-grid)" />
            <XAxis dataKey="t" type="number" domain={["dataMin", "dataMax"]} ticks={ends} interval={0} height={24}
              axisLine={{ stroke: "var(--ds-chart-axis)" }} tickLine={false}
              tick={({ x, y, payload }: { x?: number | string; y?: number | string; payload?: { value?: number } }) => (
                // Left-align the first label and right-align the last so neither is clipped.
                <text x={Number(x)} y={Number(y) + 14} textAnchor={payload?.value === ends[0] ? "start" : "end"} fill="var(--ds-chart-tick)" fontSize={12}>
                  {payload?.value === ends[0] ? startLabel : endLabel}
                </text>
              )} />
            <YAxis axisLine={false} tickLine={false} width={56} tickFormatter={yFormat}
              tick={{ fill: "var(--ds-chart-tick)", fontSize: 12 }} />
            <Tooltip
              isAnimationActive={false}
              cursor={{ stroke: "var(--ds-chart-tick)", strokeWidth: 1, strokeDasharray: "3 3" }}
              content={(p) => <Tip {...(p as unknown as TipProps)} series={series} format={fmt} markers={inRange} step={step} withDate={withDate} />}
            />
            {inRange.map((m) => (
              <ReferenceLine key={m.t} x={m.t} stroke="var(--ds-chart-tick)" strokeDasharray="2 3" strokeWidth={1} ifOverflow="hidden" data-marker={m.label}
                label={{ position: "top", content: (p) => {
                  const { x = 0, y = 0 } = (p.viewBox ?? {}) as { x?: number; y?: number };
                  return (
                  <g data-testid="deploy-marker">
                    <title>{`Deployed ${m.label}`}</title>
                    <path d={`M ${x} ${y + 1} l 4 4 l -4 4 l -4 -4 z`} fill="var(--ds-chart-tick)" />
                  </g>
                  );
                } }} />
            ))}
            {series.map((s) => (
              <Area key={s.key} dataKey={s.key} stroke={s.color} strokeWidth={1} fill={s.color} fillOpacity={0.08}
                dot={false} isAnimationActive={false} type="monotone" activeDot={{ r: 3, strokeWidth: 0, fill: s.color }} />
            ))}
          </AreaChart>
        </ResponsiveContainer>
      </div>
    </Card>
  );
}
