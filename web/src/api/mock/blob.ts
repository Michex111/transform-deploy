/**
 * Blob stores of the organization: create and delete, connect to projects (which writes environment variables into the
 * project's services), browse and upload objects, rotate credentials, and a usage summary for Observability.
 */
import { ACCESS, DELETE_PHRASE, folderError, prefixError, storeNameError, varsFor, type BlobConnection, type BlobListing, type BlobObject, type BlobRegion, type BlobStore } from "@/lib/blob";
import { blobUrl, type BlobRec } from "./blob-seed";
import { db } from "./data";
import { audit, needs } from "./org";
import { limitsNow } from "./platform";
import { empty, json, problem, route } from "./router";

const O = "/api/v1/orgs/{org}";
export const REGIONS: BlobRegion[] = [{ id: "fra1", label: "Frankfurt, Germany" }, { id: "iad1", label: "Washington, D.C., USA" }, { id: "sin1", label: "Singapore" }];
const GB = 1_000_000_000;
const PLAN_LIMITS: Record<string, BlobStore["limits"]> = {
  hobby: { storage_bytes: 1 * GB, simple_ops: 10_000, advanced_ops: 2_000, transfer_bytes: 10 * GB },
  team: { storage_bytes: 100 * GB, simple_ops: 1_000_000, advanced_ops: 100_000, transfer_bytes: 1000 * GB },
  scale: { storage_bytes: 1000 * GB, simple_ops: 10_000_000, advanced_ops: 1_000_000, transfer_bytes: 10_000 * GB },
};
const limits = () => PLAN_LIMITS[db.planId] ?? PLAN_LIMITS.hobby!;
const projectName = (id: string) => db.projects.find((p) => p.id === id)?.full_name ?? id;
const servicesOf = (projectId: string) => (db.serviceEnvs[projectId] ?? []).filter((e) => !e.deleted);
const envsOf = (projectId: string) => [...new Set(servicesOf(projectId).map((e) => e.environment_name))];
const nowIso = () => new Date().toISOString();

const view = (r: BlobRec): BlobStore => ({
  id: r.id, name: r.name, region: r.region, access: r.access, created_at: r.created_at, token_rotated_at: r.token_rotated_at,
  size: r.objects.reduce((a, o) => a + o.size, 0), objects: r.objects.filter((o) => !o.pathname.endsWith("/")).length,
  simple_ops: r.simple_ops, advanced_ops: r.advanced_ops, transfer_bytes: r.transfer_bytes, limits: limits(),
  connections: r.connections.map((c): BlobConnection => ({ id: c.id, project_id: c.project_id, project_name: projectName(c.project_id), prefix: c.prefix, environments: envsOf(c.project_id), vars: varsFor(c.prefix, c.token) })),
});
const find = (sid?: string) => db.blob.stores.find((s) => s.id === sid);
const touchEnv = (seId: string) => {
  const st = db.env[seId] ?? (db.env[seId] = { version: 0, deployed_version: 0, vars: [] });
  st.version += 1;
  return st;
};

/** Write the connection's variables into every service of the project. Nothing is written if any name is taken. */
function writeVars(r: BlobRec, projectId: string, prefix: string, token: boolean, ignore: string[] = []): Response | null {
  const keys = varsFor(prefix, token);
  for (const se of servicesOf(projectId)) {
    const taken = db.env[se.id]?.vars.find((v) => keys.includes(v.key) && !ignore.includes(v.key));
    if (taken) return problem(409, "Name already used", `${taken.key} is already set on ${se.service_name} (${se.environment_name}). Pick another prefix.`);
  }
  const at = nowIso();
  for (const se of servicesOf(projectId)) {
    const st = touchEnv(se.id);
    st.vars.push({ key: keys[0]!, secret: false, value: r.id, updated_at: at });
    if (token) st.vars.push({ key: keys[1]!, secret: true, value: null, updated_at: at });
  }
  return null;
}
function dropVars(projectId: string, prefix: string) {
  const keys = varsFor(prefix, true);
  for (const se of servicesOf(projectId)) {
    const st = touchEnv(se.id);
    st.vars = st.vars.filter((v) => !keys.includes(v.key));
  }
}
const dropConnection = (r: BlobRec, c: BlobRec["connections"][number]) => {
  dropVars(c.project_id, c.prefix);
  r.connections = r.connections.filter((x) => x.id !== c.id);
};
function connect(r: BlobRec, b: { project_id?: string; prefix?: string; token?: boolean }): Response | BlobRec["connections"][number] {
  if (!b.project_id || !db.projects.some((p) => p.id === b.project_id)) return problem(400, "Pick a project", "That project does not exist.");
  const prefix = b.prefix ?? "BLOB";
  const bad = prefixError(prefix);
  if (bad) return problem(400, "Bad prefix", bad);
  if (r.connections.some((c) => c.project_id === b.project_id)) return problem(409, "Already connected", `${r.name} is already connected to ${projectName(b.project_id)}.`);
  const token = b.token !== false;
  const clash = writeVars(r, b.project_id, prefix, token);
  if (clash) return clash;
  const c = { id: `cn-${db.blob.next++}`, project_id: b.project_id, prefix, token };
  r.connections.push(c);
  return c;
}

