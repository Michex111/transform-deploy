import type { components } from "@/api/schema";
import { isEnvKey } from "@/lib/dotenv";

type S = components["schemas"];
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
export type Sandbox = S["Sandbox"];
export type Snapshot = S["Snapshot"];
export type SandboxLogLine = S["SandboxLogLine"];
export type NewSandbox = S["SandboxInput"];
export type SandboxEnvVar = S["SandboxEnvVar"];
export type SandboxEnvInput = S["SandboxEnvInput"];

export const ENV_MAX = 20;
export const EXTENSIONS: { min: number; label: string }[] = [{ min: 15, label: "15 minutes" }, { min: 60, label: "1 hour" }];
/** What is wrong with a set of variables, or nothing. Shared by the form and the mock so both say the same thing. */
export function envError(env: { key: string; value?: string }[]): string | undefined {
  if (env.length > ENV_MAX) return `At most ${ENV_MAX} variables.`;
  const seen = new Set<string>();
  for (const v of env) {
    if (!isEnvKey(v.key)) return `“${v.key}” is not a valid name. Use letters, digits and _, not starting with a digit.`;
    if (v.key.length > 128) return `${v.key} is longer than 128 characters.`;
    if (/^TRANSFORM_/i.test(v.key)) return "Names starting with TRANSFORM_ are reserved.";
    if (seen.has(v.key)) return `${v.key} is listed twice.`;
    seen.add(v.key);
    if ((v.value ?? "").length > 4096) return `The value of ${v.key} is longer than 4096 characters.`;
  }
  return undefined;
}
/** The longest a sandbox may still run, given the plan's maximum and what is left now. */
export const canExtendBy = (sb: Pick<Sandbox, "status" | "expires_at">, max: number | undefined, min: number, now = Date.now()) =>
  sb.status === "running" && (max === undefined || Math.ceil((Date.parse(sb.expires_at) - now) / 60_000) + min <= max);

/** The text "Copy Prompt for Agent" puts on the clipboard: what a coding agent needs to work in this sandbox. */
export function agentPrompt(sb: Pick<Sandbox, "id" | "name" | "runtime" | "vcpu" | "memory_gb" | "ports" | "repo_url" | "env">): string {
  const lines = [
    `You can run commands in a Transform sandbox called ${sb.name} (id ${sb.id}). It is a clean ${runtimeLabel(sb.runtime)} machine with ${sb.vcpu} vCPU and ${sb.memory_gb} GB of memory. It stops by itself when its timeout passes.`,
    "",
    `Open a shell:  transform sandbox shell ${sb.id}`,
    `Run one command:  transform sandbox exec ${sb.id} -- <command>`,
    `Work in /workspace${sb.repo_url ? `, where ${sb.repo_url} is already cloned` : ""}. Files outside it are lost when the sandbox stops, unless someone takes a snapshot.`,
  ];
  if (sb.env.length) lines.push(`Environment variables already set: ${sb.env.map((v) => v.key).join(", ")}.`);
  if (sb.ports.length) lines.push(`Ports that are reachable from the internet: ${sb.ports.map((p) => `${p.port} at ${p.url}`).join("; ")}.`);
  lines.push("", "Do not print secrets. Stop the sandbox with `transform sandbox stop " + sb.id + "` when you are done.");
  return lines.join("\n");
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

/** For the Get Started card: a prompt that teaches an agent to make and use its own sandbox. */
export const setupPrompt = (goal: Goal = "agent") =>
  [
    "Use a Transform sandbox for anything that runs code you are not sure about.",
    "",
    `Create one:  ${createCommand(goal)}`,
    "It prints an id. Then:",
    "  transform sandbox exec <id> -- <command>   run one command",
    "  transform sandbox shell <id>               open a shell",
    "  transform sandbox snapshot <id>            keep its files for the next sandbox",
    "  transform sandbox stop <id>                stop it when you are done",
    "",
    "Work in /workspace. A sandbox stops by itself when its timeout passes, and its files are lost unless you took a snapshot.",
  ].join("\n");
