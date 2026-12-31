import type { Item, Task } from "@/lib/types";

/** "Task 2/4": the task being worked on, or all of them once done. */
export function progressText({ done, total }: NonNullable<Item["progress"]>): string {
  return done < total ? `Task ${done + 1}/${total}` : `Tasks ${done}/${total} done`;
}

export type StepState = "done" | "running" | "queued" | "failed" | "canceled" | "not_started";

/**
 * The state of each planned task, matched as the server does: step i is the
 * implement task i+1 places after the latest plan task.
 */
export function stepStates(tasks: Task[], steps: number): StepState[] {
  const plan = tasks
    .filter((t) => t.kind === "plan" && t.runs.some((r) => r.plan))
    .sort((a, b) => a.id - b.id)
    .at(-1);
  return Array.from({ length: steps }, (_, i) => {
    const task = plan && tasks.find((t) => t.kind === "implement" && t.seq === plan.seq + i + 1);
    if (!task) return "not_started";
    return task.state === "succeeded" ? "done" : task.state;
  });
}
