import { format } from "date-fns";
import { KV } from "@/components/app/kv";
import { NavLink } from "@/components/app/nav-link";
import { Button } from "@/components/ui/button";
import { Sheet } from "@/components/ui/sheet";
import { toast } from "@/components/ui/toaster";
import type { LogLevel } from "@/components/app/log-viewer";

export interface LogRowData {
  id?: number;
  ts?: string;
  ms: number;
  stream?: string;
  instance?: number;
  text: string;
  level: LogLevel;
}

const copy = (text: string, what: string) => {
  void navigator.clipboard?.writeText(text);
  toast.success(`${what} copied`);
};

/** One log line in full: when it was written (local and UTC), where from, and the whole message. */
export function LogRowSheet({ row, deployment, onClose }: { row: LogRowData; deployment?: { id: string; href: string }; onClose: () => void }) {
  const d = new Date(row.ms);
  const valid = !Number.isNaN(row.ms);
  return (
    <Sheet
      open
      onOpenChange={(o) => !o && onClose()}
      title="Log Line"
      footer={
        <>
          <Button variant="secondary" onClick={() => copy(row.text, "Message")}>Copy Message</Button>
          <div className="flex gap-2">
            <Button variant="secondary" onClick={() => copy(JSON.stringify({ id: row.id, ts: row.ts, stream: row.stream, instance: row.instance, data: row.text }, null, 2), "JSON")}>Copy as JSON</Button>
            <Button onClick={onClose}>Done</Button>
          </div>
        </>
      }
    >
      <div className="grid grid-cols-2 gap-x-6 gap-y-5 pb-5">
        <KV label="Time (local)"><span className="font-mono text-[13px]">{valid ? format(d, "yyyy-MM-dd HH:mm:ss.SSS") : "—"}</span></KV>
        <KV label="Time (UTC)"><span className="font-mono text-[13px]">{valid ? d.toISOString().replace("T", " ").replace("Z", "") : "—"}</span></KV>
        <KV label="Stream">{row.stream ?? "stdout"}</KV>
        <KV label="Level"><span className="capitalize">{row.level}</span></KV>
        <KV label="Instance">{row.instance === undefined ? "—" : `#${row.instance}`}</KV>
        {deployment && <KV label="Deployment"><NavLink href={deployment.href} className="font-mono text-[13px] hover:underline">{deployment.id}</NavLink></KV>}
      </div>
      <div className="text-muted">Message</div>
      <pre className="mt-2 max-h-[50vh] overflow-auto whitespace-pre-wrap break-words rounded-md bg-[var(--ds-gray-100)] p-3 font-mono text-[13px] leading-5">{row.text}</pre>
    </Sheet>
  );
}