// -- stores ------------------------------------------------------------------------------------------------------------------
route("GET", `${O}/blob-regions`, () => json({ items: REGIONS }), 40);
route("GET", `${O}/stores`, ({ q }) => {
  const project = q.get("project");
  const items = db.blob.stores.filter((s) => !project || s.connections.some((c) => c.project_id === project)).map(view);
  return json({ items, limit: limitsNow().blob_stores });
});
route("POST", `${O}/stores`, ({ body }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const b = (body ?? {}) as { name?: string; region?: string; access?: string; connect?: { project_id?: string; prefix?: string; token?: boolean } };
  const name = (b.name ?? "").trim();
  const bad = storeNameError(name);
  if (bad) return problem(400, "Bad name", bad);
  if (!REGIONS.some((r) => r.id === b.region)) return problem(400, "Bad region", "Pick one of the regions offered.");
  if (!ACCESS.some((a) => a.value === b.access)) return problem(400, "Bad access", "Access is private or public.");
  if (db.blob.stores.some((s) => s.name.toLowerCase() === name.toLowerCase())) return problem(409, "Name taken", `A store called ${name} already exists.`);
  if (db.blob.stores.length >= limitsNow().blob_stores) return problem(409, "Limit reached", `Your plan allows ${limitsNow().blob_stores} blob store${limitsNow().blob_stores === 1 ? "" : "s"}.`);
  const r: BlobRec = { id: `st-${db.blob.next++}`, name, region: b.region!, access: b.access as BlobRec["access"], created_at: nowIso(), token_rotated_at: null, simple_ops: 0, advanced_ops: 0, transfer_bytes: 0, connections: [], objects: [] };
  if (b.connect?.project_id) {
    const c = connect(r, b.connect);
    if (c instanceof Response) return c;
  }
  db.blob.stores.push(r);
  audit("blob.create", "store", r.id, { name });
  return json(view(r), 201);
});
route("GET", `${O}/stores/{sid}`, ({ p }) => {
  const r = find(p[1]);
  return r ? json(view(r)) : problem(404, "Store not found");
});
route("PATCH", `${O}/stores/{sid}`, ({ p, body }) => {
  const deny = needs("admin");
  if (deny) return deny;
  const r = find(p[1]);
  if (!r) return problem(404, "Store not found");
  const name = String((body as { name?: string } | undefined)?.name ?? "").trim();
  const bad = storeNameError(name);
  if (bad) return problem(400, "Bad name", bad);
  if (db.blob.stores.some((s) => s.id !== r.id && s.name.toLowerCase() === name.toLowerCase())) return problem(409, "Name taken", `A store called ${name} already exists.`);
  r.name = name;
  return json(view(r));
});
route("DELETE", `${O}/stores/{sid}`, ({ p, body }) => {
  const deny = needs("admin");
  if (deny) return deny;
  const r = find(p[1]);
  if (!r) return problem(404, "Store not found");
  const said = (body as { confirm?: string[] } | undefined)?.confirm ?? [];
  if (said[0] !== r.name || said[1] !== DELETE_PHRASE) return problem(400, "Not confirmed", `Send the store name and "${DELETE_PHRASE}" as confirm.`);
  for (const c of [...r.connections]) dropConnection(r, c);
  db.blob.stores = db.blob.stores.filter((s) => s.id !== r.id);
  audit("blob.delete", "store", r.id, { name: r.name });
  return empty();
});
/** New tokens at once. The old one keeps working for `delay_days` (0 to 30). */
route("POST", `${O}/stores/{sid}/rotate`, ({ p, body }) => {
  const deny = needs("admin");
  if (deny) return deny;
  const r = find(p[1]);
  if (!r) return problem(404, "Store not found");
  const days = Number((body as { delay_days?: number } | undefined)?.delay_days ?? 0);
  if (!Number.isInteger(days) || days < 0 || days > 30) return problem(400, "Bad delay", "The old token can stay valid for 0 to 30 days.");
  const at = nowIso();
  r.token_rotated_at = at;
  for (const c of r.connections.filter((x) => x.token)) for (const se of servicesOf(c.project_id)) {
    const v = touchEnv(se.id).vars.find((x) => x.key === `${c.prefix}_READ_WRITE_TOKEN`);
    if (v) v.updated_at = at;
  }
  audit("blob.rotate", "store", r.id, { delay_days: days });
  return json({ rotated_at: at, old_token_valid_until: days ? new Date(Date.now() + days * 86_400_000).toISOString() : null });
});

