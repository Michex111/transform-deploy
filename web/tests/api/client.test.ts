import { afterEach, describe, expect, it, vi } from "vitest";

// The real client, not the mock control plane the other tests run against.
vi.mock("@/api/mock-flag", () => ({ MOCK: false, MOCK_SESSION_KEY: "mock_session" }));

const { putFile, put, setCsrf } = await import("@/api/client");

describe("the API client", () => {
  afterEach(() => vi.unstubAllGlobals());

  it("sends a file as itself, application/octet-stream, with the CSRF token", async () => {
    const fetch = vi.fn(async () => new Response(JSON.stringify({ pathname: "a.txt" }), { status: 201 }));
    vi.stubGlobal("fetch", fetch);
    setCsrf("csrf-1");
    const file = new File(["hello"], "a.txt", { type: "text/plain" });
    await putFile("/api/v1/orgs/acme/stores/s1/blobs?pathname=a.txt&content_type=text%2Fplain", file);
    const [path, init] = fetch.mock.calls[0] as unknown as [string, RequestInit];
    expect(path).toBe("/api/v1/orgs/acme/stores/s1/blobs?pathname=a.txt&content_type=text%2Fplain");
    expect(init.method).toBe("PUT");
    expect(init.body).toBe(file); // the file object itself: the browser streams it, nothing is read into a string
    expect(init.headers).toMatchObject({ "Content-Type": "application/octet-stream", "X-CSRF-Token": "csrf-1" });
  });

  it("still sends anything else as JSON", async () => {
    const fetch = vi.fn(async () => new Response("{}", { status: 200 }));
    vi.stubGlobal("fetch", fetch);
    await put("/api/v1/x", { a: 1 });
    const [, init] = fetch.mock.calls[0] as unknown as [string, RequestInit];
    expect(init.body).toBe('{"a":1}');
    expect(init.headers).toMatchObject({ "Content-Type": "application/json" });
  });
});
