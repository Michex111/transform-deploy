import { Plus } from "lucide-react";
import { ChartCard } from "@/components/app/chart-card";
import { LogViewer, type LogLine } from "@/components/app/log-viewer";
import { Pill } from "@/components/app/pill";
import { StatusDot } from "@/components/app/status-dot";
import { ThemeToggle } from "@/components/app/theme-toggle";
import { Button } from "@/components/ui/button";
import { Card, CardBody, CardHeader, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { PlatformShowcase } from "./platform-showcase";

const LINES: LogLine[] = [
  { time: "15:03:42.094", text: "Running build in builder-1" },
  { time: "15:03:43.181", text: "WARNING: build config overrides the project settings", level: "warn" },
  { time: "15:03:44.721", text: "Build completed in /output [2s]" },
  { time: "15:03:51.151", text: "Deployment completed" },
];
const DATA = Array.from({ length: 48 }, (_, t) => ({ t, req: t === 44 ? 1 : 0 }));

// Design-system showcase: every primitive in one place until the real screens land.
export function DesignPage() {
  return (
    <div className="min-h-screen">
      <header className="flex h-14 items-center justify-between border-b border-line px-6">
        <span className="font-semibold tracking-[var(--tracking-ui)]">Transform</span>
        <div className="flex items-center gap-2">
          <ThemeToggle />
          <Button variant="ghost"><Plus strokeWidth={1.5} />Create New</Button>
        </div>
      </header>
      <main className="mx-auto max-w-5xl space-y-6 p-6">
        <h1 className="text-2xl font-semibold tracking-[var(--tracking-title)] leading-8">Deployments</h1>
        <p className="text-muted">Every push builds only the services whose folders changed.</p>
        <Card>
          <CardHeader><CardTitle>Latest deployment</CardTitle><Pill solid>Production</Pill></CardHeader>
          <CardBody className="flex items-center gap-6">
            <StatusDot status="ready" /><StatusDot status="building" /><StatusDot status="error" />
            <code className="font-mono text-muted">86ea0e9</code>
          </CardBody>
        </Card>
        <div className="grid gap-3 md:grid-cols-2">
          <ChartCard title="CDN Requests" data={DATA} series={[{ key: "req", label: "4XX", value: "1", color: "var(--ds-amber-700)" }]} />
          <ChartCard title="Active CPU" data={DATA} series={[{ key: "req", label: "Active CPU", value: "30ms", color: "var(--ds-blue-700)" }]} />
        </div>
        <LogViewer lines={LINES} />
        <div className="flex gap-3"><Skeleton className="h-12 flex-1" /><Skeleton className="h-12 w-40" /></div>
        <div className="flex gap-2">
          <Button variant="primary">Deploy</Button><Button>Logs</Button><Button variant="ghost">Cancel</Button><Button variant="danger">Delete</Button>
        </div>
        <PlatformShowcase />
      </main>
    </div>
  );
}
