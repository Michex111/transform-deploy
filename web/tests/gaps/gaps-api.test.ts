import { mockFetch, resetMock, setMockRole } from "@/api/mock";
import { db } from "@/api/mock/data";
import { envError, agentPrompt, canExtendBy, setupPrompt, type Sandbox } from "@/lib/sandbox";
import { decodeFwFilters, encodeFwFilters } from "@/lib/firewall";
import type { Analytics } from "@/lib/analytics";
import type { FwTraffic } from "@/lib/firewall";
import type { Daemon } from "@/lib/drives";

const O = "/api/v1/orgs/acme";
const json = async <T,>(r: Response) => (await r.json()) as T;
const detail = async (r: Response) => (await json<{ detail?: string }>(r)).detail ?? "";

beforeEach(() => {
  localStorage.setItem("mock_session", "1");
  resetMock();
  setMockRole("owner");
});

describe("sandbox environment variables", () => {
  it("a sandbox lists its variables; a secret's value is never returned", async () => {
    const s = await json<Sandbox>(await mockFetch("GET", `${O}/sandboxes/sb-1`));
    expect(s.env).toEqual([{ key: "NODE_ENV", value: "development", secret: false }, { key: "API_TOKEN", secret: true }]);
    expect(JSON.stringify(await json(await mockFetch("GET", `${O}/sandboxes`)))).not.toContain("s3cr3t-value");
    expect((await json<Sandbox>(await mockFetch("GET", `${O}/sandboxes/sb-2`))).env).toEqual([]);
  });

  it("creating one with variables stores them", async () => {
    const r = await mockFetch("POST", `${O}/sandboxes`, { name: "with-env", env: [{ key: "A", value: "1" }, { key: "B", value: "hidden", secret: true }] });
    expect(r.status).toBe(201);
    const s = await json<Sandbox>(r);
    expect(s.env).toEqual([{ key: "A", value: "1", secret: false }, { key: "B", secret: true }]);
    expect(db.sandbox.env[s.id]![1]!.value).toBe("hidden");
  });

  it("PUT replaces the list; a secret sent without a value keeps the one it has; one left out is gone", async () => {
    const r = await mockFetch("PUT", `${O}/sandboxes/sb-1/env`, { env: [{ key: "API_TOKEN", secret: true }, { key: "NEW", value: "x" }] });
    expect(r.status).toBe(200);
    expect((await json<Sandbox>(r)).env.map((v) => v.key)).toEqual(["API_TOKEN", "NEW"]);
    expect(db.sandbox.env["sb-1"]!.find((v) => v.key === "API_TOKEN")!.value).toBe("s3cr3t-value");
    expect(db.sandbox.env["sb-1"]!.some((v) => v.key === "NODE_ENV")).toBe(false);
    await mockFetch("PUT", `${O}/sandboxes/sb-1/env`, { env: [] });
    expect((await json<Sandbox>(await mockFetch("GET", `${O}/sandboxes/sb-1`))).env).toEqual([]);
  });

  it("refuses bad names, duplicates, reserved prefixes, long values and too many", async () => {
    const put = (env: unknown) => mockFetch("PUT", `${O}/sandboxes/sb-1/env`, { env });
    expect(await detail(await put([{ key: "1BAD", value: "x" }]))).toMatch(/not a valid name/);
    expect(await detail(await put([{ key: "A", value: "1" }, { key: "A", value: "2" }]))).toMatch(/twice/);
    expect(await detail(await put([{ key: "TRANSFORM_X", value: "1" }]))).toMatch(/reserved/);
    expect(await detail(await put([{ key: "BIG", value: "x".repeat(4097) }]))).toMatch(/4096/);
    expect(await detail(await put(Array.from({ length: 21 }, (_, i) => ({ key: `K${i}`, value: "1" }))))).toMatch(/At most 20/);
    expect((await mockFetch("PUT", `${O}/sandboxes/sb-1/env`, { nope: 1 })).status).toBe(400);
    expect((await mockFetch("PUT", `${O}/sandboxes/nope/env`, { env: [] })).status).toBe(404);
    expect(db.sandbox.env["sb-1"]).toHaveLength(2); // nothing above changed it
  });

  it("needs a developer", async () => {
    setMockRole("viewer");
    expect((await mockFetch("PUT", `${O}/sandboxes/sb-1/env`, { env: [] })).status).toBe(403);
  });

  it("envError says the same thing everywhere", () => {
    expect(envError([{ key: "OK", value: "1" }])).toBeUndefined();
    expect(envError([{ key: "has space" }])).toMatch(/not a valid name/);
  });
});

