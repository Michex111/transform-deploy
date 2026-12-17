import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { createMemoryHistory, RouterProvider } from "@tanstack/react-router";
import { render } from "@testing-library/react";
import type { ReactNode } from "react";
import { vi } from "vitest";
import { makeRouter } from "../../src/router";

export type Routes = Record<string, { status?: number; body?: unknown } | (() => { status?: number; body?: unknown })>;

/** Stubs fetch with canned answers keyed by "METHOD /path" (query string included when present). */
export function fakeApi(routes: Routes) {
  const calls: string[] = [];
  const f = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = String(input).replace(/^\/api\/v1/, "");
    const key = `${init?.method ?? "GET"} ${url}`;
    calls.push(key);
    const hit = routes[key] ?? routes[key.split("?")[0]!];
    if (!hit) return new Response(JSON.stringify({ code: "route_not_found", detail: `no canned answer for ${key}` }), { status: 404 });
    const r = typeof hit === "function" ? hit() : hit;
    return new Response(r.body === undefined ? null : JSON.stringify(r.body), { status: r.status ?? 200 });
  });
  vi.stubGlobal("fetch", f);
  return { calls, fetch: f };
}

export function client() {
  return new QueryClient({ defaultOptions: { queries: { retry: false } } });
}

export function renderWithClient(ui: ReactNode) {
  return render(<QueryClientProvider client={client()}>{ui}</QueryClientProvider>);
}

export function renderApp(path: string) {
  const router = makeRouter(createMemoryHistory({ initialEntries: [path] }));
  return render(
    <QueryClientProvider client={client()}>
      <RouterProvider router={router} />
    </QueryClientProvider>,
  );
}

/** A stand-in for the browser's EventSource that tests can push events into. */
export class FakeEventSource {
  static instances: FakeEventSource[] = [];
  static CLOSED = 2;
  readyState = 0;
  onopen: (() => void) | null = null;
  onerror: (() => void) | null = null;
  private listeners: Record<string, ((m: MessageEvent<string>) => void)[]> = {};
  closed = false;
  constructor(readonly url: string) {
    FakeEventSource.instances.push(this);
  }
  addEventListener(name: string, fn: (m: MessageEvent<string>) => void) {
    (this.listeners[name] ??= []).push(fn);
  }
  close() {
    this.closed = true;
    this.readyState = 2;
  }
  open() {
    this.readyState = 1;
    this.onopen?.();
  }
  emit(name: string, data: unknown) {
    for (const fn of this.listeners[name] ?? []) fn(new MessageEvent(name, { data: JSON.stringify(data) }));
  }
  static reset() {
    FakeEventSource.instances = [];
  }
}

export const me = (over: Record<string, unknown> = {}) => ({
  status: 200,
  body: {
    user: { id: "u1", username: "alice", display_name: "Alice", email: "alice@example.test" },
    orgs: [{ org: { id: "o1", slug: "acme", name: "Acme", created_at: "2026-01-01T00:00:00Z" }, role: "owner" }],
    auth_method: "session",
    is_platform_admin: false,
    csrf_token: "csrf",
    ...over,
  },
});

export const planState = (id: string, features: { shell: boolean; disk: boolean }) => ({
  status: 200,
  body: {
    plan: { id, name: id[0]!.toUpperCase() + id.slice(1), rank: 10, limits: {} },
    features,
    instance_types: [],
  },
});

export const serviceEnv = {
  status: 200,
  body: {
    id: "se1", service_id: "s1", service_name: "api", service_type: "container", service_status: "active",
    environment_id: "e1", environment_name: "production", env_version: 1,
  },
};
