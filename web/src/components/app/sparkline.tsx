import { Area, AreaChart, ResponsiveContainer } from "recharts";

/** A bare trend line for a card: no axes, no grid, no tooltip. */
export function Sparkline({ data, dataKey, color = "var(--ds-blue-700)" }: { data: Record<string, number>[]; dataKey: string; color?: string }) {
  return (
    <div aria-hidden className="h-9">
      <ResponsiveContainer width="100%" height="100%">
        <AreaChart data={data} margin={{ top: 2, right: 0, bottom: 2, left: 0 }}>
          <Area type="monotone" dataKey={dataKey} stroke={color} strokeWidth={1} fill={color} fillOpacity={0.12} dot={false} isAnimationActive={false} />
        </AreaChart>
      </ResponsiveContainer>
    </div>
  );
}
