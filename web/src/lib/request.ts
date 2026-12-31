import { api, ApiError } from "@/lib/api";
import type { Schema } from "@/lib/schema";

export const API = `${import.meta.env?.VITE_API_URL ?? ""}/api/v1`;

const TIMEOUT_MS = 30_000;
const GET_ATTEMPTS = 3;

interface Options {
  method?: "POST" | "PUT" | "PATCH" | "DELETE";
  body?: unknown;
  timeoutMs?: number;
}

// Only GETs are retried: repeating a write could apply it twice.
function retryable(err: unknown): boolean {
  return err instanceof ApiError ? err.status >= 502 : true;
}

async function send(path: string, o: Options): Promise<unknown> {
  const attempts = o.method ? 1 : GET_ATTEMPTS;
  for (let attempt = 1; ; attempt++) {
    try {
      return await api<unknown>(`/api/v1${path}`, {
        method: o.method ?? "GET",
        signal: AbortSignal.timeout(o.timeoutMs ?? TIMEOUT_MS),
        ...(o.body === undefined ? {} : { body: JSON.stringify(o.body) }),
      });
    } catch (err) {
      if (attempt >= attempts || !retryable(err)) throw err;
      await new Promise((r) => setTimeout(r, 300 * 2 ** (attempt - 1)));
    }
  }
}

/** Calls the API and validates the response data. */
export async function request<T>(schema: Schema<T>, path: string, o: Options = {}): Promise<T> {
  return schema(await send(path, o), "");
}

/** For endpoints that answer 204. */
export async function command(path: string, o: Options): Promise<void> {
  await send(path, o);
}