// -- connections ---------------------------------------------------------------------------------------------------------------
route("POST", `${O}/stores/{sid}/connections`, ({ p, body }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const r = find(p[1]);
  if (!r) return problem(404, "Store not found");
  const c = connect(r, (body ?? {}) as { project_id?: string });
  if (c instanceof Response) return c;
  audit("blob.connect", "store", r.id, { project: c.project_id });
  return json(view(r).connections.find((x) => x.id === c.id), 201);
});
route("PATCH", `${O}/stores/{sid}/connections/{cid}`, ({ p, body }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const r = find(p[1]);
  const c = r?.connections.find((x) => x.id === p[2]);
  if (!r || !c) return problem(404, "Connection not found");
  const prefix = String((body as { prefix?: string } | undefined)?.prefix ?? "");
  const bad = prefixError(prefix);
  if (bad) return problem(400, "Bad prefix", bad);
  if (prefix === c.prefix) return json(view(r).connections.find((x) => x.id === c.id));
  const old = varsFor(c.prefix, c.token);
  const clash = writeVars(r, c.project_id, prefix, c.token, old);
  if (clash) return clash;
  // The new names are written; take the old ones out.
  for (const se of servicesOf(c.project_id)) {
    const st = db.env[se.id]!;
    st.vars = st.vars.filter((v) => !(old.includes(v.key) && v.key !== `${prefix}_STORE_ID` && v.key !== `${prefix}_READ_WRITE_TOKEN`));
  }
  c.prefix = prefix;
  return json(view(r).connections.find((x) => x.id === c.id));
});
route("DELETE", `${O}/stores/{sid}/connections/{cid}`, ({ p }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const r = find(p[1]);
  const c = r?.connections.find((x) => x.id === p[2]);
  if (!r || !c) return problem(404, "Connection not found");
  dropConnection(r, c);
  audit("blob.disconnect", "store", r.id, { project: c.project_id });
  return empty();
});

