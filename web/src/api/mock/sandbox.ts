/**
 * Sandboxes of the organization: create (from nothing or from a snapshot), stop, snapshot, delete, a log of what ran, and a
 * shell through the same ticket flow as a service's. The mock runs nothing; a sandbox is a record that expires.
 */
import { EXTENSIONS, MAX_PORTS, MEMORY_GB, RUNTIMES, TIMEOUTS, VCPUS, envError, nameError, repoError, type NewSandbox, type SandboxEnvInput, type Sandbox, type SandboxLogLine, type Snapshot } from "@/lib/sandbox";
import { db } from "./data";
import { audit, needs } from "./org";
import { limitsNow } from "./platform";
import { empty, json, problem, route } from "./router";

const O = "/api/v1/orgs/{org}";
const MIN = 60_000;
const actor = () => db.me.user.display_name ?? db.me.user.username;
const nowIso = () => new Date().toISOString();
const urlOf = (id: string, port: number) => `https://${id}-${port}.sandbox.transform.example`;
const hash = (s: string) => Math.abs([...s].reduce((h, c) => (Math.imul(h, 31) + c.charCodeAt(0)) | 0, 7));

/** The record as the API shows it: a running sandbox past its timeout is stopped. */
function view(s: Sandbox): Sandbox {
  const env = (db.sandbox.env[s.id] ?? []).map((v) => (v.secret ? { key: v.key, secret: true } : { key: v.key, value: v.value, secret: false }));
  if (s.status === "running" && Date.parse(s.expires_at) <= Date.now()) return { ...s, env, status: "stopped", stopped_reason: "timeout", stopped_at: s.expires_at };
  return { ...s, env };
}
/** Turn what was sent into what is kept: a secret sent without a value keeps the one it has. */
const keep = (id: string, env: SandboxEnvInput[]) => {
  const had = new Map((db.sandbox.env[id] ?? []).map((v) => [v.key, v]));
  return env.map((v) => ({ key: v.key, secret: !!v.secret, value: v.value ?? (v.secret ? (had.get(v.key)?.value ?? "") : "") }));
};
const running = () => db.sandbox.items.filter((s) => view(s).status === "running").length;
const find = (id?: string) => db.sandbox.items.find((s) => s.id === id);
const limitError = () => (running() >= limitsNow().sandboxes ? problem(409, "Limit reached", `Your plan allows ${limitsNow().sandboxes} running sandbox${limitsNow().sandboxes === 1 ? "" : "es"}. Stop one first.`) : null);

