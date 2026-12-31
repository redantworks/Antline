// Minimal runtime validation for API responses (no extra dependency).
export type Schema<T> = (value: unknown, path: string) => T;
export type Infer<S> = S extends Schema<infer T> ? T : never;

function fail(path: string, want: string): never {
  throw new Error(`Invalid API response: ${path || "data"} is not ${want}`);
}

export const str: Schema<string> = (v, p) => (typeof v === "string" ? v : fail(p, "a string"));
export const num: Schema<number> = (v, p) =>
  typeof v === "number" && Number.isFinite(v) ? v : fail(p, "a number");
export const bool: Schema<boolean> = (v, p) => (typeof v === "boolean" ? v : fail(p, "a boolean"));
export const unknown: Schema<unknown> = (v) => v;

export function oneOf<const T extends string>(...values: T[]): Schema<T> {
  return (v, p) =>
    values.includes(v as T) ? (v as T) : fail(p, `one of ${values.join(", ")}`);
}

export function nullable<T>(s: Schema<T>): Schema<T | null> {
  return (v, p) => (v === null || v === undefined ? null : s(v, p));
}

// null is read as empty: Go encodes a nil slice as null.
export function arr<T>(s: Schema<T>): Schema<T[]> {
  return (v, p) => {
    if (v === null) return [];
    if (!Array.isArray(v)) return fail(p, "a list");
    return v.map((x, i) => s(x, `${p}[${i}]`));
  };
}

export function obj<S extends Record<string, Schema<unknown>>>(
  shape: S,
): Schema<{ [K in keyof S]: Infer<S[K]> }> {
  return (v, p) => {
    if (typeof v !== "object" || v === null || Array.isArray(v)) return fail(p, "an object");
    const src = v as Record<string, unknown>;
    const out: Record<string, unknown> = {};
    for (const [key, s] of Object.entries(shape)) {
      out[key] = s(src[key], p ? `${p}.${key}` : key);
    }
    return out as { [K in keyof S]: Infer<S[K]> };
  };
}
