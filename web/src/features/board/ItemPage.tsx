import { useState } from "react";
import { Link, useParams } from "react-router-dom";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Choice, ErrorAlert, Field, Loading, PageHeader } from "@/components/common";
import { listAgents } from "@/features/agents/api";
import { DiffView } from "@/features/board/DiffView";
import { ItemActions } from "@/features/board/ItemActions";
import { GitHubLinks, ItemBadges } from "@/features/board/ItemCard";
import { RunLog } from "@/features/board/RunLog";
import { CheckList, ReviewList } from "@/features/board/Results";
import { getItem, patchItem } from "@/features/board/api";
import { useItemStream } from "@/features/board/live";
import { listColumns } from "@/features/projects/api";
import { cliModel, label, money, time } from "@/lib/format";
import { reasonIsError } from "@/features/board/columns";
import { useAction, useLoad } from "@/lib/hooks";
import type { ItemDetail, Run } from "@/lib/types";

export function ItemPage() {
  const id = Number(useParams().id);
  if (!Number.isInteger(id) || id <= 0) return <ErrorAlert error="Card not found" />;
  return <Detail key={id} id={id} />;
}

function Detail({ id }: { id: number }) {
  const detail = useLoad(`item:${id}`, () => getItem(id));
  const reload = () => void detail.reload();
  const streamError = useItemStream((i) => i.id === id && reload(), reload);
  const [picked, setPicked] = useState<number | null>(null);

  if (!detail.data) return <Loading error={detail.error} />;
  const item = detail.data;
  const runs = item.tasks
    .flatMap((task) => task.runs.map((run) => ({ task, run })))
    .sort((a, b) => a.run.id - b.run.id);
  const latest = runs.at(-1);
  const selected = runs.find((r) => r.run.id === picked) ?? latest;
  const plan = runs.findLast((r) => r.run.plan)?.run.plan;
  const checks = runs.findLast((r) => r.run.checks.length > 0)?.run.checks ?? [];
  const reviews = runs.filter((r) => r.run.verdict);

  return (
    <div className="flex flex-col gap-6">
      <div>
        <Button asChild variant="link" size="sm" className="px-0">
          <Link to={`/board?project=${item.project_id}`}>Back to board</Link>
        </Button>
        <PageHeader title={item.title || "(no title)"} description={`By ${item.author}`}>
          <GitHubLinks item={item} />
        </PageHeader>
      </div>
      <ErrorAlert error={detail.error ?? streamError} />
      <div className="flex flex-wrap items-center gap-3 text-sm">
        <ItemBadges item={item} />
        {item.fork && <Badge variant="outline">Fork: diff reading only</Badge>}
        <span className="text-muted-foreground">
          {item.agent?.name ?? "No agent"} · {money(item.cost_usd)}
          {item.branch && ` · ${item.branch}`} · updated {time(item.updated_at)}
        </span>
      </div>
      {reasonIsError(item) ? (
        <ErrorAlert error={item.reason} />
      ) : (
        item.reason && <p className="text-sm text-muted-foreground">{item.reason}</p>
      )}
      {item.blocked && <p className="text-sm text-muted-foreground">Not starting: {item.blocked}</p>}
      {!item.diff_complete && item.pr_number > 0 && item.status !== "done" && (
        <p className="text-sm text-destructive">
          The diff below is incomplete, so approval is disabled here. Review and merge on GitHub.
        </p>
      )}
      <ItemActions item={item} headSha={item.head_sha} onChange={reload} />
      {item.status !== "done" && <Placement item={item} onChange={reload} />}
      {item.reply_draft && <ReplyDraft text={item.reply_draft} />}

      <Tabs defaultValue="plan">
        <TabsList className="h-auto max-w-full justify-start overflow-x-auto">
          <TabsTrigger value="plan">Plan and tasks</TabsTrigger>
          <TabsTrigger value="log">Live log</TabsTrigger>
          <TabsTrigger value="diff">Diff</TabsTrigger>
          <TabsTrigger value="verification">Verification</TabsTrigger>
          <TabsTrigger value="review">Review</TabsTrigger>
        </TabsList>

        <TabsContent value="plan" className="flex flex-col gap-4">
          <Card>
            <CardHeader>
              <CardTitle>Description</CardTitle>
            </CardHeader>
            <CardContent>
              <p className="whitespace-pre-wrap break-words text-sm">{item.body || "No description."}</p>
            </CardContent>
          </Card>
          <Card>
            <CardHeader>
              <CardTitle>Orchestrator plan</CardTitle>
            </CardHeader>
            <CardContent className="flex flex-col gap-3 text-sm">
              {!plan ? (
                <p className="text-muted-foreground">No plan yet.</p>
              ) : (
                <>
                  <div>
                    <Badge variant="outline">{label(plan.classification)}</Badge> {plan.summary}
                  </div>
                  <ol className="flex list-decimal flex-col gap-2 pl-5">
                    {plan.tasks.map((t, i) => (
                      <li key={i}>
                        <p className="font-medium">{t.title}</p>
                        <p className="whitespace-pre-wrap text-muted-foreground">{t.instructions}</p>
                      </li>
                    ))}
                  </ol>
                </>
              )}
            </CardContent>
          </Card>
          <Card>
            <CardHeader>
              <CardTitle>Tasks</CardTitle>
            </CardHeader>
            <CardContent className="flex flex-col gap-3 text-sm">
              {item.tasks.length === 0 && <p className="text-muted-foreground">No tasks yet.</p>}
              {item.tasks.map((t) => (
                <div key={t.id} className="flex flex-col gap-1">
                  <div>
                    <Badge variant={t.state === "failed" ? "needs" : t.state === "succeeded" ? "done" : "secondary"}>
                      {label(t.state)}
                    </Badge>{" "}
                    {label(t.kind)}: {t.title || "—"}
                    {t.attempt > 1 && ` (attempt ${t.attempt})`}
                  </div>
                  {t.runs.map((r) => (
                    <RunLine key={r.id} run={r} />
                  ))}
                </div>
              ))}
            </CardContent>
          </Card>
        </TabsContent>

        <TabsContent value="log" className="flex flex-col gap-3">
          {!selected ? (
            <p className="text-sm text-muted-foreground">No runs yet.</p>
          ) : (
            <>
              <div className="w-full max-w-md">
                <Choice
                  label="Run"
                  value={String(selected.run.id)}
                  onChange={(v) => setPicked(Number(v))}
                  options={runs.map(({ task, run }) => ({
                    value: String(run.id),
                    label: `Run ${run.id}: ${label(task.kind)} by ${run.agent.name} (${run.state})`,
                  }))}
                />
              </div>
              <RunLog key={selected.run.id} runId={selected.run.id} onEnd={() => {
                if (selected.run.state === "running") reload();
              }} />
            </>
          )}
        </TabsContent>

        <TabsContent value="diff">
          <DiffView diff={item.diff} />
        </TabsContent>

        <TabsContent value="verification" className="flex flex-col gap-3">
          <CheckList checks={checks} />
        </TabsContent>

        <TabsContent value="review" className="flex flex-col gap-3">
          <ReviewList runs={reviews.map((r) => r.run)} />
        </TabsContent>
      </Tabs>
    </div>
  );
}

