import { describe, expect, test } from "bun:test";
import { progressText, stepStates } from "@/features/board/progress";
import type { Task } from "@/lib/types";

const task = (id: number, kind: Task["kind"], seq: number, state: Task["state"], planned = false) =>
  ({ id, kind, seq, state, runs: planned ? [{ plan: {} }] : [] }) as unknown as Task;

describe("progressText", () => {
  test("names the current task, then the total", () => {
    expect(progressText({ done: 0, total: 4 })).toBe("Task 1/4");
    expect(progressText({ done: 1, total: 4 })).toBe("Task 2/4");
    expect(progressText({ done: 4, total: 4 })).toBe("Tasks 4/4 done");
  });
});

describe("stepStates", () => {
  test("lists every planned task, also those not queued yet", () => {
    const tasks = [
      task(1, "plan", 0, "succeeded", true),
      task(2, "implement", 1, "succeeded"),
      task(3, "implement", 2, "running"),
    ];
    expect(stepStates(tasks, 4)).toEqual(["done", "running", "not_started", "not_started"]);
  });

  test("follows the latest plan", () => {
    const tasks = [
      task(1, "plan", 0, "succeeded", true),
      task(2, "implement", 1, "succeeded"),
      task(3, "plan", 2, "succeeded", true),
      task(4, "implement", 3, "queued"),
    ];
    expect(stepStates(tasks, 2)).toEqual(["queued", "not_started"]);
  });

  test("handles no plan and no steps", () => {
    expect(stepStates([], 2)).toEqual(["not_started", "not_started"]);
    expect(stepStates([], 0)).toEqual([]);
  });
});
