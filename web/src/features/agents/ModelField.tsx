import { useState } from "react";
import { Input } from "@/components/ui/input";
import { Choice } from "@/components/common";
import { CUSTOM_CHOICE, DEFAULT_CHOICE, chosenModel, modelChoice } from "@/features/agents/model";
import { supportsRoles } from "@/features/agents/team";
import type { CLI, CLIName, Role } from "@/lib/types";

/** A dropdown of the CLI's models, with a text input for any other name. */
export function ModelField(props: {
  id: string;
  cli: CLIName;
  clis: CLI[];
  value: string;
  onChange: (v: string) => void;
}) {
  // The CLI for which Custom was picked; switching CLI drops it.
  const [customFor, setCustomFor] = useState<CLIName | null>(null);
  const models = props.clis.find((c) => c.name === props.cli)?.models ?? [];
  const choice = modelChoice(props.value, models, customFor === props.cli);
  return (
    <>
      <Choice
        id={props.id}
        value={choice}
        onChange={(v) => {
          setCustomFor(v === CUSTOM_CHOICE ? props.cli : null);
          props.onChange(chosenModel(v, props.value));
        }}
        options={[
          { value: DEFAULT_CHOICE, label: "CLI default" },
          ...models.map((m) => ({ value: m, label: m })),
          { value: CUSTOM_CHOICE, label: "Custom…" },
        ]}
      />
      {choice === CUSTOM_CHOICE && (
        <Input
          aria-label="Custom model name"
          placeholder="Model name"
          required
          pattern="[A-Za-z0-9][A-Za-z0-9._:\/\-]{0,127}"
          value={props.value}
          onChange={(e) => {
            setCustomFor(props.cli);
            props.onChange(e.target.value);
          }}
        />
      )}
    </>
  );
}

/** The CLIs the server reports, plus the current one so it never shows blank. */
export function cliOptions(clis: CLI[], current: CLIName, roles: Role[] = []) {
  const names = new Set([...clis.map((c) => c.name), current]);
  return [...names].filter((n) => n && supportsRoles(n, roles)).map((n) => ({ value: n, label: n }));
}

export function defaultCli(clis: CLI[], roles: Role[] = []): CLIName {
  const usable = clis.filter((c) => supportsRoles(c.name, roles));
  return (usable.find((c) => c.status === "ready") ?? usable[0])?.name ?? "";
}