describe("extending a sandbox", () => {
  const extend = (minutes: unknown, id = "sb-1") => mockFetch("POST", `${O}/sandboxes/${id}/extend`, { minutes });

  it("moves the end and the timeout forward", async () => {
    const before = await json<Sandbox>(await mockFetch("GET", `${O}/sandboxes/sb-1`));
    const after = await json<Sandbox>(await extend(15));
    expect(Date.parse(after.expires_at) - Date.parse(before.expires_at)).toBe(15 * 60_000);
    expect(after.timeout_min).toBe(before.timeout_min + 15);
    expect(db.audit.some((a) => a.action === "sandbox.extend")).toBe(true);
  });

  it("only 15, 30 or 60 minutes, only while running", async () => {
    expect((await extend(7)).status).toBe(400);
    expect((await extend("x")).status).toBe(400);
    expect((await extend(15, "sb-2")).status).toBe(409); // stopped by its timeout
    expect((await extend(15, "nope")).status).toBe(404);
  });

  it("stops at the plan's longest sandbox", async () => {
    db.planId = "hobby"; // 60 minutes in all; sb-1 has about 48 left
    const r = await extend(15);
    expect(r.status).toBe(409);
    expect(await detail(r)).toMatch(/at most 60 minutes/);
    db.planId = "team";
    expect((await extend(60)).status).toBe(200);
  });

  it("creation respects the plan's longest too", async () => {
    db.planId = "hobby";
    await mockFetch("POST", `${O}/sandboxes/sb-1/stop`); // Hobby runs one at a time
    expect((await mockFetch("POST", `${O}/sandboxes`, { name: "long", timeout_min: 180 })).status).toBe(400);
    expect((await mockFetch("POST", `${O}/sandboxes`, { name: "short", timeout_min: 30 })).status).toBe(201);
  });

  it("needs a developer", async () => {
    setMockRole("viewer");
    expect((await extend(15)).status).toBe(403);
  });

  it("canExtendBy mirrors the server", () => {
    const sb = { status: "running" as const, expires_at: new Date(Date.now() + 48 * 60_000).toISOString() };
    expect(canExtendBy(sb, 60, 15)).toBe(false);
    expect(canExtendBy(sb, 300, 60)).toBe(true);
    expect(canExtendBy({ ...sb, status: "stopped" as never }, 300, 15)).toBe(false);
    expect(canExtendBy(sb, undefined, 60)).toBe(true);
  });
});

describe("prompts for an agent", () => {
  it("names the sandbox, how to reach it, and what is exposed, without any secret value", async () => {
    const s = await json<Sandbox>(await mockFetch("GET", `${O}/sandboxes/sb-1`));
    const text = agentPrompt(s);
    expect(text).toContain("build-check (id sb-1)");
    expect(text).toContain("transform sandbox shell sb-1");
    expect(text).toContain("transform sandbox exec sb-1 -- <command>");
    expect(text).toContain("https://github.com/acme/storefront is already cloned");
    expect(text).toContain("NODE_ENV, API_TOKEN");
    expect(text).toContain("3000 at https://sb-1-3000.sandbox.transform.example");
    expect(text).not.toContain("s3cr3t-value");
  });

  it("the setup prompt teaches creating one", () => {
    expect(setupPrompt("agent")).toContain("transform sandbox create --runtime node22 --repo");
    expect(setupPrompt("agent")).toContain("transform sandbox stop <id>");
  });
});

