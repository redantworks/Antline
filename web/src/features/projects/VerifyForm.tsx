import { useState } from "react";
import { Button } from "@/components/ui/button";
import { Textarea } from "@/components/ui/textarea";
import { ErrorAlert, Field } from "@/components/common";
import { updateProject } from "@/features/projects/api";
import { lines } from "@/lib/format";
import { useAction } from "@/lib/hooks";
import type { Project } from "@/lib/types";

export function VerifyForm(props: { project: Project; onSaved: (p: Project) => void }) {
  const [text, setText] = useState(props.project.verify_commands.join("\n"));
  const [saved, setSaved] = useState(false);
  const action = useAction();

  return (
    <form
      className="flex flex-col gap-3"
      onSubmit={(e) => {
        e.preventDefault();
        void action.run(async () => {
          props.onSaved(
            await updateProject(props.project.id, { verify_commands: lines(text) }),
          );
          setSaved(true);
        });
      }}
    >
      <ErrorAlert error={action.error} />
      <Field
        label="Verification commands"
        hint="One command per line: test, lint, typecheck, aislop. Without any, pull requests are marked unverified and never merged automatically."
      >
        {(id) => (
          <Textarea
            id={id}
            rows={5}
            className="font-mono"
            placeholder={"go test ./...\ngo vet ./..."}
            value={text}
            onChange={(e) => {
              setText(e.target.value);
              setSaved(false);
            }}
          />
        )}
      </Field>
      <div className="flex items-center gap-3">
        <Button type="submit" disabled={action.busy}>
          Save commands
        </Button>
        {saved && <span className="text-sm text-muted-foreground">Saved</span>}
      </div>
    </form>
  );
}
