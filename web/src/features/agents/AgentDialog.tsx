import { useState } from "react";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { Choice, ErrorAlert, Field } from "@/components/common";
import { ModelField, NoReadyCli } from "@/features/agents/ModelField";
import { cliOptions, defaultCli } from "@/features/agents/model";
import { rolesFor } from "@/features/agents/team";
import { label } from "@/lib/format";
import { useAction } from "@/lib/hooks";
import { type AgentInput, type CLI } from "@/lib/types";

export function AgentDialog(props: {
  title: string;
  initial: AgentInput;
  clis: CLI[];
  onClose: () => void;
  onSave: (input: AgentInput) => Promise<unknown>;
}) {
  const [form, setForm] = useState(props.initial);
  const action = useAction();
  const noneReady = !defaultCli(props.clis);
  const set = (patch: Partial<AgentInput>) => setForm((f) => ({ ...f, ...patch }));

  return (
    <Dialog open onOpenChange={(open) => !open && props.onClose()}>
      <DialogContent className="flex max-h-dvh flex-col gap-0 overflow-hidden p-0">
        <DialogHeader className="shrink-0 border-b p-4 pr-12 text-left sm:px-6 sm:pr-12">
          <DialogTitle>{props.title}</DialogTitle>
          <DialogDescription>Changes affect later runs only.</DialogDescription>
        </DialogHeader>
        <ScrollArea className="min-h-0 flex-1">
          <div className="p-4 [overflow-wrap:anywhere] sm:p-6">
            <form
              className="flex flex-col gap-4"
              onSubmit={(e) => {
                e.preventDefault();
                void action.run(async () => {
                  await props.onSave(form);
                  props.onClose();
                });
              }}
            >
              <ErrorAlert error={action.error} />
              <Field label="Name">
                {(id) => (
                  <Input id={id} required value={form.name}
                    onChange={(e) => set({ name: e.target.value })} />
                )}
              </Field>
              {noneReady && <NoReadyCli />}
              <Field label="CLI">
                {(id) => (
                  <Choice
                    id={id}
                    value={form.cli}
                    onChange={(cli) =>
                      set({ cli, model: "", roles: form.roles.filter((r) => rolesFor(cli).includes(r)) })
                    }
                    options={cliOptions(props.clis, form.cli)}
                  />
                )}
              </Field>
              <Field label="Model">
                {(id) => (
                  <ModelField id={id} cli={form.cli} clis={props.clis} value={form.model}
                    onChange={(model) => set({ model })} />
                )}
              </Field>
              <fieldset className="flex flex-col gap-2">
                <legend className="pb-2 text-sm font-medium">Roles</legend>
                {rolesFor(form.cli).map((r) => (
                  <Label key={r} className="flex items-center gap-2 font-normal max-md:min-h-10">
                    <Checkbox
                      checked={form.roles.includes(r)}
                      onCheckedChange={(on) =>
                        set({
                          roles: on === true ? [...form.roles, r] : form.roles.filter((x) => x !== r),
                        })
                      }
                    />
                    {label(r)}
                  </Label>
                ))}
              </fieldset>
              <Field label="Instructions" hint="Added to the prompt.">
                {(id) => (
                  <Textarea id={id} rows={4} value={form.instructions}
                    onChange={(e) => set({ instructions: e.target.value })} />
                )}
              </Field>
              <Field label="Concurrency" hint="Simultaneous tasks.">
                {(id) => (
                  <Input id={id} type="number" min={1} step={1} required value={form.concurrency}
                    onChange={(e) => set({ concurrency: Number(e.target.value) })} />
                )}
              </Field>
              <DialogFooter>
                <Button type="submit" disabled={action.busy || noneReady || !form.cli || form.roles.length === 0}>
                  Save agent
                </Button>
              </DialogFooter>
            </form>
          </div>
        </ScrollArea>
      </DialogContent>
    </Dialog>
  );
}
