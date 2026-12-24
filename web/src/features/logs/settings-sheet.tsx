import { Button } from "@/components/ui/button";
import { Segmented } from "@/components/ui/segmented";
import { Sheet } from "@/components/ui/sheet";
import type { LogView } from "./view";

function Setting({ title, help, children }: { title: string; help: string; children: React.ReactNode }) {
  return (
    <div className="flex items-center justify-between gap-6 border-b border-line py-4 last:border-0">
      <div><div className="font-medium">{title}</div><div className="text-muted">{help}</div></div>
      {children}
    </div>
  );
}

/** Log display settings. They apply as you change them. */
export function LogSettingsSheet({ view, onChange, onClose }: { view: LogView; onChange: (p: Partial<LogView>) => void; onClose: () => void }) {
  return (
    <Sheet open onOpenChange={(o) => !o && onClose()} title="Log Settings" description="How the table is drawn. Saved in this browser." footer={<><span /><Button onClick={onClose}>Done</Button></>}>
      <Setting title="Timestamps" help="The time shown on each line.">
        <Segmented label="Timestamps" value={view.utc ? "utc" : "local"} onChange={(v) => onChange({ utc: v === "utc" })} options={[{ value: "local", label: "Local" }, { value: "utc", label: "UTC" }]} />
      </Setting>
      <Setting title="Long lines" help="Wrap them or cut them off.">
        <Segmented label="Long lines" value={view.wrap ? "wrap" : "cut"} onChange={(v) => onChange({ wrap: v === "wrap" })} options={[{ value: "wrap", label: "Wrap" }, { value: "cut", label: "Cut off" }]} />
      </Setting>
      <Setting title="Row height" help="Fit more lines on screen.">
        <Segmented label="Row height" value={view.dense ? "compact" : "comfortable"} onChange={(v) => onChange({ dense: v === "compact" })} options={[{ value: "comfortable", label: "Comfortable" }, { value: "compact", label: "Compact" }]} />
      </Setting>
    </Sheet>
  );
}