describe("firewall traffic filter", () => {
  const SE = `${O}/service-envs/se-1/firewall/traffic`;
  const sum = (t: FwTraffic) => Object.values(t.totals).reduce((a, b) => a + b, 0);

  it("narrows the series, the totals and the groups to what matches", async () => {
    const all = await json<FwTraffic>(await mockFetch("GET", `${SE}?group=country`));
    expect(all.groups.length).toBeGreaterThan(1);
    const top = all.groups[0]!;
    const f = await json<FwTraffic>(await mockFetch("GET", `${SE}?group=country&filter=${encodeURIComponent(`country:${top.key}`)}`));
    expect(f.groups.map((g) => g.key)).toEqual([top.key]);
    expect(sum(f)).toBe(top.count);
    expect(sum(f)).toBeLessThan(sum(all));
    expect(f.series.reduce((a, s) => a + s.allowed + s.denied + s.challenged + s.logged + s.rate_limited, 0)).toBe(top.count);
  });

  it("every filter must match, and one with nothing behind it empties the page", async () => {
    const none = await json<FwTraffic>(await mockFetch("GET", `${SE}?group=ip&filter=${encodeURIComponent("country:ZZ")}`));
    expect(sum(none)).toBe(0);
    expect(none.groups).toEqual([]);
    const ip = (await json<FwTraffic>(await mockFetch("GET", `${SE}?group=ip`))).groups[0]!;
    const both = await json<FwTraffic>(await mockFetch("GET", `${SE}?group=ip&filter=${encodeURIComponent(`ip:${ip.key},country:ZZ`)}`));
    expect(sum(both)).toBe(0);
  });

  it("an unknown dimension is ignored, not an error", async () => {
    const all = await json<FwTraffic>(await mockFetch("GET", `${SE}?group=ip`));
    const f = await json<FwTraffic>(await mockFetch("GET", `${SE}?group=ip&filter=${encodeURIComponent("planet:mars")}`));
    expect(sum(f)).toBe(sum(all));
  });

  it("filters round-trip through the URL, values with commas and colons included", () => {
    const fs = [{ dim: "ip" as const, value: "1.2.3.4" }, { dim: "path" as const, value: "/a,b:c" }];
    expect(decodeFwFilters(encodeFwFilters(fs))).toEqual(fs);
    expect(encodeFwFilters([])).toBeUndefined();
    expect(decodeFwFilters("nope:1,ip:5.6.7.8")).toEqual([{ dim: "ip", value: "5.6.7.8" }]);
  });
});

describe("daemons window", () => {
  const list = async (qs = "") => (await json<{ items: Daemon[] }>(await mockFetch("GET", `${O}/projects/p-1/daemons${qs}`))).items;
  const prod = (items: Daemon[]) => items.find((d) => d.service_env_id === "se-1")!;
  const range = (ms: number) => `?from=${Math.floor((Date.now() - ms) / 1000)}&to=${Math.floor(Date.now() / 1000)}`;

  it("counts the restarts inside the window; the default is 12 hours", async () => {
    expect(prod(await list()).restarts).toBe(1);
    expect(prod(await list(range(60 * 60_000))).restarts).toBe(0);
    expect(prod(await list(range(48 * 3_600_000))).restarts).toBe(2);
    expect(prod(await list(range(30 * 86_400_000))).restarts).toBe(3);
  });

  it("refuses a window that ends before it starts", async () => {
    expect((await mockFetch("GET", `${O}/projects/p-1/daemons?from=200&to=100`)).status).toBe(400);
  });
});

describe("analytics UTM parameters", () => {
  const SE2 = `${O}/service-envs/se-2/analytics`;
  const at = Math.floor(Date.now() / 1000);
  const win = `from=${at - 7 * 86400}&to=${at}`;
  const NAMES = { utm_source: ["newsletter", "twitter", "producthunt"], utm_medium: ["email", "social", "referral"], utm_campaign: ["launch", "spring-sale"], utm_term: ["deploy-free", "portfolio-hosting"], utm_content: ["hero-button", "footer-link"] };

  it("lists only visits that carried a parameter, under each UTM dimension", async () => {
    const a = await json<Analytics>(await mockFetch("GET", `${SE2}?${win}`));
    for (const [dim, names] of Object.entries(NAMES)) {
      const rows = a.rows[dim as keyof typeof NAMES];
      expect(rows.length, dim).toBeGreaterThan(0);
      expect(rows.every((r) => names.includes(r.key)), dim).toBe(true);
    }
    const tagged = a.rows.utm_source.reduce((n, r) => n + r.visitors, 0);
    expect(tagged).toBeGreaterThan(0);
    expect(tagged).toBeLessThan(a.totals.visitors * 2); // a quarter of visits, never all
  });

  it("a UTM filter narrows the whole dashboard", async () => {
    const all = await json<Analytics>(await mockFetch("GET", `${SE2}?${win}`));
    const key = all.rows.utm_source[0]!.key;
    const f = await json<Analytics>(await mockFetch("GET", `${SE2}?${win}&filter=utm_source:${key}`));
    expect(f.totals.page_views).toBeGreaterThan(0);
    expect(f.totals.page_views).toBeLessThan(all.totals.page_views);
    expect(f.rows.utm_source.map((r) => r.key)).toEqual([key]);
  });

  it("is deterministic: the same request gives the same numbers", async () => {
    const a = await json<Analytics>(await mockFetch("GET", `${SE2}?${win}`));
    const b = await json<Analytics>(await mockFetch("GET", `${SE2}?${win}`));
    expect(a.rows.utm_campaign).toEqual(b.rows.utm_campaign);
  });
});
