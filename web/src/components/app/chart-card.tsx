import { Maximize2, X } from "lucide-react";
import { Dialog } from "radix-ui";
import { useId, useState, type ReactNode } from "react";
import { Area, AreaChart, CartesianGrid, ReferenceLine, ResponsiveContainer, Tooltip, XAxis, YAxis } from "recharts";
import { Button } from "@/components/ui/button";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";
import { cn } from "@/lib/cn";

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

interface PlotProps {
  series: Series[];
  data: Record<string, number>[];
  startLabel: string;
  endLabel: string;
  yFormat?: (v: number) => string;
  height: number;
  markers: Marker[];
  withDate: boolean;
}

// Thin 1px lines, faint area fill, horizontal grid only, x-axis labelled at the two ends.
function Plot({ series, data, startLabel, endLabel, yFormat, height, markers, withDate }: PlotProps) {
  // Only the two ends of the time axis are labelled.
  const ends = data.length ? [data[0]!.t!, data[data.length - 1]!.t!] : [];
  const step = data.length > 1 ? data[1]!.t! - data[0]!.t! : 60;
  const fmt = yFormat ?? ((v: number) => String(v));
  const inRange = markers.filter((m) => ends.length === 2 && m.t >= ends[0]! && m.t <= ends[1]!);
  return (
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
  );
}

export function NoData({ height }: { height: number | string }) {
  return <div className="flex items-center justify-center px-4 pb-3 text-center text-muted" style={{ height }}>No data in this time range</div>;
}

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
  legend = false,
  onExplore,
  expandable = false,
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
  /** Draw the series as toggle buttons in the header: pressing one hides or shows that series. */
  legend?: boolean;
  /** Adds an "Explore query" button (opens the query page with this metric). */
  onExplore?: () => void;
  /** Adds a ⤢ button that opens the chart large in a dialog. */
  expandable?: boolean;
}) {
  const [hidden, setHidden] = useState<string[]>([]);
  const [big, setBig] = useState(false);
  const valueId = useId();
  // Nothing but zeros and gaps says nothing as a line along the floor.
  const empty = !data.some((d) => series.some((s) => Number.isFinite(d[s.key]) && d[s.key] !== 0));
  const shown = series.filter((s) => !hidden.includes(s.key));
  const plot = { series: shown, data, startLabel, endLabel, yFormat, markers, withDate };
  return (
    <Card role="region" aria-label={title}>
      <CardHeader>
        <CardTitle>{title}</CardTitle>
        <div className="flex flex-wrap items-center gap-2">
          {onExplore && <Button variant="secondary" size="sm" onClick={onExplore}>Explore query</Button>}
          {action}
        </div>
      </CardHeader>
      {/* One legend: each series with its value, and where the chart can hide series, the entry itself does it. */}
      <div role={legend ? "group" : undefined} aria-label={legend ? `${title} series` : undefined} className={cn("flex flex-wrap gap-y-2 px-4 pb-2", legend ? "gap-x-2" : "gap-x-6")}>
        {series.map((s, i) => {
          const on = !hidden.includes(s.key);
          const entry = (
            <>
              <span className="block text-muted">{s.label}</span>
              <span id={`${valueId}-${i}`} className={cn("num flex items-center gap-2 font-semibold", !on && "text-faint line-through")}>
                <span aria-hidden className="size-2 rounded-full" style={{ background: on ? s.color : "var(--ds-gray-500)" }} />
                {s.value}
              </span>
            </>
          );
          return legend ? (
            <button key={s.key} type="button" aria-label={s.label} aria-describedby={`${valueId}-${i}`} aria-pressed={on} onClick={() => setHidden(on ? [...hidden, s.key] : hidden.filter((k) => k !== s.key))} className="-my-1 rounded-md px-2 py-1 text-left first:-ml-2 hover:bg-hover">
              {entry}
            </button>
          ) : (
            <div key={s.key}>{entry}</div>
          );
        })}
        {stat}
      </div>
      {empty ? <NoData height={height} /> : <Plot {...plot} height={height} />}
      {expandable && !empty && (
        <div className="-mt-1 flex justify-center pb-2">
          <Button variant="ghost" size="icon" aria-label={`Expand ${title}`} onClick={() => setBig(true)}><Maximize2 strokeWidth={1.5} /></Button>
        </div>
      )}
      {expandable && (
        <Dialog.Root open={big} onOpenChange={setBig}>
          <Dialog.Portal>
            <Dialog.Overlay className="td-overlay fixed inset-0 z-50 bg-black/50" />
            <Dialog.Content className="td-dialog fixed left-1/2 top-[10vh] z-50 max-h-[calc(90vh-16px)] overflow-y-auto w-[min(960px,calc(100vw-32px))] -translate-x-1/2 rounded-lg bg-surface p-4 shadow-popover outline-none">
              <div className="mb-2 flex items-center justify-between">
                <Dialog.Title className="text-lg font-semibold tracking-[var(--tracking-ui)]">{title}</Dialog.Title>
                <Dialog.Close asChild><Button variant="ghost" size="icon" aria-label="Close"><X strokeWidth={1.5} /></Button></Dialog.Close>
              </div>
              <Dialog.Description className="sr-only">{title} at full size</Dialog.Description>
              <Plot {...plot} height={380} />
            </Dialog.Content>
          </Dialog.Portal>
        </Dialog.Root>
      )}
    </Card>
  );
}
