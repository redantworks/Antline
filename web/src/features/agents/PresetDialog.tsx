import { useState } from "react";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Choice, ErrorAlert, Field } from "@/components/common";
import { createAgent } from "@/features/agents/api";
import { ModelField, NoReadyCli } from "@/features/agents/ModelField";
import { cliOptions, defaultCli } from "@/features/agents/model";
import { PRESETS } from "@/features/agents/team";
import { label } from "@/lib/format";
import { useAction } from "@/lib/hooks";
import type { CLI, CLIName } from "@/lib/types";

export function PresetDialog(props: {
  preset: keyof typeof PRESETS;
  projectId: number;
  clis: CLI[];
  onClose: () => void;
  onCreated: () => Promise<unknown>;
}) {
  const [members, setMembers] = useState(() =>
    PRESETS[props.preset].map((m) => ({ ...m, cli: defaultCli(props.clis, m.roles), model: "" })),
  );
  const action = useAction();
  const missingCli = members.some((m) => !m.cli);
  const set = (index: number, patch: { cli?: CLIName; model?: string }) =>
    setMembers((all) => all.map((m, i) => (i === index ? { ...m, ...patch } : m)));

  return (
    <Dialog open onOpenChange={(open) => !open && props.onClose()}>
      <DialogContent className="flex max-h-dvh flex-col gap-0 overflow-hidden p-0">
        <DialogHeader className="shrink-0 border-b p-4 pr-12 text-left sm:px-6 sm:pr-12">
          <DialogTitle>{props.preset} preset</DialogTitle>
          <DialogDescription>Pick a CLI and model for each agent.</DialogDescription>
        </DialogHeader>
        <ScrollArea className="min-h-0 flex-1">
          <div className="p-4 [overflow-wrap:anywhere] sm:p-6">
            <form
              className="flex flex-col gap-4"
              onSubmit={(e) => {
                e.preventDefault();
                void action.run(async () => {
                  try {
                    for (const m of members) {
                      await createAgent(props.projectId, {
                        ...m,
                        instructions: "",
                        concurrency: 1,
                        enabled: true,
                      });
                      // A retry after a failure must not create this one again.
                      setMembers((all) => all.filter((x) => x.name !== m.name));
                    }
                  } finally {
                    await props.onCreated();
                  }
                  props.onClose();
                });
              }}
            >
              <ErrorAlert error={action.error} />
              {missingCli && <NoReadyCli />}
              {members.map((m, i) => (
                <div key={m.name} className="flex flex-col gap-2">
                  <p className="text-sm font-medium">{m.name}</p>
                  <p className="text-xs text-muted-foreground">{m.roles.map(label).join(", ")}</p>
                  <div className="grid grid-cols-2 gap-2">
                    <Field label="CLI">
                      {(id) => (
                        <Choice id={id} value={m.cli} onChange={(cli) => set(i, { cli, model: "" })}
                          options={cliOptions(props.clis, m.cli, m.roles)} />
                      )}
                    </Field>
                    <Field label="Model">
                      {(id) => (
                        <ModelField id={id} cli={m.cli} clis={props.clis} value={m.model}
                          onChange={(model) => set(i, { model })} />
                      )}
                    </Field>
                  </div>
                </div>
              ))}
              <DialogFooter>
                <Button type="submit" disabled={action.busy || missingCli}>
                  Create agents
                </Button>
              </DialogFooter>
            </form>
          </div>
        </ScrollArea>
      </DialogContent>
    </Dialog>
  );
}
