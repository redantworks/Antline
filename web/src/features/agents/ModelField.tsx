import { useState } from "react";
import { Link } from "react-router-dom";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Input } from "@/components/ui/input";
import { Choice } from "@/components/common";
import {
  CUSTOM_CHOICE,
  DEFAULT_CHOICE,
  chosenModel,
  modelChoice,
  usesContributorMode,
} from "@/features/agents/model";
import type { CLI, CLIName } from "@/lib/types";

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
      {usesContributorMode(props.cli, props.value) && (
        <Alert variant="destructive">
          <AlertTitle>Contributor mode</AlertTitle>
          <AlertDescription>
            Meta may use prompts and code for training. Turning it off later may not withdraw what
            was already sent.
          </AlertDescription>
        </Alert>
      )}
    </>
  );
}

export function NoReadyCli() {
  return (
    <Alert>
      <AlertDescription>
        No CLI is ready for this. Sign in to one on the{" "}
        <Link to="/clis" className="font-medium underline underline-offset-4">
          CLIs page
        </Link>
        .
      </AlertDescription>
    </Alert>
  );
}
