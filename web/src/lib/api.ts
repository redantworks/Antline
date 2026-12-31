const BASE = import.meta.env.VITE_API_URL ?? "";

function readCookie(name: string): string | null {
  const found = document.cookie
    .split("; ")
    .find((row) => row.startsWith(name + "="));
  return found ? decodeURIComponent(found.split("=").slice(1).join("=")) : null;
}

let csrfToken: string | null = null;

export function setCsrfToken(tok: string | null) {
  csrfToken = tok;
}

async function ensureCsrfToken(): Promise<string | null> {
  if (csrfToken) return csrfToken;
  const fromCookie = readCookie("csrf_token");
  if (fromCookie) {
    csrfToken = fromCookie;
    return csrfToken;
  }
  try {
    const res = await fetch(`${BASE}/api/v1/auth/csrf`, {
      credentials: "include",
    });
    if (!res.ok) return null;
    const body = (await res.json()) as { data: { csrf_token: string } };
    csrfToken = body.data.csrf_token;
    return csrfToken;
  } catch {
    return null;
  }
}

const UNSAFE = new Set(["POST", "PUT", "PATCH", "DELETE"]);

export class ApiError extends Error {
  status: number;
  constructor(status: number, message: string) {
    super(message);
    this.status = status;
  }
}

export async function api<T>(
  path: string,
  options: RequestInit = {},
): Promise<T> {
  const method = (options.method ?? "GET").toUpperCase();
  const headers = new Headers(options.headers);

  // FormData (uploads) sets its own boundary; do not override it.
  if (
    options.body !== undefined &&
    !(options.body instanceof FormData) &&
    !headers.has("Content-Type")
  ) {
    headers.set("Content-Type", "application/json");
  }
  // CSRF double-submit: the cookie is sent automatically via
  // credentials:include and the token is repeated as a header.
  if (UNSAFE.has(method)) {
    const tok = await ensureCsrfToken();
    if (tok) headers.set("X-CSRF-Token", tok);
  }

  const res = await fetch(`${BASE}${path}`, {
    ...options,
    headers,
    credentials: "include",
  });

  if (res.status === 204) return undefined as T;
  const body = (await res.json().catch(() => null)) as {
    data?: T;
    error?: string;
  } | null;

  if (!res.ok) {
    throw new ApiError(res.status, body?.error ?? `Request failed (${res.status})`);
  }
  return (body?.data ?? body) as T;
}

export function clearCsrfToken() {
  csrfToken = null;
}
