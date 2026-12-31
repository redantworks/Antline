// Pure board layout logic (PRD 8.1). Columns are a view over the fixed statuses.
import type { Column, Item, Status } from "@/lib/types";

export interface ColumnDraft {
  id?: number;
  name: string;
  statuses: Status[];
}

export const STATUS_NAMES: Record<Status, string> = {
  todo: "Todo",
  in_progress: "In Progress",
  review: "Review",
  needs_human: "Needs You",
  done: "Done",
};

export const PRESETS: Record<"Full" | "Simple", ColumnDraft[]> = {
  Full: (Object.keys(STATUS_NAMES) as Status[]).map((s) => ({
    name: STATUS_NAMES[s],
    statuses: [s],
  })),
  Simple: [
    { name: "Tasks", statuses: ["todo"] },
    { name: "Progress", statuses: ["in_progress", "review", "needs_human"] },
    { name: "Done", statuses: ["done"] },
  ],
};

type Card = Pick<Item, "status" | "manual_column_id">;

export function columnFor(item: Card, columns: Column[]): Column | undefined {
  const manual =
    item.status === "todo"
      ? columns.find((c) => c.id === item.manual_column_id)
      : undefined;
  return manual ?? columns.find((c) => c.statuses.includes(item.status));
}

/**
 * The manual_column_id to save when a card is dropped on `target`, or
 * undefined when the drop is not allowed. Only todo cards can be moved.
 */
export function dropTarget(
  item: Card,
  target: Column,
  columns: Column[],
): number | null | undefined {
  if (item.status !== "todo" || columnFor(item, columns)?.id === target.id) return undefined;
  if (target.statuses.length === 0) return target.id;
  return target.statuses.includes("todo") ? null : undefined;
}

export function statusBadge(item: Pick<Item, "status" | "actions">): {
  text: string;
  waiting: boolean;
} {
  // A failed card can still be approved, but approval is not what it waits for.
  if (item.status === "needs_human") return { text: "Needs you", waiting: true };
  if (item.actions.includes("approve")) return { text: "Waiting for your approval", waiting: true };
  if (item.status === "review") return { text: "Waiting for review", waiting: false };
  return { text: STATUS_NAMES[item.status], waiting: false };
}

/** The status badge of a board card, or null when its column already says it. */
export function cardBadge(
  item: Pick<Item, "status" | "actions">,
  column: Pick<Column, "statuses">,
): ReturnType<typeof statusBadge> | null {
  const saysIt = column.statuses.length === 1 && column.statuses[0] === item.status;
  return saysIt && item.status !== "review" ? null : statusBadge(item);
}

/** A failed card is retried first, even when it could also be approved. */
export function primaryAction(actions: Item["actions"]): Item["actions"][number] | undefined {
  return (["retry", "process", "approve"] as const).find((a) => actions.includes(a));
}

export const DONE_LIMIT = 10;

/** A column of finished cards only grows, so it shows the latest ones. */
export function visibleCards<T extends Pick<Item, "updated_at">>(
  cards: T[],
  column: Pick<Column, "statuses">,
  showAll: boolean,
): T[] {
  if (column.statuses.length !== 1 || column.statuses[0] !== "done") return cards;
  const latest = [...cards].sort((a, b) => b.updated_at.localeCompare(a.updated_at));
  return showAll ? latest : latest.slice(0, DONE_LIMIT);
}

/** Why nothing is happening on a card that is not an error. */
export function cardNote(item: Pick<Item, "status" | "reason" | "blocked">): string {
  if (item.blocked) return `Not starting: ${item.blocked}`;
  // In progress, a reason is what Antline is doing, such as resolving conflicts.
  return item.status === "todo" || item.status === "in_progress" ? item.reason : "";
}

/** A done card also has a reason ("merged"), which is not an error. */
export function reasonIsError(item: Pick<Item, "status" | "reason">): boolean {
  return item.status === "needs_human" && !!item.reason;
}

export function assignStatus(
  columns: ColumnDraft[],
  status: Status,
  index: number,
): ColumnDraft[] {
  return columns.map((c, i) => {
    const others = c.statuses.filter((s) => s !== status);
    return { ...c, statuses: i === index ? [...others, status] : others };
  });
}

/** Removes a column; its statuses move to `target` so no card disappears. */
export function removeColumn(
  columns: ColumnDraft[],
  index: number,
  target: number | null,
): ColumnDraft[] {
  const removed = columns[index];
  if (!removed || columns.length <= 1) return columns;
  if (removed.statuses.length > 0) {
    if (target === null || target === index || !columns[target]) return columns;
  }
  return columns
    .map((c, i) =>
      i === target ? { ...c, statuses: [...c.statuses, ...removed.statuses] } : c,
    )
    .filter((_, i) => i !== index);
}

export function moveColumn(columns: ColumnDraft[], index: number, by: -1 | 1): ColumnDraft[] {
  const next = [...columns];
  const a = next[index];
  const b = next[index + by];
  if (!a || !b) return columns;
  next[index] = b;
  next[index + by] = a;
  return next;
}

/** Card search: every word must be in the title; "12" or "#12" also matches the issue or PR number. */
export function matchesCard(
  item: Pick<Item, "title" | "number" | "pr_number">,
  query: string,
): boolean {
  const q = query.trim().toLowerCase();
  if (!q) return true;
  const numbers = [item.number, item.pr_number].filter((n) => n > 0);
  if (/^#?\d+$/.test(q) && numbers.includes(Number(q.replace("#", "")))) return true;
  const title = item.title.toLowerCase();
  return q.split(/\s+/).every((word) => title.includes(word));
}

export const STATUS_TONE = {
  todo: "todo",
  in_progress: "progress",
  review: "review",
  needs_human: "needs",
  done: "done",
} as const satisfies Record<Status, string>;

/** Literal class names, so that Tailwind finds them. */
export const TONE_CLASSES = {
  todo: { soft: "bg-todo-soft", dot: "bg-todo" },
  progress: { soft: "bg-progress-soft", dot: "bg-progress" },
  review: { soft: "bg-review-soft", dot: "bg-review" },
  needs: { soft: "bg-needs-soft", dot: "bg-needs" },
  done: { soft: "bg-done-soft", dot: "bg-done" },
} as const;
