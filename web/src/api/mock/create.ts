/** Endpoints behind Create New (deploy, domain, environment variable) and the usage numbers the Usage page meters. */
import type { Domain, EnvVar } from "../types";
import { allDeployments, db, dep } from "./data";
import { audit, needs } from "./org";
import { empty, json, problem, route } from "./router";

const O = "/api/v1/orgs/{org}";

// -- usage (proposed endpoint: see web/API_REQUESTS.md) --------------------------------------------------------------
route("GET", `${O}/usage`, () => {
  // `localStorage.mock_no_usage = "1"` behaves like a control plane that predates this endpoint.
  if (localStorage.getItem("mock_no_usage") === "1") return problem(404, "Not Found");
  const envs = Object.values(db.serviceEnvs).flat();
  const day = Date.now() - 24 * 3600_000;
  return json({
    services: new Set(envs.filter((e) => e.service_status === "active").map((e) => e.service_id)).size,
    instances: envs.filter((e) => e.service_type === "container").reduce((n, e) => n + (e.id === "se-1" ? 2 : 1), 0),
    domains: Object.values(db.domains).flat().filter((d) => d.kind === "custom").length,
    builds_today: allDeployments().filter((d) => Date.parse(d.created_at) > day).length,
    concurrent_builds: allDeployments().filter((d) => d.status === "in_progress").length,
    largest_disk_bytes: 420 * 2 ** 20,
    as_of: new Date().toISOString(),
  });
});

// -- deploy a project's environment ------------------------------------------------------------------------------------
route("POST", `${O}/projects/{id}/deploy`, ({ p, body }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const { environment, force, sha, services } = (body ?? {}) as { environment?: string; force?: boolean; sha?: string; services?: string[] };
  const envs = (db.serviceEnvs[p[1]!] ?? []).filter((e) => e.environment_name === environment && (!services?.length || services.includes(e.service_name)));
  if (!environment || envs.length === 0) return problem(404, "Nothing to deploy", `No service of this project runs in "${environment ?? ""}"${services?.length ? ` with those names` : ""}.`);
  const resolved = sha || envs[0]!.deployed_sha || "0000000000";
  const n = allDeployments().length;
  for (const e of envs) {
    const d = dep(`d-${n + 1 + envs.indexOf(e)}`, e.id, `b-${n + 1 + envs.indexOf(e)}`, "in_progress", resolved, 0, 0, "manual");
    d.force = !!force;
    (db.deployments[e.id] ??= []).unshift(d);
  }
  audit("project.deploy", "project", p[1]!, { environment, force: !!force });
  return json({ push_id: `push-manual-${n + 1}`, sha: resolved }, 202);
});

