import { ChevronRight } from "lucide-react";
import { Area, AreaChart, CartesianGrid, ResponsiveContainer, XAxis, YAxis } from "recharts";
import { Card, CardHeader, CardTitle } from "@/components/ui/card";

export interface Series {
  label: string;
  value: string;
  color: string; // CSS color, e.g. var(--ds-blue-700)
  key: string;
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
}: {
  title: string;
  series: Series[];
  data: Record<string, number>[];
  startLabel?: string;
  endLabel?: string;
  yFormat?: (v: number) => string;
  height?: number;
}) {
  // Only the two ends of the time axis are labelled.
  const ends = data.length ? [data[0]!.t!, data[data.length - 1]!.t!] : [];
  return (
    <Card>
      <CardHeader>
        <CardTitle>{title}</CardTitle>
        <ChevronRight className="size-4 text-muted" strokeWidth={1.5} aria-hidden />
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
            {series.map((s) => (
              <Area key={s.key} dataKey={s.key} stroke={s.color} strokeWidth={1} fill={s.color} fillOpacity={0.08}
                dot={false} isAnimationActive={false} type="monotone" />
            ))}
          </AreaChart>
        </ResponsiveContainer>
      </div>
    </Card>
  );
}
