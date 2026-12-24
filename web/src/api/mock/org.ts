/** Phase 1 endpoints: members, GitHub import, events, plan, audit and domains (read-only). */
import type { ApiEvent, Role } from "../types";
import { db } from "./data";
import "./create";
import "./project";
import "./service";
import { advance, eventListeners } from "./pipeline";
import { empty, json, problem, route } from "./router";

const O = "/api/v1/orgs/{org}";
const RANK: Record<Role, number> = { viewer: 0, developer: 1, admin: 2, owner: 3 };
export const actorRole = (): Role => db.me.orgs[0]?.role ?? "viewer";
export const needs = (min: Role) => (RANK[actorRole()] >= RANK[min] ? null : problem(403, "Not allowed", `This needs the ${min} role or higher.`));
export const audit = (action: string, target_kind: string, target_id: string, metadata: Record<string, unknown> = {}) =>
  db.audit.unshift({ id: db.nextAuditId++, actor_kind: "user", actor_user_id: db.me.user.id, action, target_kind, target_id, metadata, created_at: new Date().toISOString() });
const page = <T>(items: T[], cursor: string | null, limit: number) => {
  const start = Number(cursor || 0);
  const next = start + limit;
  return { items: items.slice(start, next), next_cursor: next < items.length ? String(next) : null };
};

// -- members ---------------------------------------------------------------------------------------------------------
route("GET", `${O}/members`, () => json({ items: db.members.map((m) => (RANK[actorRole()] >= RANK.admin ? m : { ...m, email: null })) }));
route("POST", `${O}/members`, ({ body }) => {
  const deny = needs("admin");
  if (deny) return deny;
  const { email, role } = (body ?? {}) as { email?: string; role?: Role };
  if (!email || !role) return problem(422, "Invalid request", "email and role are required");
  if (role === "owner" && actorRole() !== "owner") return problem(403, "Not allowed", "Only owners can add owners.");
  const person = db.directory.find((d) => d.email === email.trim().toLowerCase());
  if (!person) return problem(404, "No such person", "Nobody with that email has signed in to Transform yet. Ask them to sign in once, then add them.");
  if (db.members.some((m) => m.user_id === person.user_id)) return problem(409, "Already a member", `${person.display_name} is already in this organization.`);
  const m = { ...person, role, joined_at: new Date().toISOString() };
  db.members.push(m);
  audit("member.add", "user", m.user_id, { role });
  return json(m, 201);
});
route("PATCH", `${O}/members/{id}`, ({ p, body }) => {
  const deny = needs("admin");
  if (deny) return deny;
  const m = db.members.find((x) => x.user_id === p[1]);
  if (!m) return problem(404, "Member not found");
  const role = (body as { role?: Role })?.role;
  if (!role) return problem(422, "Invalid request", "role is required");
  if ((m.role === "owner" || role === "owner") && actorRole() !== "owner") return problem(403, "Not allowed", "Only owners can change or grant ownership.");
  if (m.role === "owner" && role !== "owner" && db.members.filter((x) => x.role === "owner").length === 1) return problem(409, "Last owner", "The organization needs at least one owner.");
  const from = m.role;
  m.role = role;
  audit("member.update", "user", m.user_id, { role, from });
  return json(m);
});
route("DELETE", `${O}/members/{id}`, ({ p }) => {
  const self = p[1] === db.me.user.id;
  if (!self) {
    const deny = needs("admin");
    if (deny) return deny;
  }
  const m = db.members.find((x) => x.user_id === p[1]);
  if (!m) return problem(404, "Member not found");
  if (m.role === "owner" && db.members.filter((x) => x.role === "owner").length === 1) return problem(409, "Last owner", "The organization needs at least one owner.");
  if (m.role === "owner" && actorRole() !== "owner") return problem(403, "Not allowed", "Only owners can remove owners.");
  db.members = db.members.filter((x) => x !== m);
  if (self) db.me.orgs = db.me.orgs.filter((o) => o.org.slug !== p[0]); // leaving a team takes it out of your list
  audit("member.remove", "user", m.user_id);
  return empty();
});

