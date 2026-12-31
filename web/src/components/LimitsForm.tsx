import { useState } from "react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { ErrorAlert, Field } from "@/components/common";
import { useAction } from "@/lib/hooks";

export interface Limits {
  daily_task_limit: number;
  daily_budget_usd: number;
}

export function LimitsForm(props: { value: Limits; onSave: (v: Limits) => Promise<unknown> }) {
  const [tasks, setTasks] = useState(String(props.value.daily_task_limit));
  const [budget, setBudget] = useState(String(props.value.daily_budget_usd));
  const [saved, setSaved] = useState(false);
  const action = useAction();

  return (
    <form
      className="flex flex-col gap-3"
      onSubmit={(e) => {
        e.preventDefault();
        void action.run(async () => {
          await props.onSave({
            daily_task_limit: Number(tasks),
            daily_budget_usd: Number(budget),
          });
          setSaved(true);
        });
      }}
      onChange={() => setSaved(false)}
    >
      <ErrorAlert error={action.error} />
      <div className="grid gap-3 md:grid-cols-2">
        <Field label="Daily task limit" hint="0 means no limit.">
          {(id) => (
            <Input id={id} type="number" min={0} step={1} required value={tasks}
              onChange={(e) => setTasks(e.target.value)} />
          )}
        </Field>
        <Field label="Daily budget (USD)" hint="0 means no limit.">
          {(id) => (
            <Input id={id} type="number" min={0} step="0.01" required value={budget}
              onChange={(e) => setBudget(e.target.value)} />
          )}
        </Field>
      </div>
      <p className="text-xs text-muted-foreground">
        Cost is not reported by some CLIs: their runs do not count toward the budget, only toward the
        task limit and time limits.
      </p>
      <div className="flex items-center gap-3">
        <Button type="submit" disabled={action.busy}>
          Save limits
        </Button>
        {saved && <span className="text-sm text-muted-foreground">Saved</span>}
      </div>
    </form>
  );
}
