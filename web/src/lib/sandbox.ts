/**
 * Sandboxes: short-lived micro-VMs for running code you do not trust yet (a coding agent, AI-generated code, a script).
 * Each has a size, a runtime and a timeout; when the timeout passes it stops. A snapshot keeps a sandbox's filesystem so a later
 * sandbox can start from it.
 */
export interface Runtime {
  id: string;
  label: string;
}
export const RUNTIMES: Runtime[] = [{ id: "node22", label: "Node.js 22" }, { id: "python312", label: "Python 3.12" }, { id: "ubuntu", label: "Ubuntu 24.04" }];
export const VCPUS = [1, 2, 4, 8] as const;
export const MEMORY_GB = [1, 2, 4, 8, 16] as const;
export const TIMEOUTS: { min: number; label: string }[] = [{ min: 5, label: "5 minutes" }, { min: 15, label: "15 minutes" }, { min: 30, label: "30 minutes" }, { min: 60, label: "1 hour" }, { min: 180, label: "3 hours" }, { min: 300, label: "5 hours" }];
export const MAX_PORTS = 4;
export const runtimeLabel = (id: string) => RUNTIMES.find((r) => r.id === id)?.label ?? id;

export type SandboxStatus = "running" | "stopped";
export interface Sandbox {
  id: string;
  name: string;
  runtime: string;
  vcpu: number;
  memory_gb: number;
  timeout_min: number;
  status: SandboxStatus;
  /** Why it stopped. */
  stopped_reason: "requested" | "timeout" | null;
  created_at: string;
  created_by: string;
  expires_at: string;
  stopped_at: string | null;
  repo_url: string | null;
  ref: string | null;
  /** The snapshot it started from. */
  snapshot_id: string | null;
  ports: { port: number; url: string }[];
}
export interface Snapshot {
  id: string;
  name: string;
  sandbox_id: string;
  sandbox_name: string;
  size_bytes: number;
  created_at: string;
}
export interface SandboxLogLine {
  t: string;
  stream: "stdout" | "stderr";
  text: string;
}
export interface NewSandbox {
  name?: string;
  /** Left out, these default to the snapshot's, or to Node.js 22, 2 vCPU, 4 GB and 30 minutes. */
  runtime?: string;
  vcpu?: number;
  memory_gb?: number;
  timeout_min?: number;
  repo_url?: string;
  ref?: string;
  ports?: number[];
  /** Start from a snapshot: its runtime and size are the defaults. */
  snapshot_id?: string;
}

export const NAME = /^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$/;
export const nameError = (n: string) => (n === "" || NAME.test(n) ? undefined : "Use up to 32 letters, numbers, - and _, starting with a letter or number.");
export const repoError = (u: string) => (u === "" || /^https:\/\/[^\s/]+\/[^\s]+$/.test(u) ? undefined : "Use an https address, like https://github.com/acme/app.");
/** `3000, 8080` → [3000, 8080], or what is wrong. */
export function parsePorts(text: string): { ports: number[] } | { error: string } {
  const parts = text.split(",").map((x) => x.trim()).filter(Boolean);
  const ports = parts.map(Number);
  if (ports.some((p) => !Number.isInteger(p) || p < 1 || p > 65535)) return { error: "Ports are whole numbers from 1 to 65535, separated by commas." };
  if (new Set(ports).size !== ports.length) return { error: "Each port can be listed once." };
  if (ports.length > MAX_PORTS) return { error: `At most ${MAX_PORTS} ports.` };
  return { ports };
}

/** "42 min", "1 h 5 min", or "Stopped". */
export function timeLeft(sb: Pick<Sandbox, "status" | "expires_at">, now = Date.now()): string {
  if (sb.status !== "running") return "Stopped";
  const m = Math.max(0, Math.floor((Date.parse(sb.expires_at) - now) / 60_000));
  return m >= 60 ? `${Math.floor(m / 60)} h${m % 60 ? ` ${m % 60} min` : ""}` : `${m} min`;
}

/** What each tab of "Get Started" shows once you say what you want to run. */
export type Goal = "agent" | "code" | "ai";
export const GOALS: { value: Goal; title: string; description: string }[] = [
  { value: "agent", title: "Run a Coding Agent", description: "Let an agent edit and run a project without touching your machine." },
  { value: "code", title: "Run My Code", description: "Try a script or a service in a clean machine." },
  { value: "ai", title: "Run AI-Generated Code", description: "Execute what a model wrote, away from your systems." },
];
export const AGENTS = ["Claude", "Codex", "OpenCode"] as const;
export const AGENT_CMD: Record<(typeof AGENTS)[number], string> = { Claude: "claude", Codex: "codex", OpenCode: "opencode" };
export const createCommand = (g: Goal) => (g === "agent" ? "transform sandbox create --runtime node22 --repo <your repo> --timeout 1h" : g === "code" ? "transform sandbox create --runtime node22 --timeout 15m" : "transform sandbox create --runtime python312 --timeout 5m");