// -- domains -----------------------------------------------------------------------------------------------------------
const HOST = /^(?=.{1,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,63}$/;
route("POST", `${O}/service-envs/{id}/domains`, ({ p, body }) => {
  const deny = needs("admin");
  if (deny) return deny;
  const hostname = String((body as { hostname?: string })?.hostname ?? "").trim().toLowerCase();
  if (!HOST.test(hostname)) return problem(422, "Invalid hostname", "Use a full domain name such as app.example.com.");
  const all = Object.values(db.domains).flat();
  if (all.some((d) => d.hostname === hostname)) return problem(409, "Already claimed", `${hostname} is already in use.`);
  const cap = db.plans.find((x) => x.id === db.planId)!.limits.max_domains;
  if (all.filter((d) => d.kind === "custom").length + 1 > cap) return problem(402, "Plan limit reached", `Your plan allows ${cap} custom domains.`);
  const d: Domain = {
    id: `dom-${all.length + 1}`, hostname, kind: "custom", verified: false, created_at: new Date().toISOString(),
    dns: { txt_name: `_transform-challenge.${hostname}`, txt_value: `transform-verify=${btoa(hostname).slice(0, 22)}`, cname_target: "edge.transform.example" },
  };
  (db.domains[p[1]!] ??= []).push(d);
  audit("domain.create", "domain", d.id, { hostname });
  return json(d, 201);
});
route("POST", `${O}/domains/{id}/verify`, ({ p }) => {
  const deny = needs("admin");
  if (deny) return deny;
  const d = Object.values(db.domains).flat().find((x) => x.id === p[1]);
  if (!d) return problem(404, "Domain not found");
  // The mock's DNS "propagates" on the second check, so both outcomes can be tried.
  const tries = (db.domainChecks[d.id] = (db.domainChecks[d.id] ?? 0) + 1);
  if (!d.verified && tries < 2) return problem(422, "Not verified yet", `The TXT record ${d.dns?.txt_name ?? ""} was not found. DNS changes can take a few minutes.`);
  d.verified = true;
  d.verified_at = new Date().toISOString();
  d.url = `https://${d.hostname}`;
  return json(d);
});

route("DELETE", `${O}/domains/{id}`, ({ p }) => {
  const deny = needs("admin");
  if (deny) return deny;
  const entry = Object.entries(db.domains).find(([, list]) => list.some((x) => x.id === p[1]));
  const d = entry?.[1].find((x) => x.id === p[1]);
  if (!entry || !d) return problem(404, "Domain not found");
  if (d.kind === "platform") return problem(409, "Can't remove this name", "The platform's own name for the service cannot be removed.");
  if (entry[1].some((x) => x.redirect_to === d.hostname)) return problem(409, "Redirect target", "Other hostnames redirect to this one; change them first.");
  db.domains[entry[0]] = entry[1].filter((x) => x.id !== d.id);
  audit("domain.delete", "domain", d.id, { hostname: d.hostname });
  return empty();
});

route("PATCH", `${O}/domains/{id}`, ({ p, body }) => {
  const deny = needs("admin");
  if (deny) return deny;
  const list = Object.values(db.domains).find((l) => l.some((x) => x.id === p[1]));
  const d = list?.find((x) => x.id === p[1]);
  if (!list || !d) return problem(404, "Domain not found");
  const to = (body as { redirect_to?: string | null } | undefined)?.redirect_to || null;
  if (to) {
    if (!list.some((x) => x.hostname === to && x.id !== d.id && x.verified && !x.redirect_to)) return problem(422, "Invalid redirect", "The target must be a verified hostname of this service that does not itself redirect.");
    if (list.some((x) => x.redirect_to === d.hostname)) return problem(409, "Redirect target", "Other hostnames redirect to this one; change them first.");
  }
  d.redirect_to = to;
  audit("domain.redirect", "domain", d.id, { hostname: d.hostname, redirect_to: to });
  return json(d);
});

// -- connect ---------------------------------------------------------------------------------------------------------------
route("GET", `${O}/service-envs/{id}/connect`, ({ p }) => {
  const owner = Object.entries(db.serviceEnvs).find(([, list]) => list.some((e) => e.id === p[1]));
  const se = owner?.[1].find((e) => e.id === p[1]);
  if (!owner || !se) return problem(404, "Service not found");
  const domains = db.domains[se.id] ?? [];
  const platform = domains.find((d) => d.verified && d.kind === "platform");
  const url = (platform ?? domains.find((d) => d.verified))?.url ?? null;
  const container = se.service_type === "container" && !!se.current_deployment_id;
  const hooks = needs("developer") ? null : (db.hooks[owner[0]] ?? []).filter((h) => h.environment === se.environment_name);
  const snippets: { title: string; command: string }[] = [];
  if (url) snippets.push({ title: "Check that it answers", command: `curl -i ${url}/` });
  snippets.push({ title: "Follow what it prints", command: `transform logs ${se.service_name} --env ${se.environment_name} -f` });
  snippets.push({ title: "Deploy it again", command: `transform deploy ${se.service_name} --env ${se.environment_name}` });
  if (hooks?.length) snippets.push({ title: "Deploy from a script or CI (the token is shown only when a hook is created)", command: "curl -X POST https://cp.example.com/hooks/deploy/<token>" });
  for (const d of domains.filter((x) => !x.verified).sort((a, b) => a.hostname.localeCompare(b.hostname))) snippets.push({ title: `Check the DNS records for ${d.hostname}`, command: `transform domains verify ${se.service_name} ${d.hostname} --env ${se.environment_name}` });
  return json({
    service: se.service_name, environment: se.environment_name, type: se.service_type, deployed: !!se.current_deployment_id, url,
    port: container ? 8000 : null, protocol: container ? "http" : null, domains, deploy_hooks: hooks, deploy_hook_url: hooks ? "https://cp.example.com/hooks/deploy/<token>" : null, snippets,
  });
});

// -- environment variables -----------------------------------------------------------------------------------------------
const projectOf = (se: string) => Object.entries(db.serviceEnvs).find(([, list]) => list.some((e) => e.id === se))?.[0];

route("GET", `${O}/shared-env`, () => json({ items: db.sharedEnv.map((s) => ({ ...s, value: s.secret ? null : s.value })) }));
route("PUT", `${O}/shared-env/{key}`, ({ p, body }) => {
  const deny = needs("admin");
  if (deny) return deny;
  const { value, secret, projects } = (body ?? {}) as { value?: string; secret?: boolean; projects?: string[] };
  const key = p[1]!;
  if (key === "PORT" || key.startsWith("TRANSFORM_")) return problem(422, "Reserved name", `${key} is set by the platform (PORT and names starting with TRANSFORM_)`);
  const cur = db.sharedEnv.find((s) => s.key === key);
  if (value === undefined && !cur) return problem(422, "Value required", "A new variable needs a value.");
  if (value === undefined && cur?.secret && !secret) return problem(422, "Value required", "Enter the value again to stop it being secret.");
  const next = { key, secret: !!secret, value: value ?? cur!.value, projects: projects ?? [], updated_at: new Date().toISOString(), updated_by: db.me.user.display_name };
  db.sharedEnv = [...db.sharedEnv.filter((s) => s.key !== key), next].sort((a, b) => a.key.localeCompare(b.key));
  audit("env.shared.set", "shared_env", key, { projects: next.projects.length });
  return json({ ...next, value: next.secret ? null : next.value });
});
route("DELETE", `${O}/shared-env/{key}`, ({ p }) => {
  const deny = needs("admin");
  if (deny) return deny;
  if (!db.sharedEnv.some((s) => s.key === p[1])) return problem(404, "Variable not found");
  db.sharedEnv = db.sharedEnv.filter((s) => s.key !== p[1]);
  return empty();
});
route("GET", `${O}/projects/{id}/env-warnings`, ({ p }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const envs = db.serviceEnvs[p[1]!] ?? [];
  const items: { service: string; key: string; environments: string[] }[] = [];
  for (const prod of envs.filter((e) => e.environment_name === "production")) {
    for (const v of db.env[prod.id]?.vars.filter((x) => x.secret) ?? []) {
      const value = db.secretValues[`${prod.id}:${v.key}`];
      const same = value === undefined ? [] : envs.filter((e) => e.service_name === prod.service_name && e.id !== prod.id && db.secretValues[`${e.id}:${v.key}`] === value).map((e) => e.environment_name);
      if (same.length) items.push({ service: prod.service_name, key: v.key, environments: same.sort() });
    }
  }
  return json({ items });
});
route("GET", `${O}/service-envs/{id}/env`, ({ p }) => {
  const e = db.env[p[1]!];
  if (!e) return problem(404, "Service not found");
  const pid = projectOf(p[1]!);
  const own = new Set(e.vars.map((v) => v.key));
  return json({ ...e, shared: db.sharedEnv.filter((s) => pid && s.projects.includes(pid) && !own.has(s.key)).map((s) => ({ key: s.key, secret: s.secret })) });
});
const KEY = /^[A-Za-z_][A-Za-z0-9_]*$/;
route("PATCH", `${O}/service-envs/{id}/env`, ({ p, body }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const state = db.env[p[1]!];
  if (!state) return problem(404, "Service not found");
  const { set = [], unset = [] } = (body ?? {}) as { set?: { key: string; value: string; secret?: boolean }[]; unset?: string[] };
  if (set.length + unset.length > 200) return problem(422, "Too many changes", "Set or remove at most 200 variables at a time.");
  const bad = set.find((v) => !KEY.test(v.key));
  if (bad) return problem(422, "Invalid name", `"${bad.key}" is not a valid variable name (letters, digits and underscores; it can't start with a digit).`);
  const now = new Date().toISOString();
  for (const v of set) {
    const next: EnvVar = { key: v.key, secret: !!v.secret, value: v.secret ? null : v.value, updated_at: now, updated_by: db.me.user.display_name };
    // The mock keeps what a secret was set to, only to compare environments as the server does.
    db.secretValues[`${p[1]}:${v.key}`] = v.value;
    const i = state.vars.findIndex((x) => x.key === v.key);
    if (i >= 0) state.vars[i] = next;
    else state.vars.push(next);
  }
  state.vars = state.vars.filter((v) => !unset.includes(v.key));
  state.version += 1;
  // A running service is redeployed with the new values.
  const se = Object.values(db.serviceEnvs).flat().find((e) => e.id === p[1]);
  if (se?.current_deployment_id) {
    const n = allDeployments().length + 1;
    (db.deployments[se.id] ??= []).unshift(dep(`d-${n}`, se.id, `b-${n}`, "in_progress", se.deployed_sha ?? "0000000", 0, 0, "env_change"));
    state.deployed_version = state.version;
  }
  audit("env.update", "service_env", p[1]!, { set: set.map((v) => v.key), unset });
  return json(state);
});