// -- GitHub import ---------------------------------------------------------------------------------------------------
route("GET", `${O}/github/installations`, ({ p }) => needs("admin") ?? json({ items: db.installations, connect_path: `/auth/github/install?org=${p[0]}` }));
route("GET", `${O}/github/installations/{id}/repos`, () => needs("admin") ?? json({ items: db.repos }));
/** What the mock's repositories declare: most have two services, one has no file and one a broken one. */
const repoConfig = (repo: { full_name: string }, path: string) => {
  const short = repo.full_name.split("/")[1]!;
  if (short === "design-tokens") return { found: false, path, services: [], errors: [] };
  if (short === "mobile-app") return { found: true, path, services: [], errors: ["line 4: services.app.type: must be container or static"] };
  return { found: true, path, services: [{ name: "api", type: "container" }, { name: "worker", type: "container" }], errors: [] };
};
route("GET", `${O}/github/installations/{id}/repos/{repo}/config`, ({ p, q }) => {
  const deny = needs("admin");
  if (deny) return deny;
  const repo = db.repos.find((r) => String(r.repo_id) === p[2]);
  return repo ? json(repoConfig(repo, q.get("path") || "transform.yaml")) : problem(404, "Repository not found");
});
route("POST", `${O}/projects`, ({ body }) => {
  const deny = needs("admin");
  if (deny) return deny;
  if (!db.account.identities.some((i) => i.provider === "github")) return problem(403, "Forbidden", "link your GitHub account before importing a repository");
  const { repo_id, config_path } = (body ?? {}) as { repo_id?: number; config_path?: string };
  const repo = db.repos.find((r) => r.repo_id === repo_id);
  if (!repo) return problem(404, "Repository not found");
  if (repo.archived) return problem(422, "Archived repository", "Archived repositories can't be imported.");
  if (repo.project_id) return problem(409, "Already imported", `${repo.full_name} is already a project.`);
  const id = `p-${db.projects.length + 1}`;
  const project = { id, provider: "github" as const, full_name: repo.full_name, default_branch: repo.default_branch, config_path: config_path || "transform.yaml", created_at: new Date().toISOString() };
  db.projects.push(project);
  db.serviceEnvs[id] = repoConfig(repo, project.config_path).services.map((svc) => ({ id: `se-${id}-${svc.name}`, service_id: `svc-${id}-${svc.name}`, service_name: svc.name, service_type: svc.type as "container", service_status: "active", environment_id: "env-production", environment_name: "production", env_version: 0 }));
  db.environments[id] = [{ id: "env-production", name: "production", branch: repo.default_branch, auto_deploy: true }];
  for (const e of db.serviceEnvs[id]) db.env[e.id] = { vars: [], version: 0, deployed_version: null };
  repo.project_id = id;
  audit("project.import", "project", id, { repo: repo.full_name });
  return json({ project, environments: [{ id: "env-production", name: "production", branch: repo.default_branch }], push_id: null }, 201);
});

// -- events (the live stream is mockFollowEvents below), plan, audit, domains ----------------------------------------
/** A member's name, as the server resolves an actor. */
const personName = (id?: string | null) => db.members.find((m) => m.user_id === id)?.display_name;
route("GET", `${O}/events`, ({ q }) => {
  const kinds = q.getAll("kind");
  const project = q.get("project");
  const se = q.get("service_env");
  const actor = q.get("actor");
  const from = q.get("from");
  const list = db.events.filter((e) => (!kinds.length || kinds.includes(e.kind)) && (!project || e.project_id === project) && (!se || e.service_env_id === se) && (!actor || e.actor_id === actor) && (!from || e.created_at >= from));
  const out = page(list, q.get("cursor"), Number(q.get("limit") ?? 50));
  return json({ ...out, items: out.items.map((e) => ({ ...e, actor_name: personName(e.actor_id) })) });
});
route("GET", `${O}/plan`, () => json({ plan: db.plans.find((p) => p.id === db.planId), features: { shell: true, custom_domains: true, disks: true }, instance_types: db.instanceTypes.filter((t) => db.plans.find((p) => p.id === db.planId)!.limits.instance_types.includes(t.id)) }));
route("GET", "/api/v1/plans", () => json({ items: db.plans }));
route("GET", `${O}/audit`, ({ q }) => {
  const deny = needs("admin");
  if (deny) return deny;
  const out = page(db.audit, q.get("cursor"), Number(q.get("limit") ?? 50));
  return json({ ...out, items: out.items.map((a) => ({ ...a, actor_name: personName(a.actor_user_id) })) });
});
route("GET", `${O}/service-envs/{id}/domains`, ({ p }) => json({ items: db.domains[p[1]!] ?? [] }));

/** Emits a new timeline event every few seconds (the live timeline in mock mode). */
export function mockFollowEvents(kinds: string[], onEvent: (e: ApiEvent) => void, project?: string): () => void {
  const templates: [ApiEvent["kind"], string, Record<string, unknown>][] = [
    ["deploy.started", "se-1", { deployment_id: "d-0", build_id: "b-0", trigger: "push", message: "feat: stream order status over SSE" }],
    ["instance.restarted", "se-1", { instance: 0 }],
    ["deploy.succeeded", "se-2", { deployment_id: "d-5", build_id: "b-5", trigger: "push", message: "fix: round cart totals to cents" }],
  ];
  let i = 0;
  const hear = (e: ApiEvent) => (!kinds.length || kinds.includes(e.kind)) && (!project || project === e.project_id) && onEvent(e);
  const id = setInterval(() => {
    const [kind, seId, payload] = templates[i++ % templates.length]!;
    const e: ApiEvent = { id: db.nextEventId++, kind, project_id: "p-1", service_env_id: seId, actor_kind: "system", actor_id: null, payload, created_at: new Date().toISOString() };
    db.events.unshift(e);
    hear(e);
  }, 6000);
  // A release moves on by itself, and says so when it does.
  const tick = setInterval(() => advance(), 1000);
  eventListeners.add(hear);
  return () => {
    clearInterval(id);
    clearInterval(tick);
    eventListeners.delete(hear);
  };
}
