import { MOCK } from "./mock-flag";

/** An RFC 9457 problem, as the control plane reports every error. */
export class ApiError extends Error {
  constructor(
    public status: number,
    public title: string,
    public detail?: string,
    /** The server's machine-readable code, e.g. `not_deployed`. */
    public code?: string,
    /** Which request fields the server would not accept, and why. */
    public errors?: { field: string; message: string }[],
  ) {
    super(detail ? `${title}: ${detail}` : title);
  }
}

let csrf: string | undefined;
export const setCsrf = (t: string | undefined) => {
  csrf = t;
};

async function request(method: string, path: string, init?: { body?: unknown; accept?: string }): Promise<Response> {
  if (MOCK) return (await import("./mock")).mockFetch(method, path, init?.body);
  const headers: Record<string, string> = { Accept: init?.accept ?? "application/json" };
  // A file goes as itself (application/octet-stream), streamed by the browser; anything else is JSON.
  const raw = init?.body instanceof Blob;
  if (init?.body !== undefined) headers["Content-Type"] = raw ? "application/octet-stream" : "application/json";
  // Cookie sessions must send the CSRF token on unsafe methods (it comes from GET /api/v1/me).
  if (method !== "GET" && csrf) headers["X-CSRF-Token"] = csrf;
  const res = await fetch(path, {
    method,
    headers,
    credentials: "same-origin",
    body: init?.body === undefined ? undefined : raw ? (init.body as Blob) : JSON.stringify(init.body),
  });
  return res;
}

async function check(res: Response): Promise<Response> {
  if (res.ok) return res;
  let title = res.statusText || "Request failed";
  let detail: string | undefined;
  let code: string | undefined;
  let errors: ApiError["errors"];
  try {
    const p = (await res.json()) as { title?: string; detail?: string; code?: string; errors?: ApiError["errors"] };
    title = p.title ?? title;
    detail = p.detail;
    code = p.code;
    errors = p.errors;
  } catch {
    /* not a problem document */
  }
  throw new ApiError(res.status, title, detail, code, errors);
}

/** Answers that are a state of things rather than a failure: asking again would not change them. */
export const isNotDeployed = (e: unknown) => e instanceof ApiError && e.code === "not_deployed";
export const isNoGitHub = (e: unknown) => e instanceof ApiError && e.code === "github_not_configured";

export async function api<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await check(await request(method, path, { body }));
  // 204 and 202 answers may have no body.
  const text = res.status === 204 ? "" : await res.text();
  return (text ? JSON.parse(text) : undefined) as T;
}

export async function apiText(path: string): Promise<string> {
  const res = await check(await request("GET", path, { accept: "application/x-ndjson" }));
  return res.text();
}

export const get = <T>(path: string) => api<T>("GET", path);

export function qs(params: Record<string, string | number | boolean | undefined>) {
  const u = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) if (v !== undefined && v !== "") u.set(k, String(v));
  const s = u.toString();
  return s ? `?${s}` : "";
}

// Write helpers. A cookie session needs the CSRF token on these (set from GET /api/v1/me), which `request` adds.
export const post = <T>(path: string, body?: unknown) => api<T>("POST", path, body ?? {});
export const put = <T>(path: string, body: unknown) => api<T>("PUT", path, body);
export const patch = <T>(path: string, body: unknown) => api<T>("PATCH", path, body);
export const del = (path: string, body?: unknown) => api<void>("DELETE", path, body);
/** PUT a file as the request body itself (application/octet-stream): its bytes, not a description of it. */
export const putFile = <T>(path: string, file: Blob) => api<T>("PUT", path, file);
