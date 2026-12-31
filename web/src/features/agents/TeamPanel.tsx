import { useState } from "react";
import { Copy, Pencil, Plus, Trash2 } from "lucide-react";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Switch } from "@/components/ui/switch";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Choice, Confirm, ErrorAlert, Loading } from "@/components/common";
import { AgentDialog } from "@/features/agents/AgentDialog";
import { NoReadyCli } from "@/features/agents/ModelField";
import { defaultCli } from "@/features/agents/model";
import { PresetDialog } from "@/features/agents/PresetDialog";
import { createAgent, deleteAgent, listAgents, updateAgent } from "@/features/agents/api";
import { PRESETS, teamWarnings } from "@/features/agents/team";
import { listClis } from "@/features/clis/api";
import { cliModel, label } from "@/lib/format";
import { useAction, useLoad } from "@/lib/hooks";
import type { Agent, AgentInput, Project } from "@/lib/types";

const toInput = ({ id: _id, project_id: _p, ...rest }: Agent): AgentInput => rest;

const BLANK: AgentInput = {
  name: "",
  cli: "",
  model: "",
  roles: [],
  instructions: "",
  concurrency: 1,
  enabled: true,
};

export function TeamPanel(props: {
  projectId: number;
  projects: Project[];
  onChange?: () => void;
}) {
  const { projectId } = props;
  const agents = useLoad(`agents:${projectId}`, () => listAgents(projectId));
  const clis = useLoad("clis", listClis);
  const action = useAction();
  const [editing, setEditing] = useState<{ id: number | null; input: AgentInput } | null>(null);
  const [preset, setPreset] = useState<keyof typeof PRESETS | null>(null);

  if (!agents.data) return <Loading error={agents.error} />;
  const list = agents.data;
  const others = props.projects.filter((p) => p.id !== projectId);

  const refresh = async () => {
    await agents.reload();
    props.onChange?.();
  };
  const mutate = (fn: () => Promise<unknown>) =>
    void action.run(async () => {
      try {
        await fn();
      } finally {
        await refresh();
      }
    });

  return (
    <div className="flex flex-col gap-4">
      <ErrorAlert error={action.error ?? clis.error ?? agents.error} />
      <div className="flex flex-wrap items-center gap-2">
        <Button size="sm" disabled={!clis.data}
          onClick={() => setEditing({ id: null, input: { ...BLANK, cli: defaultCli(clis.data ?? []) } })}>
          <Plus aria-hidden />
          New agent
        </Button>
        {(Object.keys(PRESETS) as (keyof typeof PRESETS)[]).map((name) => (
          <Button key={name} variant="outline" size="sm" disabled={!clis.data} onClick={() => setPreset(name)}>
            Add {name} preset
          </Button>
        ))}
        {others.length > 0 && (
          <div className="w-full sm:w-64">
            <Choice
              label="Copy team from project"
              placeholder="Copy team from…"
              value=""
              disabled={action.busy}
              onChange={(v) =>
                mutate(async () => {
                  for (const a of await listAgents(Number(v))) {
                    await createAgent(projectId, toInput(a));
                  }
                })
              }
              options={others.map((p) => ({ value: String(p.id), label: p.full_name }))}
            />
          </div>
        )}
      </div>
      {teamWarnings(list).map((w) => (
        <Alert key={w}>
          <AlertDescription>{w}</AlertDescription>
        </Alert>
      ))}
      {clis.data && !defaultCli(clis.data) && <NoReadyCli />}
      {list.length === 0 ? (
        <p className="text-sm text-muted-foreground">No agents yet.</p>
      ) : (
        <div className="rounded-xl border bg-card p-2 max-md:border-0 max-md:bg-transparent max-md:p-0">
        <Table className="max-md:block">
          <TableHeader className="max-md:hidden">
            <TableRow>
              <TableHead>Name</TableHead>
              <TableHead>CLI and model</TableHead>
              <TableHead>Roles</TableHead>
              <TableHead>Concurrency</TableHead>
              <TableHead>Enabled</TableHead>
              <TableHead>Actions</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody className="max-md:flex max-md:flex-col max-md:gap-3 max-md:[&_tr:last-child]:border">
            {list.map((a) => (
              <TableRow key={a.id} className="max-md:grid max-md:grid-cols-[minmax(0,1fr)_auto] max-md:items-center max-md:rounded-xl max-md:border max-md:bg-card max-md:p-2">
                <TableCell className="font-medium max-md:break-words">{a.name}</TableCell>
                <TableCell className="whitespace-nowrap max-md:order-1 max-md:col-span-2 max-md:whitespace-normal max-md:break-all max-md:text-muted-foreground">
                  {cliModel(a.cli, a.model)}
                </TableCell>
                <TableCell className="max-md:order-1 max-md:col-span-2">
                  <div className="flex flex-wrap gap-1">
                    {a.roles.map((r) => (
                      <Badge key={r} variant="agent" className="whitespace-nowrap">
                        {label(r)}
                      </Badge>
                    ))}
                  </div>
                </TableCell>
                <TableCell className="max-md:order-1 max-md:col-span-2">
                  <span className="text-muted-foreground md:hidden">Concurrency: </span>
                  {a.concurrency}
                </TableCell>
                <TableCell className="max-md:flex max-md:items-center max-md:gap-2">
                  <span className="text-xs text-muted-foreground md:hidden" aria-hidden>
                    Enabled
                  </span>
                  <Switch
                    aria-label={`Enable ${a.name}`}
                    checked={a.enabled}
                    disabled={action.busy}
                    onCheckedChange={(enabled) => mutate(() => updateAgent(a.id, { enabled }))}
                  />
                </TableCell>
                <TableCell className="max-md:order-2 max-md:col-span-2">
                  <div className="flex gap-1 max-md:justify-end">
                    <Button variant="ghost" size="icon" aria-label={`Edit ${a.name}`}
                      disabled={!clis.data}
                      onClick={() => setEditing({ id: a.id, input: toInput(a) })}>
                      <Pencil aria-hidden />
                    </Button>
                    <Button variant="ghost" size="icon" aria-label={`Duplicate ${a.name}`}
                      disabled={!clis.data}
                      onClick={() =>
                        setEditing({ id: null, input: { ...toInput(a), name: `${a.name} copy` } })
                      }>
                      <Copy aria-hidden />
                    </Button>
                    <Confirm
                      trigger={
                        <Button variant="ghost" size="icon" aria-label={`Delete ${a.name}`}>
                          <Trash2 aria-hidden />
                        </Button>
                      }
                      title={`Delete ${a.name}?`}
                      description="Past runs keep a copy of its configuration."
                      action="Delete agent"
                      onConfirm={() => mutate(() => deleteAgent(a.id))}
                    />
                  </div>
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
        </div>
      )}
      {editing && (
        <AgentDialog
          title={editing.id === null ? "New agent" : "Edit agent"}
          initial={editing.input}
          clis={clis.data ?? []}
          onClose={() => setEditing(null)}
          onSave={async (input) => {
            if (editing.id === null) await createAgent(projectId, input);
            else await updateAgent(editing.id, input);
            await refresh();
          }}
        />
      )}
      {preset && (
        <PresetDialog
          preset={preset}
          projectId={projectId}
          clis={clis.data ?? []}
          onClose={() => setPreset(null)}
          onCreated={refresh}
        />
      )}
    </div>
  );
}
