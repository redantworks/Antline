import { describe, expect, test } from "bun:test";
import {
  PRESETS,
  assignStatus,
  cardNote,
  columnFor,
  dropTarget,
  moveColumn,
  reasonIsError,
  removeColumn,
  statusBadge,
} from "./columns";

const columns = [...PRESETS.Simple, { name: "Later", statuses: [] }].map((c, i) => ({
  ...c,
  id: i + 1,
  position: i,
}));
const [tasks, progress, , later] = columns as [
  (typeof columns)[0],
  (typeof columns)[0],
  (typeof columns)[0],
  (typeof columns)[0],
];

describe("Simple preset", () => {
  test("Given a card in review, then it shows in Progress as waiting for review", () => {
    expect(columnFor({ status: "review", manual_column_id: null }, columns)?.name).toBe("Progress");
    // What the server offers on a harness PR while its reviewer runs.
    const reviewing = statusBadge({ status: "review", actions: ["cancel", "send-back"] });
    expect(reviewing).toEqual({ text: "Waiting for review", waiting: false });
  });

  test("Given an approvable card, then it is marked as waiting for you", () => {
    expect(statusBadge({ status: "review", actions: ["approve"] }).waiting).toBe(true);
    expect(statusBadge({ status: "needs_human", actions: [] }).waiting).toBe(true);
  });
});

describe("manual columns", () => {
  test("Given a todo card placed by hand, then it stays there until it leaves todo", () => {
    expect(columnFor({ status: "todo", manual_column_id: 4 }, columns)?.name).toBe("Later");
    expect(columnFor({ status: "done", manual_column_id: 4 }, columns)?.name).toBe("Done");
  });

  test("Given a deleted manual column, then the card is back in the todo column", () => {
    expect(columnFor({ status: "todo", manual_column_id: 99 }, columns)?.name).toBe("Tasks");
  });

  test("Given a drop, then only todo cards move, between manual and todo columns", () => {
    const todo = { status: "todo" as const, manual_column_id: null };
    expect(dropTarget(todo, later, columns)).toBe(4);
    expect(dropTarget(todo, progress, columns)).toBeUndefined();
    expect(dropTarget(todo, tasks, columns)).toBeUndefined();
    expect(dropTarget({ status: "todo", manual_column_id: 4 }, tasks, columns)).toBeNull();
    expect(dropTarget({ status: "review", manual_column_id: null }, later, columns)).toBeUndefined();
  });
});

describe("editing columns", () => {
  test("Given a column with statuses, when removed without a target, then nothing changes", () => {
    expect(removeColumn(PRESETS.Simple, 1, null)).toEqual(PRESETS.Simple);
    expect(removeColumn(PRESETS.Simple, 1, 1)).toEqual(PRESETS.Simple);
  });

  test("Given a target, when removed, then every status is still mapped once", () => {
    const next = removeColumn(PRESETS.Simple, 1, 0);
    expect(next.map((c) => c.name)).toEqual(["Tasks", "Done"]);
    expect(next.flatMap((c) => c.statuses).sort()).toEqual(
      PRESETS.Simple.flatMap((c) => c.statuses).sort(),
    );
  });

  test("Given one column, then it cannot be removed", () => {
    const one = [{ name: "All", statuses: [] }];
    expect(removeColumn(one, 0, null)).toEqual(one);
  });

  test("Remapping and reordering keep each status once", () => {
    const next = assignStatus(PRESETS.Simple, "review", 2);
    expect(next[1]?.statuses).not.toContain("review");
    expect(next[2]?.statuses).toContain("review");
    expect(moveColumn(next, 0, -1)).toEqual(next);
    expect(moveColumn(next, 0, 1)[1]?.name).toBe("Tasks");
  });
});

test("only a needs_human reason is shown as an error", () => {
  expect(reasonIsError({ status: "needs_human", reason: "checks failed: ci" })).toBe(true);
  expect(reasonIsError({ status: "done", reason: "merged" })).toBe(false);
  expect(reasonIsError({ status: "needs_human", reason: "" })).toBe(false);
});

test("Given queued work that cannot start, then the card says why", () => {
  expect(cardNote({ status: "in_progress", reason: "", blocked: "the claude CLI is not ready" })).toBe(
    "Not starting: the claude CLI is not ready",
  );
  expect(cardNote({ status: "todo", reason: "waiting for a team", blocked: "" })).toBe("waiting for a team");
  expect(cardNote({ status: "done", reason: "merged", blocked: "" })).toBe("");
});
