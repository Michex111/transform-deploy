/**
 * Blob stores of the organization: create and delete, connect to projects (which writes environment variables into the
 * project's services), browse and upload objects, rotate credentials, and a usage summary for Observability.
 */
import { ACCESS, DELETE_PHRASE, MAX_ACTIVE_KEYS, folderError, prefixError, s3Vars, storeNameError, tokenVar, varsFor, type BlobAccessKey, type BlobConnection, type BlobConnectionInput, type BlobListing, type BlobObject, type BlobRegion, type BlobStore, type BlobToken, type TokenKind } from "@/lib/blob";
import { blobUrl, type BlobRec, type ConnRec, type KeyRec, type TokenRec } from "./blob-seed";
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

const s3Endpoint = (region: string) => `https://${region}.s3.blob.transform.example`;
const ALNUM = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789";
const rand = (n: number, set = ALNUM) => Array.from({ length: n }, () => set[Math.floor(Math.random() * set.length)]).join("");
const newKeyId = () => `TKIA${rand(16, ALNUM.slice(0, 26) + "234567")}`;
const newTokenValue = (storeId: string, kind: TokenKind) => `trf_blob_${kind === "read_write" ? "rw" : "ro"}_${storeId}_${rand(32)}`;
const specOf = (c: Pick<ConnRec, "token" | "token_kind" | "s3">) => ({ token: c.token, kind: c.token_kind, s3: c.s3 });
const conVars = (c: ConnRec, prefix = c.prefix) => varsFor(prefix, specOf(c));

const keyView = (r: BlobRec, k: KeyRec): BlobAccessKey => ({
  id: k.id, name: k.name, access_key_id: k.access_key_id, secret_hint: k.secret.slice(-4), created_at: k.created_at, last_used_at: k.last_used_at, status: k.status,
  connection_id: k.connection_id, project_name: k.connection_id ? projectName(r.connections.find((c) => c.id === k.connection_id)?.project_id ?? "") : null,
});
const tokenView = (r: BlobRec, t: TokenRec): BlobToken => ({
  id: t.id, name: t.name, kind: t.kind, hint: t.value.slice(-4), created_at: t.created_at, expires_at: t.expires_at, last_used_at: t.last_used_at, status: t.status,
  connection_id: t.connection_id, project_name: t.connection_id ? projectName(r.connections.find((c) => c.id === t.connection_id)?.project_id ?? "") : null,
});
const view = (r: BlobRec): BlobStore => ({
  id: r.id, name: r.name, region: r.region, s3_endpoint: s3Endpoint(r.region), access: r.access, created_at: r.created_at, token_rotated_at: r.token_rotated_at,
  size: r.objects.reduce((a, o) => a + o.size, 0), objects: r.objects.filter((o) => !o.pathname.endsWith("/")).length,
  simple_ops: r.simple_ops, advanced_ops: r.advanced_ops, transfer_bytes: r.transfer_bytes, limits: limits(),
  connections: r.connections.map((c) => connView(c)),
});
const connView = (c: ConnRec): BlobConnection => ({ id: c.id, project_id: c.project_id, project_name: projectName(c.project_id), prefix: c.prefix, environments: c.environments, token_kind: c.token ? c.token_kind : null, s3: c.s3, vars: conVars(c) });
const find = (sid?: string) => db.blob.stores.find((s) => s.id === sid);
const touchEnv = (seId: string) => {
  const st = db.env[seId] ?? (db.env[seId] = { version: 0, deployed_version: 0, vars: [] });
  st.version += 1;
  return st;
};
/** The services a connection writes to: those of the project in one of its environments. */
const targets = (projectId: string, environments: string[]) => servicesOf(projectId).filter((e) => environments.includes(e.environment_name));
const activeKeys = (r: BlobRec) => r.keys.filter((k) => k.status === "active");

