import { afterEach, describe, expect, it, vi } from "vitest";
import { api, ApiError, problemToError, query, setCsrfToken } from "../../src/api/client";

function reply(status: number, body?: unknown) {
  // A fresh Response per call: a body can only be read once.
  return vi.fn().mockImplementation(async () => new Response(body === undefined ? null : JSON.stringify(body), { status }));
}

afterEach(() => {
  vi.unstubAllGlobals();
  setCsrfToken(undefined);
});

describe("problem responses", () => {
  it("become errors that carry the server's words and codes", () => {
    const e = problemToError(402, { code: "plan_required", detail: "shell is not part of the Free plan", feature: "shell", required_plan: "starter" });
    expect(e).toBeInstanceOf(ApiError);
    expect(e.isPlanRequired).toBe(true);
    expect(e.message).toBe("shell is not part of the Free plan");
    expect(e.extra).toMatchObject({ feature: "shell", requiredPlan: "starter" });
  });
  it("survive a body that is not a problem", () => {
    expect(problemToError(502, "<html>").message).toContain("502");
    expect(problemToError(500, undefined).code).toBe("error");
    expect(problemToError(401, { code: "unauthenticated" }).isUnauthenticated).toBe(true);
  });
  it("a 402 with another code is not a plan problem", () => {
    expect(problemToError(402, { code: "something_else" }).isPlanRequired).toBe(false);
  });
});

describe("request", () => {
  it("reads JSON and sends cookies", async () => {
    const f = reply(200, { hello: "world" });
    vi.stubGlobal("fetch", f);
    expect(await api.get("/me")).toEqual({ hello: "world" });
    const [url, init] = f.mock.calls[0]!;
    expect(url).toBe("/api/v1/me");
    expect(init.credentials).toBe("same-origin");
    expect(init.headers["X-CSRF-Token"]).toBeUndefined();
  });
  it("sends the CSRF token on unsafe requests and only those", async () => {
    const f = reply(200, {});
    vi.stubGlobal("fetch", f);
    setCsrfToken("tok");
    await api.get("/me");
    await api.post("/orgs", { slug: "a" });
    await api.delete("/session");
    expect(f.mock.calls.map(([, init]) => init.headers["X-CSRF-Token"])).toEqual([undefined, "tok", "tok"]);
    expect(f.mock.calls[1]![1].body).toBe('{"slug":"a"}');
  });
  it("treats 204 as no content", async () => {
    vi.stubGlobal("fetch", reply(204));
    expect(await api.delete("/session")).toBeUndefined();
  });
  it("throws the problem for an error status", async () => {
    vi.stubGlobal("fetch", reply(404, { code: "org_not_found", detail: "no such organization" }));
    await expect(api.get("/orgs/x/plan")).rejects.toMatchObject({ status: 404, code: "org_not_found", message: "no such organization" });
  });
  it("explains a network failure instead of leaking the browser's message", async () => {
    vi.stubGlobal("fetch", vi.fn().mockRejectedValue(new TypeError("Failed to fetch")));
    await expect(api.get("/me")).rejects.toMatchObject({ status: 0, code: "network" });
  });
  it("passes an abort through unchanged so callers can tell it from a failure", async () => {
    vi.stubGlobal("fetch", vi.fn().mockRejectedValue(new DOMException("aborted", "AbortError")));
    await expect(api.get("/me")).rejects.toMatchObject({ name: "AbortError" });
  });
});

describe("query", () => {
  it("leaves out empty values and repeats arrays", () => {
    expect(query({ a: "1", b: undefined, c: "", d: null, e: ["x", "y"], f: 0, g: false })).toBe("?a=1&e=x&e=y&f=0&g=false");
    expect(query({})).toBe("");
  });
  it("escapes what needs it", () => {
    expect(query({ q: "a b&c" })).toBe("?q=a+b%26c");
  });
});