function failure(run: Run) {
  if (run.state !== "failed") return "";
  if (run.exit_code !== 0) return ` (exit ${run.exit_code})`;
  return run.checks.some((c) => c.exit_code !== 0) ? " (verification)" : "";
}

function RunLine({ run }: { run: Run }) {
  return (
    <p className="text-xs text-muted-foreground">
      Run {run.id}: {run.agent.name} ({cliModel(run.agent.cli, run.agent.model)}) · {run.state}
      {failure(run)} · {run.tokens_in} in,{" "}
      {run.tokens_out} out · {money(run.cost_usd)} · {time(run.created_at)}
    </p>
  );
}

/** Change agent, and the keyboard alternative to dragging a todo card. */
function Placement({ item, onChange }: { item: ItemDetail; onChange: () => void }) {
  const agents = useLoad(`agents:${item.project_id}`, () => listAgents(item.project_id));
  const columns = useLoad(`columns:${item.project_id}`, () => listColumns(item.project_id));
  const action = useAction();
  const save = (body: Parameters<typeof patchItem>[1]) =>
    void action.run(async () => {
      await patchItem(item.id, body);
      onChange();
    });
  const manual = (columns.data ?? []).filter((c) => c.statuses.length === 0);

  return (
    <div className="flex flex-col gap-2">
      <ErrorAlert error={action.error ?? agents.error ?? columns.error} />
      <div className="flex flex-wrap gap-4">
        <div className="w-full sm:w-64">
          <Field label="Agent">
            {(fieldId) => (
              <Choice
                id={fieldId}
                placeholder="Automatic"
                value={item.agent ? String(item.agent.id) : ""}
                disabled={action.busy}
                onChange={(v) => save({ agent_id: Number(v) })}
                options={(agents.data ?? [])
                  .filter((a) => a.enabled)
                  .map((a) => ({ value: String(a.id), label: a.name }))}
              />
            )}
          </Field>
        </div>
        {item.status === "todo" && manual.length > 0 && (
          <div className="w-full sm:w-64">
            <Field label="Column">
              {(fieldId) => (
                <Choice
                  id={fieldId}
                  value={String(manual.find((c) => c.id === item.manual_column_id)?.id ?? "todo")}
                  disabled={action.busy}
                  onChange={(v) => save({ manual_column_id: v === "todo" ? null : Number(v) })}
                  options={[
                    { value: "todo", label: "Todo" },
                    ...manual.map((c) => ({ value: String(c.id), label: c.name })),
                  ]}
                />
              )}
            </Field>
          </div>
        )}
      </div>
    </div>
  );
}

function ReplyDraft({ text }: { text: string }) {
  const action = useAction();
  return (
    <Card>
      <CardHeader>
        <CardTitle>Draft reply</CardTitle>
      </CardHeader>
      <CardContent className="flex flex-col items-start gap-3">
        <ErrorAlert error={action.error} />
        <p className="whitespace-pre-wrap text-sm">{text}</p>
        <Button variant="outline" size="sm"
          onClick={() => void action.run(() => navigator.clipboard.writeText(text))}>
          Copy
        </Button>
      </CardContent>
    </Card>
  );
}