/** The first existing variable of `keys` on any target service, as a 409; null when every name is free. */
function clashOf(projectId: string, environments: string[], keys: string[], ignore: string[] = []): Response | null {
  for (const se of targets(projectId, environments)) {
    const taken = db.env[se.id]?.vars.find((v) => keys.includes(v.key) && !ignore.includes(v.key));
    if (taken) return problem(409, "Name already used", `${taken.key} is already set on ${se.service_name} (${se.environment_name}). Pick another prefix.`);
  }
  return null;
}
/** Write the connection's variables, with `prefix` for the names. The secrets are written without a value, as the real API would. */
function putVars(r: BlobRec, c: ConnRec, prefix: string, keyId: string | undefined) {
  const at = nowIso();
  for (const se of targets(c.project_id, c.environments)) {
    const st = touchEnv(se.id);
    st.vars.push({ key: `${prefix}_STORE_ID`, secret: false, value: r.id, updated_at: at });
    if (c.token) st.vars.push({ key: tokenVar(prefix, c.token_kind), secret: true, value: null, updated_at: at });
    if (c.s3) {
      const [ep, id, secret] = s3Vars(prefix) as [string, string, string];
      st.vars.push({ key: ep, secret: false, value: s3Endpoint(r.region), updated_at: at }, { key: id, secret: false, value: keyId ?? "", updated_at: at }, { key: secret, secret: true, value: null, updated_at: at });
    }
  }
}
function dropVars(c: ConnRec, keys = conVars(c)) {
  for (const se of targets(c.project_id, c.environments)) {
    const st = touchEnv(se.id);
    st.vars = st.vars.filter((v) => !keys.includes(v.key));
  }
}
/** Disconnecting takes the variables away and revokes the token and key the connection created. */
const dropConnection = (r: BlobRec, c: ConnRec) => {
  dropVars(c);
  for (const t of r.tokens) if (t.connection_id === c.id) t.status = "revoked";
  for (const k of r.keys) if (k.connection_id === c.id) k.status = "revoked";
  r.connections = r.connections.filter((x) => x.id !== c.id);
};
function connect(r: BlobRec, b: Partial<BlobConnectionInput>): Response | ConnRec {
  if (!b.project_id || !db.projects.some((p) => p.id === b.project_id)) return problem(400, "Pick a project", "That project does not exist.");
  const prefix = b.prefix ?? "BLOB";
  const bad = prefixError(prefix);
  if (bad) return problem(400, "Bad prefix", bad);
  if (b.token_kind !== undefined && b.token_kind !== "read_write" && b.token_kind !== "read_only") return problem(400, "Bad token kind", "A token is read_write or read_only.");
  const all = envsOf(b.project_id);
  const environments = b.environments ?? all;
  if (b.environments && (b.environments.length === 0 || b.environments.some((e) => !all.includes(e)))) return problem(400, "Pick environments", "Choose at least one environment of the project.");
  if (r.connections.some((c) => c.project_id === b.project_id)) return problem(409, "Already connected", `${r.name} is already connected to ${projectName(b.project_id)}.`);
  const c: ConnRec = { id: `cn-${db.blob.next++}`, project_id: b.project_id, prefix, token: b.token !== false, token_kind: b.token_kind ?? "read_write", s3: b.s3 === true, environments };
  if (c.s3) {
    const deny = needs("admin");
    if (deny) return deny;
    if (activeKeys(r).length >= MAX_ACTIVE_KEYS) return problem(409, "Too many keys", `A store may have ${MAX_ACTIVE_KEYS} active access keys. Revoke one first.`);
  }
  const clash = clashOf(c.project_id, environments, conVars(c));
  if (clash) return clash;
  const at = nowIso();
  let keyId: string | undefined;
  if (c.token) r.tokens.push({ id: `tk-${db.blob.next++}`, name: projectName(c.project_id), kind: c.token_kind, value: newTokenValue(r.id, c.token_kind), created_at: at, expires_at: null, last_used_at: null, status: "active", connection_id: c.id });
  if (c.s3) {
    keyId = newKeyId();
    r.keys.push({ id: `ak-${db.blob.next++}`, name: projectName(c.project_id), access_key_id: keyId, secret: rand(40), created_at: at, last_used_at: null, status: "active", connection_id: c.id });
  }
  putVars(r, c, prefix, keyId);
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
  const b = (body ?? {}) as { name?: string; region?: string; access?: string; connect?: Partial<BlobConnectionInput> };
  const name = (b.name ?? "").trim();
  const bad = storeNameError(name);
  if (bad) return problem(400, "Bad name", bad);
  if (!REGIONS.some((r) => r.id === b.region)) return problem(400, "Bad region", "Pick one of the regions offered.");
  if (!ACCESS.some((a) => a.value === b.access)) return problem(400, "Bad access", "Access is private or public.");
  if (db.blob.stores.some((s) => s.name.toLowerCase() === name.toLowerCase())) return problem(409, "Name taken", `A store called ${name} already exists.`);
  if (db.blob.stores.length >= limitsNow().blob_stores) return problem(409, "Limit reached", `Your plan allows ${limitsNow().blob_stores} blob store${limitsNow().blob_stores === 1 ? "" : "s"}.`);
  const r: BlobRec = { id: `st-${db.blob.next++}`, name, region: b.region!, access: b.access as BlobRec["access"], created_at: nowIso(), token_rotated_at: null, simple_ops: 0, advanced_ops: 0, transfer_bytes: 0, connections: [], objects: [], keys: [], tokens: [] };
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
  const b = (body ?? {}) as { name?: string; access?: string };
  if (b.name === undefined && b.access === undefined) return problem(400, "Nothing to change", "Send a name, an access, or both.");
  if (b.access !== undefined && !ACCESS.some((a) => a.value === b.access)) return problem(400, "Bad access", "Access is private or public.");
  if (b.name !== undefined) {
    const name = String(b.name).trim();
    const bad = storeNameError(name);
    if (bad) return problem(400, "Bad name", bad);
    if (db.blob.stores.some((s) => s.id !== r.id && s.name.toLowerCase() === name.toLowerCase())) return problem(409, "Name taken", `A store called ${name} already exists.`);
    r.name = name;
  }
  if (b.access !== undefined && b.access !== r.access) {
    r.access = b.access as BlobRec["access"];
    audit("blob.access", "store", r.id, { access: r.access });
  }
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
/** New tokens at once. The old ones keep working for `delay_days` (0 to 30). */
route("POST", `${O}/stores/{sid}/rotate`, ({ p, body }) => {
  const deny = needs("admin");
  if (deny) return deny;
  const r = find(p[1]);
  if (!r) return problem(404, "Store not found");
  const days = Number((body as { delay_days?: number } | undefined)?.delay_days ?? 0);
  if (!Number.isInteger(days) || days < 0 || days > 30) return problem(400, "Bad delay", "The old token can stay valid for 0 to 30 days.");
  const at = nowIso();
  const until = days ? new Date(Date.now() + days * 86_400_000).toISOString() : null;
  r.token_rotated_at = at;
  for (const c of r.connections.filter((x) => x.token)) {
    for (const t of r.tokens.filter((x) => x.connection_id === c.id && x.status === "active")) {
      if (days) t.expires_at = until;
      else t.status = "revoked";
    }
    r.tokens.push({ id: `tk-${db.blob.next++}`, name: projectName(c.project_id), kind: c.token_kind, value: newTokenValue(r.id, c.token_kind), created_at: at, expires_at: null, last_used_at: null, status: "active", connection_id: c.id });
    for (const se of targets(c.project_id, c.environments)) {
      const v = touchEnv(se.id).vars.find((x) => x.key === tokenVar(c.prefix, c.token_kind));
      if (v) v.updated_at = at;
    }
  }
  audit("blob.rotate", "store", r.id, { delay_days: days });
  return json({ rotated_at: at, old_token_valid_until: until });
});

// -- connections ---------------------------------------------------------------------------------------------------------------
route("POST", `${O}/stores/{sid}/connections`, ({ p, body }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const r = find(p[1]);
  if (!r) return problem(404, "Store not found");
  const c = connect(r, (body ?? {}) as Partial<BlobConnectionInput>);
  if (c instanceof Response) return c;
  audit("blob.connect", "store", r.id, { project: c.project_id });
  return json(connView(c), 201);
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
  if (prefix === c.prefix) return json(connView(c));
  const old = conVars(c);
  const clash = clashOf(c.project_id, c.environments, conVars(c, prefix), old);
  if (clash) return clash;
  const keyId = r.keys.find((k) => k.connection_id === c.id)?.access_key_id;
  dropVars(c, old);
  putVars(r, c, prefix, keyId);
  c.prefix = prefix;
  return json(connView(c));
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

// -- credentials: S3 access keys and tokens -----------------------------------------------------------------------------------------
/** Secrets are not here: each entry has only the last four characters. */
route("GET", `${O}/stores/{sid}/credentials`, ({ p }) => {
  const r = find(p[1]);
  if (!r) return problem(404, "Store not found");
  return json({ access_keys: r.keys.map((k) => keyView(r, k)), tokens: r.tokens.map((t) => tokenView(r, t)) });
});
route("POST", `${O}/stores/{sid}/access-keys`, ({ p, body }) => {
  const deny = needs("admin");
  if (deny) return deny;
  const r = find(p[1]);
  if (!r) return problem(404, "Store not found");
  const name = String((body as { name?: string } | undefined)?.name ?? "").trim();
  if (!name || name.length > 64) return problem(400, "Bad name", "Give the key a name of up to 64 characters.");
  if (activeKeys(r).length >= MAX_ACTIVE_KEYS) return problem(409, "Too many keys", `A store may have ${MAX_ACTIVE_KEYS} active access keys. Revoke one first.`);
  const k: KeyRec = { id: `ak-${db.blob.next++}`, name, access_key_id: newKeyId(), secret: rand(40), created_at: nowIso(), last_used_at: null, status: "active", connection_id: null };
  r.keys.push(k);
  audit("blob.key.create", "store", r.id, { name });
  return json({ key: keyView(r, k), secret_access_key: k.secret }, 201);
});
route("DELETE", `${O}/stores/{sid}/access-keys/{kid}`, ({ p }) => {
  const deny = needs("admin");
  if (deny) return deny;
  const r = find(p[1]);
  const k = r?.keys.find((x) => x.id === p[2]);
  if (!r || !k) return problem(404, "Access key not found");
  if (k.status === "revoked") return problem(409, "Already revoked", "That key was revoked before.");
  k.status = "revoked";
  audit("blob.key.revoke", "store", r.id, { name: k.name });
  return empty();
});
route("POST", `${O}/stores/{sid}/tokens`, ({ p, body }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const r = find(p[1]);
  if (!r) return problem(404, "Store not found");
  const b = (body ?? {}) as { kind?: string; name?: string; expires_in_days?: number | null };
  if (b.kind !== "read_write" && b.kind !== "read_only") return problem(400, "Bad kind", "A token is read_write or read_only.");
  const days = b.expires_in_days ?? null;
  if (days !== null && (!Number.isInteger(days) || days < 1 || days > 365)) return problem(400, "Bad expiry", "A token lasts 1 to 365 days, or does not expire.");
  const name = (b.name ?? "").trim() || (b.kind === "read_write" ? "Read-write token" : "Read-only token");
  if (name.length > 64) return problem(400, "Bad name", "A name has at most 64 characters.");
  const t: TokenRec = { id: `tk-${db.blob.next++}`, name, kind: b.kind, value: newTokenValue(r.id, b.kind), created_at: nowIso(), expires_at: days ? new Date(Date.now() + days * 86_400_000).toISOString() : null, last_used_at: null, status: "active", connection_id: null };
  r.tokens.push(t);
  audit("blob.token.create", "store", r.id, { name, kind: b.kind });
  return json({ token: tokenView(r, t), value: t.value }, 201);
});
route("DELETE", `${O}/stores/{sid}/tokens/{tid}`, ({ p }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const r = find(p[1]);
  const t = r?.tokens.find((x) => x.id === p[2]);
  if (!r || !t) return problem(404, "Token not found");
  if (t.status === "revoked") return problem(409, "Already revoked", "That token was revoked before.");
  t.status = "revoked";
  audit("blob.token.revoke", "store", r.id, { name: t.name });
  return empty();
});
/** Fresh credentials for a developer's machine, as variables and as a ready-to-paste file. */
route("POST", `${O}/stores/{sid}/env-local`, ({ p, body }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const r = find(p[1]);
  if (!r) return problem(404, "Store not found");
  const b = (body ?? {}) as { prefix?: string; token_kind?: string; s3?: boolean };
  const bad = prefixError(b.prefix ?? "");
  if (bad) return problem(400, "Bad prefix", bad);
  if (b.token_kind !== "read_write" && b.token_kind !== "read_only") return problem(400, "Bad kind", "A token is read_write or read_only.");
  const prefix = b.prefix!;
  const vars: { key: string; value: string; secret: boolean }[] = [{ key: `${prefix}_STORE_ID`, value: r.id, secret: false }];
  if (b.s3) {
    const denyS3 = needs("admin");
    if (denyS3) return denyS3;
    if (activeKeys(r).length >= MAX_ACTIVE_KEYS) return problem(409, "Too many keys", `A store may have ${MAX_ACTIVE_KEYS} active access keys. Revoke one first.`);
  }
  const at = nowIso();
  const t: TokenRec = { id: `tk-${db.blob.next++}`, name: ".env.local", kind: b.token_kind, value: newTokenValue(r.id, b.token_kind), created_at: at, expires_at: null, last_used_at: null, status: "active", connection_id: null };
  r.tokens.push(t);
  vars.push({ key: tokenVar(prefix, b.token_kind), value: t.value, secret: true });
  if (b.s3) {
    const k: KeyRec = { id: `ak-${db.blob.next++}`, name: ".env.local", access_key_id: newKeyId(), secret: rand(40), created_at: at, last_used_at: null, status: "active", connection_id: null };
    r.keys.push(k);
    const [ep, id, secret] = s3Vars(prefix) as [string, string, string];
    vars.push({ key: ep, value: s3Endpoint(r.region), secret: false }, { key: id, value: k.access_key_id, secret: false }, { key: secret, value: k.secret, secret: true });
  }
  audit("blob.env_local", "store", r.id, { kind: b.token_kind, s3: !!b.s3 });
  return json({ vars, content: vars.map((v) => `${v.key}=${v.value}`).join("\n") + "\n" }, 201);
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
route("PUT", `${O}/stores/{sid}/blobs`, ({ p, q, body }) => {
  const deny = needs("developer");
  if (deny) return deny;
  const r = find(p[1]);
  if (!r) return problem(404, "Store not found");
  // Two forms, as the control plane: the file itself (named by ?pathname=, typed by ?content_type=), or its description as JSON.
  const b = (body instanceof Blob
    ? { pathname: q.get("pathname") ?? "", size: body.size, content_type: q.get("content_type") || body.type || undefined }
    : (body ?? {})) as { pathname?: string; size?: number; content_type?: string };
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
