// Pure helpers for the two SSE streams.
import type { Item, LogEvent } from "@/lib/types";

const newer = (a: Item, b: Item) => Date.parse(a.updated_at) > Date.parse(b.updated_at);

export function upsertItem(items: Item[], next: Item): Item[] {
  const old = items.find((i) => i.id === next.id);
  if (old && newer(old, next)) return items;
  // Sent only so that an open board can drop the card.
  if (next.hidden) return items.filter((i) => i.id !== next.id);
  return old ? items.map((i) => (i.id === next.id ? next : i)) : [...items, next];
}

/** The fetched list decides membership; a newer streamed copy of an item wins. */
export function mergeList(current: Item[], fetched: Item[]): Item[] {
  return fetched
    .map((f) => {
      const old = current.find((c) => c.id === f.id);
      return old && newer(old, f) ? old : f;
    })
    .filter((i) => !i.hidden);
}

export const LOG_LIMIT = 2000;

/** Appends in seq order; a replayed event after a reconnect is ignored. */
export function appendLog(log: LogEvent[], next: LogEvent, limit = LOG_LIMIT): LogEvent[] {
  if (next.seq <= (log.at(-1)?.seq ?? 0)) return log;
  return [...log, next].slice(-limit);
}

export function logText({ type, data }: LogEvent): string {
  if (typeof data === "object" && data !== null) {
    const d = data as Record<string, unknown>;
    if (type === "usage") {
      return `${String(d.tokens_in ?? 0)} tokens in, ${String(d.tokens_out ?? 0)} out`;
    }
    if (typeof d.text === "string") return d.text;
  }
  return JSON.stringify(data) ?? "";
}
