/** Project pages: environments, deploy hooks, archiving. */
import type { Environment } from "../types";
import { db } from "./data";
import { audit, needs } from "./org";
import { empty, json, problem, route } from "./router";

const O = "/api/v1/orgs/{org}/projects/{id}";
const NAME = /^[a-z][a-z0-9-]{0,30}$/;
const envsOf = (pid: string) => (db.environments[pid] ??= []);
const live = (pid: string, envName: string) => (db.serviceEnvs[pid] ?? []).filter((e) => e.environment_name === envName && e.service_status === "active");

route("DELETE", O, ({ p }) => {
  const deny = needs("admin");
  if (deny) return deny;
  const pr = db.projects.find((x) => x.id === p[1]);
  if (!pr) return problem(404, "Project not found");
  db.projects = db.projects.filter((x) => x !== pr);
  for (const r of db.repos) if (r.project_id === pr.id) r.project_id = null;
  audit("project.archive", "project", pr.id, { repo: pr.full_name });
  return empty();
});

// -- environments ---------------------------------------------------------------------------------------------------
route("POST", `${O}/environments`, ({ p, body }) => {
  const deny = needs("admin");
  if (deny) return deny;
  const { name = "", branch = "" } = (body ?? {}) as { name?: string; branch?: string };
  if (!NAME.test(name)) return problem(422, "Invalid name", "Use lowercase letters, digits and dashes, starting with a letter (31 characters at most).");
  if (!branch.trim()) return problem(422, "Invalid branch", "A branch is required.");
  if (envsOf(p[1]!).some((e) => e.name === name)) return problem(409, "Already exists", `This project already has an environment called ${name}.`);
  const e: Environment = { id: `env-${name}`, name, branch: branch.trim(), auto_deploy: true };
  envsOf(p[1]!).push(e);
  audit("environment.create", "environment", e.id, { name, branch: e.branch });
  return json(e, 201);
});
route("PATCH", `${O}/environments/{eid}`, ({ p, body }) => {
  const deny = needs("admin");
  if (deny) return deny;
  const e = envsOf(p[1]!).find((x) => x.id === p[2]);
  if (!e) return problem(404, "Environment not found");
  const b = (body ?? {}) as Partial<Pick<Environment, "name" | "branch" | "auto_deploy">>;
  if (b.name !== undefined && b.name !== e.name) {
    if (!NAME.test(b.name)) return problem(422, "Invalid name", "Use lowercase letters, digits and dashes, starting with a letter (31 characters at most).");
    if (envsOf(p[1]!).some((x) => x.name === b.name)) return problem(409, "Already exists", `This project already has an environment called ${b.name}.`);
    for (const s of db.serviceEnvs[p[1]!] ?? []) if (s.environment_name === e.name) { s.environment_name = b.name; s.environment_id = `env-${b.name}`; }
    e.name = b.name;
    e.id = `env-${b.name}`;
  }
  if (b.branch !== undefined) e.branch = b.branch;
  if (b.auto_deploy !== undefined) e.auto_deploy = b.auto_deploy;
  audit("environment.update", "environment", e.id, { ...b });
  return json(e);
});
route("DELETE", `${O}/environments/{eid}`, ({ p }) => {
  const deny = needs("admin");
  if (deny) return deny;
  const e = envsOf(p[1]!).find((x) => x.id === p[2]);
  if (!e) return problem(404, "Environment not found");
  const running = live(p[1]!, e.name);
  if (running.length) return problem(409, "Environment in use", `${running.map((r) => r.service_name).join(", ")} still ${running.length === 1 ? "runs" : "run"} in ${e.name}. Delete or suspend ${running.length === 1 ? "it" : "them"} first.`);
  db.environments[p[1]!] = envsOf(p[1]!).filter((x) => x !== e);
  audit("environment.delete", "environment", e.id, { name: e.name });
  return empty();
});

// -- deploy hooks ----------------------------------------------------------------------------------------------------
route("GET", `${O}/deploy-hooks`, ({ p }) => needs("developer") ?? json({ items: db.hooks[p[1]!] ?? [] }));
route("POST", `${O}/deploy-hooks`, ({ p, body }) => {
  const deny = needs("admin");
  if (deny) return deny;
  const { name = "", environment = "" } = (body ?? {}) as { name?: string; environment?: string };
  if (!name.trim() || name.length > 60) return problem(422, "Invalid name", "Give the hook a name of up to 60 characters.");
  if (!envsOf(p[1]!).some((e) => e.name === environment)) return problem(404, "Environment not found", `This project has no environment called ${environment}.`);
  const token = Math.random().toString(36).slice(2, 10) + Math.random().toString(36).slice(2, 10);
  const hook = { id: `hook-${Date.now()}`, name: name.trim(), environment, hint: `…${token.slice(-4)}`, created_at: new Date().toISOString(), last_used_at: null };
  (db.hooks[p[1]!] ??= []).push(hook);
  audit("deploy_hook.create", "project", p[1]!, { name: hook.name });
  return json({ hook, url: `https://cp.example.com/hooks/deploy/${token}` }, 201);
});
route("DELETE", `${O}/deploy-hooks/{hid}`, ({ p }) => {
  const deny = needs("admin");
  if (deny) return deny;
  const list = db.hooks[p[1]!] ?? [];
  if (!list.some((h) => h.id === p[2])) return problem(404, "Hook not found");
  db.hooks[p[1]!] = list.filter((h) => h.id !== p[2]);
  audit("deploy_hook.revoke", "project", p[1]!, {});
  return empty();
});

const projectById = (id: string) => db.projects.find((x) => x.id === id);
route("PATCH", O, ({ p, body }) => {
  const deny = needs("admin");
  if (deny) return deny;
  const project = projectById(p[1]!);
  if (!project) return problem(404, "Project not found");
  const b = (body ?? {}) as { display_name?: string; commit_checks?: boolean };
  if (b.display_name !== undefined) project.display_name = b.display_name.trim() || null;
  if (b.commit_checks !== undefined) project.commit_checks = b.commit_checks;
  return json(project);
});