route("GET", `${O}/sandboxes`, () => json({ items: db.sandbox.items.map(view), limit: limitsNow().sandboxes, running: running() }));
route("POST", `${O}/sandboxes`, ({ body }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const b = (body ?? {}) as Partial<NewSandbox>;
  const snap = b.snapshot_id ? db.sandbox.snapshots.find((x) => x.id === b.snapshot_id) : undefined;
  if (b.snapshot_id && !snap) return problem(404, "Snapshot not found");
  const base = snap ? find(snap.sandbox_id) : undefined;
  const runtime = b.runtime ?? base?.runtime ?? "node22";
  const vcpu = Number(b.vcpu ?? base?.vcpu ?? 2);
  const memory = Number(b.memory_gb ?? base?.memory_gb ?? 4);
  const timeout = Number(b.timeout_min ?? 30);
  const name = (b.name ?? "").trim() || `sbx-${db.sandbox.next.toString(36)}${hash(String(db.sandbox.next)).toString(36).slice(0, 3)}`;
  const bad =
    nameError(name) ??
    (!RUNTIMES.some((r) => r.id === runtime) ? "Pick one of the runtimes offered." : undefined) ??
    (!(VCPUS as readonly number[]).includes(vcpu) ? `vCPUs can be ${VCPUS.join(", ")}.` : undefined) ??
    (!(MEMORY_GB as readonly number[]).includes(memory) ? `Memory can be ${MEMORY_GB.join(", ")} GB.` : undefined) ??
    (memory < vcpu ? "Give each vCPU at least 1 GB of memory." : undefined) ??
    (!TIMEOUTS.some((t) => t.min === timeout) ? "Pick one of the timeouts offered." : undefined) ??
    (timeout > limitsNow().sandbox_max_min ? `Your plan allows sandboxes of up to ${limitsNow().sandbox_max_min} minutes.` : undefined) ??
    envError(b.env ?? []) ??
    repoError((b.repo_url ?? "").trim()) ??
    (b.ports && (b.ports.length > MAX_PORTS || b.ports.some((p) => !Number.isInteger(p) || p < 1 || p > 65535 || b.ports!.filter((q) => q === p).length > 1)) ? "Check the ports." : undefined);
  if (bad) return problem(400, "Bad sandbox", bad);
  if (db.sandbox.items.some((s) => s.name.toLowerCase() === name.toLowerCase() && view(s).status === "running")) return problem(409, "Name taken", `A running sandbox called ${name} already exists.`);
  const over = limitError();
  if (over) return over;
  const id = `sb-${db.sandbox.next++}`;
  const now = Date.now();
  const sb: Sandbox = {
    id, name, runtime, vcpu, memory_gb: memory, timeout_min: timeout, status: "running", stopped_reason: null, created_at: new Date(now).toISOString(), created_by: actor(),
    expires_at: new Date(now + timeout * MIN).toISOString(), stopped_at: null, repo_url: (b.repo_url ?? "").trim() || null, ref: (b.ref ?? "").trim() || null, snapshot_id: snap?.id ?? null,
    ports: (b.ports ?? []).map((port) => ({ port, url: urlOf(id, port) })), env: [],
  };
  db.sandbox.items.unshift(sb);
  if (b.env?.length) db.sandbox.env[id] = keep(id, b.env);
  audit("sandbox.create", "sandbox", id, { name });
  return json(view(sb), 201);
});
route("GET", `${O}/sandboxes/{sbid}`, ({ p }) => {
  const s = find(p[1]);
  return s ? json(view(s)) : problem(404, "Sandbox not found");
});
route("POST", `${O}/sandboxes/{sbid}/stop`, ({ p }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const s = find(p[1]);
  if (!s) return problem(404, "Sandbox not found");
  if (view(s).status !== "running") return problem(409, "Already stopped", `${s.name} is not running.`);
  s.status = "stopped";
  s.stopped_reason = "requested";
  s.stopped_at = nowIso();
  audit("sandbox.stop", "sandbox", s.id, { name: s.name });
  return json(view(s));
});
route("DELETE", `${O}/sandboxes/{sbid}`, ({ p }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const s = find(p[1]);
  if (!s) return problem(404, "Sandbox not found");
  db.sandbox.items = db.sandbox.items.filter((x) => x.id !== s.id);
  audit("sandbox.delete", "sandbox", s.id, { name: s.name });
  return empty();
});
route("PUT", `${O}/sandboxes/{sbid}/env`, ({ p, body }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const s = find(p[1]);
  if (!s) return problem(404, "Sandbox not found");
  const env = ((body as { env?: SandboxEnvInput[] } | undefined)?.env ?? null) as SandboxEnvInput[] | null;
  if (!Array.isArray(env)) return problem(400, "Bad variables", "env must be a list.");
  const bad = envError(env);
  if (bad) return problem(400, "Bad variables", bad);
  db.sandbox.env[s.id] = keep(s.id, env);
  audit("sandbox.env", "sandbox", s.id, { name: s.name, count: env.length });
  return json(view(s));
});
route("POST", `${O}/sandboxes/{sbid}/extend`, ({ p, body }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const s = find(p[1]);
  if (!s) return problem(404, "Sandbox not found");
  const minutes = Number((body as { minutes?: number } | undefined)?.minutes);
  if (!EXTENSIONS.some((x) => x.min === minutes) && minutes !== 30) return problem(400, "Bad extension", "minutes must be 15, 30 or 60.");
  if (view(s).status !== "running") return problem(409, "Not running", `${s.name} is stopped; start a new one.`);
  const left = Math.ceil((Date.parse(s.expires_at) - Date.now()) / MIN);
  const max = limitsNow().sandbox_max_min;
  if (left + minutes > max) return problem(409, "Over your plan's limit", `A sandbox may run for at most ${max} minutes on your plan, and ${s.name} has ${left} left.`);
  s.expires_at = new Date(Date.parse(s.expires_at) + minutes * MIN).toISOString();
  s.timeout_min += minutes;
  audit("sandbox.extend", "sandbox", s.id, { name: s.name, minutes });
  return json(view(s));
});
route("POST", `${O}/sandboxes/{sbid}/snapshots`, ({ p, body }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const s = find(p[1]);
  if (!s) return problem(404, "Sandbox not found");
  const name = String((body as { name?: string } | undefined)?.name ?? "").trim() || `${s.name}-${new Date().toISOString().slice(0, 10)}`;
  const bad = nameError(name);
  if (bad) return problem(400, "Bad name", bad);
  const snap: Snapshot = { id: `sn-${db.sandbox.next++}`, name, sandbox_id: s.id, sandbox_name: s.name, size_bytes: 150_000_000 + (hash(s.id) % 400) * 1_000_000, created_at: nowIso() };
  db.sandbox.snapshots.unshift(snap);
  audit("sandbox.snapshot", "sandbox", s.id, { name });
  return json(snap, 201);
});
route("GET", `${O}/snapshots`, () => json({ items: db.sandbox.snapshots }));
route("DELETE", `${O}/snapshots/{snid}`, ({ p }) => {
  const deny = needs("developer");
  if (deny) return deny;
  if (!db.sandbox.snapshots.some((x) => x.id === p[1])) return problem(404, "Snapshot not found");
  db.sandbox.snapshots = db.sandbox.snapshots.filter((x) => x.id !== p[1]);
  return empty();
});