// -- objects ---------------------------------------------------------------------------------------------------------------------
route("GET", `${O}/stores/{sid}/blobs`, ({ p, q }) => {
  const r = find(p[1]);
  if (!r) return problem(404, "Store not found");
  const prefix = q.get("prefix") ?? "";
  const needle = (q.get("q") ?? "").toLowerCase();
  r.simple_ops += 1;
  const here = r.objects.filter((o) => o.pathname.startsWith(prefix) && o.pathname !== prefix);
  const folders = new Set<string>();
  const items: BlobObject[] = [];
  for (const o of here) {
    const rest = o.pathname.slice(prefix.length);
    const slash = rest.indexOf("/");
    if (slash >= 0) folders.add(prefix + rest.slice(0, slash + 1));
    else items.push(o);
  }
  const keep = (name: string) => !needle || name.toLowerCase().includes(needle);
  const out: BlobListing = { prefix, folders: [...folders].filter(keep).sort(), items: items.filter((o) => keep(o.pathname) || keep(o.url)).sort((a, b) => a.pathname.localeCompare(b.pathname)) };
  return json(out);
});
/** The mock keeps what was uploaded as metadata only. The real store takes the bytes. */
route("PUT", `${O}/stores/{sid}/blobs`, ({ p, body }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const r = find(p[1]);
  if (!r) return problem(404, "Store not found");
  const b = (body ?? {}) as { pathname?: string; size?: number; content_type?: string };
  const pathname = (b.pathname ?? "").replace(/^\/+/, "");
  if (!pathname || pathname.endsWith("/") || pathname.length > 512) return problem(400, "Bad path", "Give the blob a name, like images/logo.png.");
  if (!Number.isFinite(b.size) || b.size! < 0) return problem(400, "Bad size");
  const total = r.objects.reduce((a, o) => a + o.size, 0) + b.size! - (r.objects.find((o) => o.pathname === pathname)?.size ?? 0);
  if (total > limits().storage_bytes) return problem(409, "Out of space", "This store is full for your plan.");
  const o: BlobObject = { pathname, size: b.size!, content_type: b.content_type || "application/octet-stream", uploaded_at: nowIso(), url: blobUrl(r.id, pathname) };
  r.objects = [...r.objects.filter((x) => x.pathname !== pathname), o];
  r.advanced_ops += 1;
  r.transfer_bytes += o.size;
  return json(o, 201);
});
route("DELETE", `${O}/stores/{sid}/blobs`, ({ p, q }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const r = find(p[1]);
  if (!r) return problem(404, "Store not found");
  const path = q.get("pathname") ?? "";
  const hit = r.objects.filter((o) => o.pathname === path || (path.endsWith("/") && o.pathname.startsWith(path)));
  if (!path || hit.length === 0) return problem(404, "Blob not found");
  r.objects = r.objects.filter((o) => !hit.includes(o));
  r.advanced_ops += 1;
  return empty();
});
route("POST", `${O}/stores/{sid}/folders`, ({ p, body }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const r = find(p[1]);
  if (!r) return problem(404, "Store not found");
  const path = String((body as { path?: string } | undefined)?.path ?? "").trim().replace(/\/+$/, "");
  const bad = folderError(path);
  if (bad) return problem(400, "Bad folder name", bad);
  const marker = `${path}/`;
  if (!r.objects.some((o) => o.pathname === marker)) r.objects.push({ pathname: marker, size: 0, content_type: "application/x-directory", uploaded_at: nowIso(), url: blobUrl(r.id, marker) });
  return json({ path: marker }, 201);
});

// -- usage (Observability) ---------------------------------------------------------------------------------------------------------
const hash = (s: string) => [...s].reduce((h, c) => (Math.imul(h, 31) + c.charCodeAt(0)) | 0, 7);
/** Operations and transfer per store over a range: the month's totals spread over the hours, with a little wobble. */
route("GET", `${O}/blob-usage`, ({ q }) => {
  const now = Date.now();
  const to = q.get("to") ? Number(q.get("to")) * 1000 : now;
  const from = q.get("from") ? Number(q.get("from")) * 1000 : to - 12 * 3_600_000;
  if (!(to > from)) return problem(400, "Bad range", "to must be after from");
  const project = q.get("project");
  const N = 24;
  const hours = (to - from) / 3_600_000;
  const series = Array.from({ length: N }, (_, i) => ({ t: Math.floor((from + (i * (to - from)) / N) / 1000), simple: 0, advanced: 0, transfer_in: 0, transfer_out: 0 }));
  const stores = db.blob.stores.filter((s) => !project || s.connections.some((c) => c.project_id === project)).map((s) => {
    const perHour = (n: number) => n / 120; // a busy few days of the month, so the chart is not all zeros
    const spark = new Array<number>(12).fill(0);
    let simple = 0, advanced = 0, tin = 0, tout = 0;
    for (let i = 0; i < N; i++) {
      const wobble = 0.6 + 0.8 * ((Math.abs(hash(`${s.id}${i}`)) % 100) / 100);
      const k = (hours / N) * wobble;
      const sm = Math.round(perHour(s.simple_ops) * k), ad = Math.round(perHour(s.advanced_ops) * k);
      const out = Math.round(perHour(s.transfer_bytes) * k * 0.8), inn = Math.round(perHour(s.transfer_bytes) * k * 0.2);
      series[i]!.simple += sm; series[i]!.advanced += ad; series[i]!.transfer_out += out; series[i]!.transfer_in += inn;
      simple += sm; advanced += ad; tin += inn; tout += out;
      spark[Math.floor(i / 2)]! += sm + ad;
    }
    return { id: s.id, name: s.name, size: s.objects.reduce((a, o) => a + o.size, 0), simple, advanced, transfer_in: tin, transfer_out: tout, series: spark };
  });
  return json({ from: Math.floor(from / 1000), to: Math.floor(to / 1000), series, stores });
});
