import { useId } from "react";
import { Input } from "@/components/ui/input";
import { Choice } from "@/components/common";
import { supportsRoles } from "@/features/agents/team";
import type { CLI, CLIName, Role } from "@/lib/types";

// Radix has no empty item value; no model name contains a space.
const DEFAULT_MODEL = "cli default";

// Claude accepts any model name; other CLIs only detected ones, when known.
export function ModelField(props: {
  id: string;
  cli: CLIName;
  clis: CLI[];
  value: string;
  onChange: (v: string) => void;
}) {
  const listId = useId();
  const models = props.clis.find((c) => c.name === props.cli)?.models ?? [];
  if (models.length > 0 && props.cli !== "claude") {
    return (
      <Choice
        id={props.id}
        value={props.value || DEFAULT_MODEL}
        onChange={(v) => props.onChange(v === DEFAULT_MODEL ? "" : v)}
        options={[
          { value: DEFAULT_MODEL, label: "CLI default" },
          ...models.map((m) => ({ value: m, label: m })),
        ]}
      />
    );
  }
  return (
    <>
      <Input
        id={props.id}
        list={listId}
        placeholder="CLI default"
        pattern="[A-Za-z0-9][A-Za-z0-9._:\/\-]{0,127}"
        value={props.value}
        onChange={(e) => props.onChange(e.target.value)}
      />
      <datalist id={listId}>
        {models.map((m) => (
          <option key={m} value={m} />
        ))}
      </datalist>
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