route("GET", `${O}/sandboxes/{sbid}/logs`, ({ p }) => {
  const raw = find(p[1]);
  if (!raw) return problem(404, "Sandbox not found");
  const s = view(raw);
  const at = (sec: number) => new Date(Date.parse(s.created_at) + sec * 1000).toISOString();
  const lines: SandboxLogLine[] = [{ t: at(0), stream: "stdout", text: `Sandbox ${s.name} created: ${s.vcpu} vCPU, ${s.memory_gb} GB, ${s.runtime}` }];
  if (s.snapshot_id) lines.push({ t: at(1), stream: "stdout", text: `Restored filesystem from ${s.snapshot_id}` });
  if (s.repo_url) lines.push({ t: at(1), stream: "stdout", text: `Cloning ${s.repo_url} into /workspace…` }, { t: at(3), stream: "stdout", text: `Checked out ${s.ref ?? "the default branch"}` });
  for (const x of s.ports) lines.push({ t: at(4), stream: "stdout", text: `Port ${x.port} is exposed at ${x.url}` });
  lines.push({ t: at(5), stream: "stdout", text: "Sandbox ready." });
  if (s.status === "stopped") lines.push({ t: s.stopped_at!, stream: "stderr", text: s.stopped_reason === "timeout" ? `Stopped: the ${s.timeout_min} minute timeout passed.` : "Stopped on request." });
  return json({ items: lines });
});
route("POST", `${O}/sandboxes/{sbid}/shell-tickets`, ({ p }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const s = find(p[1]);
  if (!s) return problem(404, "Sandbox not found");
  if (view(s).status !== "running") return problem(409, "Not running", "Start a new sandbox, or one from a snapshot, to open a shell.");
  audit("sandbox.shell", "sandbox", s.id, {});
  return json({ ticket: `tk_${Math.random().toString(36).slice(2, 14)}`, expires_at: new Date(Date.now() + 30_000).toISOString(), instance: 0, path: `/api/v1/orgs/${p[0]}/sandboxes/${s.id}/shell` }, 201);
});

/** Creations and running counts per hour, and what each sandbox used: for Observability → Sandboxes. */
route("GET", `${O}/sandbox-usage`, ({ q }) => {
  const now = Date.now();
  const to = q.get("to") ? Number(q.get("to")) * 1000 : now;
  const from = q.get("from") ? Number(q.get("from")) * 1000 : to - 12 * 60 * MIN;
  if (!(to > from)) return problem(400, "Bad range", "to must be after from");
  const N = 24;
  const step = (to - from) / N;
  const series = Array.from({ length: N }, (_, i) => {
    const a = from + i * step, b = a + step;
    const items = db.sandbox.items;
    return { t: Math.floor(a / 1000), created: items.filter((s) => Date.parse(s.created_at) >= a && Date.parse(s.created_at) < b).length, running: items.filter((s) => Date.parse(s.created_at) < b && Date.parse(view(s).stopped_at ?? "9999") > a).length };
  });
  const stores = db.sandbox.items.filter((s) => Date.parse(s.created_at) < to).map((s) => {
    const v = view(s);
    const end = Math.min(to, v.stopped_at ? Date.parse(v.stopped_at) : now);
    const mins = Math.max(0, (end - Math.max(from, Date.parse(s.created_at))) / MIN);
    return { id: s.id, name: s.name, status: v.status, cpu_seconds: Math.round(mins * 60 * s.vcpu * 0.2), memory_gb: s.memory_gb, transfer_in: Math.round(mins * 40_000), transfer_out: Math.round(mins * 120_000) };
  });
  return json({ from: Math.floor(from / 1000), to: Math.floor(to / 1000), series, sandboxes: stores });
});
