import type { BlobAccess, BlobObject, TokenKind } from "@/lib/blob";
import type { Sandbox, Snapshot } from "@/lib/sandbox";
import type { EnvState, ServiceEnv } from "../types";

export interface SandboxDb {
  items: Sandbox[];
  snapshots: Snapshot[];
  /** What each sandbox was given: `value` of a secret is kept here and never shown by the API. */
  env: Record<string, { key: string; value: string; secret: boolean }[]>;
  next: number;
}

/** What the mock keeps of a store (the API shows a richer view of it: size, connections with names, limits). */
export interface BlobRec {
  id: string;
  name: string;
  region: string;
  access: BlobAccess;
  created_at: string;
  token_rotated_at: string | null;
  simple_ops: number;
  advanced_ops: number;
  transfer_bytes: number;
  connections: ConnRec[];
  objects: BlobObject[];
  keys: KeyRec[];
  tokens: TokenRec[];
}
export interface ConnRec {
  id: string;
  project_id: string;
  prefix: string;
  token: boolean;
  token_kind: TokenKind;
  s3: boolean;
  environments: string[];
}
export interface KeyRec {
  id: string;
  name: string;
  access_key_id: string;
  secret: string;
  created_at: string;
  last_used_at: string | null;
  status: "active" | "revoked";
  connection_id: string | null;
}
export interface TokenRec {
  id: string;
  name: string;
  kind: TokenKind;
  value: string;
  created_at: string;
  expires_at: string | null;
  last_used_at: string | null;
  status: "active" | "revoked";
  connection_id: string | null;
}
export interface BlobDb {
  stores: BlobRec[];
  next: number;
}

export const blobUrl = (storeId: string, pathname: string) => `https://${storeId}.blob.transform.example/${pathname}`;

/** One public store with a few files, connected to the docs project (so its service shows the two variables). */
export function seedBlob(env: Record<string, EnvState>, serviceEnvs: Record<string, ServiceEnv[]>, ago: (min: number) => string): BlobDb {
  const id = "st-1";
  const obj = (pathname: string, size: number, content_type: string, min: number): BlobObject => ({ pathname, size, content_type, uploaded_at: ago(min), url: blobUrl(id, pathname) });
  const rec: BlobRec = {
    id,
    name: "docs-assets",
    region: "fra1",
    access: "public",
    created_at: ago(60 * 24 * 20),
    token_rotated_at: null,
    simple_ops: 1840,
    advanced_ops: 212,
    transfer_bytes: 38 * 1_000_000,
    connections: [{ id: "cn-1", project_id: "p-2", prefix: "BLOB", token: true, token_kind: "read_write", s3: false, environments: [...new Set((serviceEnvs["p-2"] ?? []).filter((e) => !e.deleted).map((e) => e.environment_name))] }],
    keys: [{ id: "ak-1", name: "ci-uploads", access_key_id: "TKIAQ7M2XQD4LCPV3H6A", secret: "seedseedseedseedseedseedseedseedseedSEED", created_at: ago(60 * 24 * 12), last_used_at: ago(35), status: "active", connection_id: null }],
    tokens: [{ id: "tk-1", name: "docs-site", kind: "read_write", value: "trf_blob_rw_st-1_seedseedseedseedseedseedseed7f3a", created_at: ago(60 * 24 * 20), expires_at: null, last_used_at: ago(4), status: "active", connection_id: "cn-1" }],
    objects: [obj("images/hero.png", 412_000, "image/png", 60 * 24 * 5), obj("images/logo.svg", 4_100, "image/svg+xml", 60 * 24 * 19), obj("downloads/handbook.pdf", 1_800_000, "application/pdf", 60 * 24 * 2), obj("readme.txt", 1_024, "text/plain", 60 * 24 * 20)],
  };
  for (const se of serviceEnvs["p-2"] ?? []) {
    const state = (env[se.id] ??= { version: 0, deployed_version: 0, vars: [] });
    state.vars.push({ key: "BLOB_STORE_ID", secret: false, value: id, updated_at: ago(60 * 24 * 20) }, { key: "BLOB_READ_WRITE_TOKEN", secret: true, value: null, updated_at: ago(60 * 24 * 20) });
    state.version += 1;
    state.deployed_version = state.version;
  }
  return { stores: [rec], next: 2 };
}

/** One running sandbox and a snapshot of an older one, so the pages have something to show. */
export function seedSandboxes(ago: (min: number) => string, ahead: (min: number) => string): SandboxDb {
  const sb = (id: string, name: string, minAgo: number, timeout: number, extra: Partial<Sandbox> = {}): Sandbox => ({
    id, name, runtime: "node22", vcpu: 2, memory_gb: 4, timeout_min: timeout, status: "running", stopped_reason: null, created_at: ago(minAgo), created_by: "Ada Lovelace", env: [], expires_at: ahead(timeout - minAgo),
    stopped_at: null, repo_url: "https://github.com/acme/storefront", ref: "main", snapshot_id: null, ports: [{ port: 3000, url: `https://${id}-3000.sandbox.transform.example` }], ...extra,
  });
  return {
    items: [sb("sb-1", "build-check", 12, 60), sb("sb-2", "agent-run", 60 * 5, 60, { status: "stopped", stopped_reason: "timeout", stopped_at: ago(60 * 4), expires_at: ago(60 * 4), ports: [] })],
    snapshots: [{ id: "sn-1", name: "node-ready", sandbox_id: "sb-2", sandbox_name: "agent-run", size_bytes: 312_000_000, created_at: ago(60 * 4) }],
    env: { "sb-1": [{ key: "NODE_ENV", value: "development", secret: false }, { key: "API_TOKEN", value: "s3cr3t-value", secret: true }] },
    next: 3,
  };
}
