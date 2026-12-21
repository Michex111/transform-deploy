import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { load } from "js-yaml";
import { mockRoutes } from "@/api/mock/router";
import "@/api/mock";

/**
 * The API contract: `control-plane/api/openapi.yaml` is the source of truth for every request the dashboard makes.
 * The mock backend is what the dashboard runs against today, so the two must agree: a route the mock serves has an
 * operation in the spec, and an operation marked `x-status: planned` is one the mock serves (so nothing is invented
 * on paper only).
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

  it("marks as planned only what the mock backend serves, and tags them so code generation skips them", () => {
    // The marks are the control plane's progress ledger: they shrink as operations are served, so only their consistency is checked.
    const planned = ops.filter((o) => o.op["x-status"] === "planned");
    expect(planned.filter((o) => !mockKeys.has(key(o.method, o.path))).map((o) => `${o.method} ${o.path}`)).toEqual([]);
    expect(planned.filter((o) => !o.op.tags?.includes("planned")).map((o) => o.op.operationId)).toEqual([]);
    expect(ops.filter((o) => o.op.tags?.includes("planned") && o.op["x-status"] !== "planned").map((o) => o.op.operationId)).toEqual([]);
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

  it("names the role a planned operation needs", () => {
    const roles = new Set(["viewer", "developer", "admin", "owner"]);
    expect(ops.filter((o) => o.op["x-status"] === "planned" && !roles.has(o.op["x-min-role"] ?? "")).map((o) => o.op.operationId)).toEqual([]);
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
