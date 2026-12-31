import { STATUSES, type Item, type Status } from "@/lib/types";

export interface Day {
  day: string;
  open: number;
  done: number;
}

/**
 * Cards added per local day over the last `days` days (today included), split
 * by their status now. No history of status changes is stored, so none is shown.
 */
export function cardsPerDay(
  items: Pick<Item, "created_at" | "status">[],
  now: Date,
  days: number,
): Day[] {
  const key = (d: Date) => d.toLocaleDateString(undefined, { month: "short", day: "numeric" });
  // Noon, so that a daylight saving change cannot skip or repeat a date.
  const dates = Array.from(
    { length: days },
    (_, i) => new Date(now.getFullYear(), now.getMonth(), now.getDate() - days + 1 + i, 12),
  );
  const out = dates.map((d) => ({ day: key(d), open: 0, done: 0 }));
  const byDay = new Map(out.map((d) => [d.day, d]));
  const first = new Date(now.getFullYear(), now.getMonth(), now.getDate() - days + 1);
  for (const item of items) {
    const created = new Date(item.created_at);
    if (created < first) continue;
    const bucket = byDay.get(key(created));
    if (bucket) bucket[item.status === "done" ? "done" : "open"] += 1;
  }
  return out;
}

export function statusCounts(items: Pick<Item, "status">[]): { status: Status; count: number }[] {
  return STATUSES.map((status) => ({
    status,
    count: items.filter((i) => i.status === status).length,
  }));
}
