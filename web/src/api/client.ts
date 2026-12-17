/** Failure of an API call, from the server's problem+json (RFC 9457) or from the network. */
export class ApiError extends Error {
  constructor(
    readonly status: number,
    readonly code: string,
    message: string,
    readonly extra: { feature?: string; requiredPlan?: string; fields?: { field: string; message: string }[] } = {},
  ) {
    super(message);
    this.name = "ApiError";
  }

  /** 402: the organization's plan does not include what was asked for. */
  get isPlanRequired(): boolean {
    return this.status === 402 && this.code === "plan_required";
  }

  get isUnauthenticated(): boolean {
    return this.status === 401;
  }
}

interface ProblemBody {
  code?: string;
  title?: string;
  detail?: string;
  feature?: string;
  required_plan?: string;
  errors?: { field: string; message: string }[];
}

export function problemToError(status: number, body: unknown): ApiError {
  const p = (body && typeof body === "object" ? body : {}) as ProblemBody;
  const message = p.detail || p.title || `The server answered ${status}`;
  return new ApiError(status, p.code ?? "error", message, {
    feature: p.feature,
    requiredPlan: p.required_plan,
    fields: p.errors,
  });
}

let csrfToken = "";

/** Cookie sessions must send the token from GET /me on every unsafe request. */
export function setCsrfToken(token: string | undefined) {
  csrfToken = token ?? "";
}

type Method = "GET" | "POST" | "PUT" | "PATCH" | "DELETE";

export async function request<T>(method: Method, path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
  const headers: Record<string, string> = { Accept: "application/json" };
  if (body !== undefined) headers["Content-Type"] = "application/json";
  if (method !== "GET" && csrfToken) headers["X-CSRF-Token"] = csrfToken;

  let res: Response;
  try {
    res = await fetch(`/api/v1${path}`, {
      method,
      headers,
      body: body === undefined ? undefined : JSON.stringify(body),
      credentials: "same-origin",
      signal,
    });
  } catch (e) {
    if (e instanceof DOMException && e.name === "AbortError") throw e;
    throw new ApiError(0, "network", "The server could not be reached. Check your connection and try again.");
  }
  if (res.status === 204) return undefined as T;
  const text = await res.text();
  let data: unknown;
  try {
    data = text ? JSON.parse(text) : undefined;
  } catch {
    data = undefined;
  }
  if (!res.ok) throw problemToError(res.status, data);
  return data as T;
}

export const api = {
  get: <T>(path: string, signal?: AbortSignal) => request<T>("GET", path, undefined, signal),
  post: <T>(path: string, body?: unknown) => request<T>("POST", path, body ?? {}),
  put: <T>(path: string, body: unknown) => request<T>("PUT", path, body),
  patch: <T>(path: string, body: unknown) => request<T>("PATCH", path, body),
  delete: <T>(path: string) => request<T>("DELETE", path),
};

/** Builds a query string from the defined, non-empty values. Arrays repeat the key. */
export function query(params: Record<string, string | number | boolean | string[] | undefined | null>): string {
  const q = new URLSearchParams();
  for (const [k, v] of Object.entries(params)) {
    if (v === undefined || v === null || v === "") continue;
    if (Array.isArray(v)) v.forEach((x) => q.append(k, x));
    else q.set(k, String(v));
  }
  const s = q.toString();
  return s ? `?${s}` : "";
}
