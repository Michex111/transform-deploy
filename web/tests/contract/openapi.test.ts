import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { load } from "js-yaml";
import { mockRoutes } from "@/api/mock/router";
import "@/api/mock";

/**
 * The API contract: `control-plane/api/openapi.yaml` is the source of truth for every request the dashboard makes, and
 * the control plane serves every operation in it (its own tests hold it to that and to each operation's role). The mock
 * backend stands in for the control plane in development and tests, so the two must agree: every route the mock serves
 * is an operation of the spec, and every operation is served, with the role it needs declared.
 */
const METHODS = ["get", "post", "put", "patch", "delete"] as const;
type Schema = Record<string, unknown>;
interface Operation {
  operationId?: string;
  summary?: string;
  tags?: string[];
  parameters?: ({ $ref?: string; name?: string; in?: string })[];
  responses?: Record<string, unknown>;
  requestBody?: unknown;
  "x-status"?: string;
  "x-min-role"?: string;
}
interface Spec {
  paths: Record<string, Record<string, Operation> & { parameters?: Operation["parameters"] }>;
  components: { schemas: Record<string, Schema>; parameters: Record<string, { name: string }>; responses: Record<string, unknown> };
  tags: { name: string }[];
}
const spec = load(readFileSync(resolve(process.cwd(), "../control-plane/api/openapi.yaml"), "utf8")) as Spec;
const norm = (p: string) => p.replace(/\{[^}]+\}/g, "{}");
const ops = Object.entries(spec.paths).flatMap(([path, item]) => METHODS.filter((m) => item[m]).map((m) => ({ method: m.toUpperCase(), path, item, op: item[m] as Operation })));
const key = (m: string, p: string) => `${m} ${norm(p)}`;
const specKeys = new Set(ops.map((o) => key(o.method, o.path)));
const mockKeys = new Set(mockRoutes().map((r) => key(r.method, r.pattern)));

describe("openapi.yaml", () => {
  it("has every route the mock backend serves", () => {
    expect([...mockKeys].filter((k) => !specKeys.has(k)).sort()).toEqual([]);
  });

  it("marks nothing as planned: the control plane serves every operation", () => {
    expect(ops.filter((o) => o.op["x-status"] !== undefined || o.op.tags?.includes("planned")).map((o) => o.op.operationId)).toEqual([]);
    expect(spec.tags.map((t) => t.name)).not.toContain("planned");
  });

  it("gives each operation a unique camelCase id, a summary, a tag, and an error response", () => {
    const ids = ops.map((o) => o.op.operationId);
    expect(ids.filter((id) => !id || !/^[a-z][A-Za-z0-9]*$/.test(id))).toEqual([]);
    expect(ids.filter((id, i) => ids.indexOf(id) !== i)).toEqual([]);
    expect(ops.filter((o) => !o.op.summary).map((o) => o.op.operationId)).toEqual([]);
    expect(ops.filter((o) => !o.op.tags?.length).map((o) => o.op.operationId)).toEqual([]);
    expect(ops.filter((o) => !o.op.responses?.default).map((o) => o.op.operationId)).toEqual([]);
  });

  it("declares every tag it uses", () => {
    const declared = new Set(spec.tags.map((t) => t.name));
    expect([...new Set(ops.flatMap((o) => o.op.tags ?? []))].filter((t) => !declared.has(t))).toEqual([]);
  });

  it("names the role every operation needs", () => {
    const orgRoles = new Set(["viewer", "developer", "admin", "owner", "platform_admin"]);
    const outside = new Set(["user", "platform_admin"]);
    const open = new Set(["public"]); // signing in needs no role
    const allowed = (path: string) => (path.startsWith("/api/v1/auth/") ? open : path.startsWith("/api/v1/orgs/{org}") ? orgRoles : outside);
    const wrong = ops.filter((o) => !allowed(o.path).has(o.op["x-min-role"] ?? ""));
    expect(wrong.map((o) => `${o.op.operationId}: ${o.op["x-min-role"] ?? "none"}`)).toEqual([]);
  });

  it("declares every path parameter", () => {
    const missing: string[] = [];
    for (const o of ops) {
      const declared = new Set(
        [...(o.item.parameters ?? []), ...(o.op.parameters ?? [])].map((p) => (p.$ref ? spec.components.parameters[p.$ref.split("/").pop()!]!.name : p.name)),
      );
      for (const [, name] of o.path.matchAll(/\{([^}]+)\}/g)) if (!declared.has(name!)) missing.push(`${o.method} ${o.path} {${name}}`);
    }
    expect(missing).toEqual([]);
  });

  it("resolves every $ref", () => {
    const bad: string[] = [];
    const walk = (v: unknown, at: string) => {
      if (Array.isArray(v)) return v.forEach((x, i) => walk(x, `${at}/${i}`));
      if (!v || typeof v !== "object") return;
      for (const [k, x] of Object.entries(v)) {
        if (k === "$ref" && typeof x === "string") {
          const target = x.replace(/^#\//, "").split("/").reduce<unknown>((n, part) => (n as Record<string, unknown> | undefined)?.[part], spec);
          if (target === undefined) bad.push(`${at} → ${x}`);
        } else walk(x, `${at}/${k}`);
      }
    };
    walk(spec, "");
    expect(bad).toEqual([]);
  });
});
