import { useState } from "react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { Choice, ErrorAlert, Field } from "@/components/common";
import { loginCli, testCli, type Credential } from "@/features/clis/api";
import { loginMethods } from "@/features/clis/login";
import { useAction } from "@/lib/hooks";
import type { CLI } from "@/lib/types";

const METHOD_LABELS: Record<Credential["method"], string> = {
  token: "Token",
  api_key: "API key",
  import: "Import credentials",
};

export function LoginDialog(props: { cli: CLI; onClose: () => void; onDone: (c: CLI) => void }) {
  const methods = loginMethods(props.cli.name);
  const [method, setMethod] = useState<Credential["method"]>(methods[0] ?? "api_key");
  const [secret, setSecret] = useState("");
  const action = useAction();

  return (
    <Dialog open onOpenChange={(open) => !open && props.onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Log in to {props.cli.name}</DialogTitle>
          <DialogDescription>
            CLI logins apply to the whole server: all accounts share the quota.
          </DialogDescription>
        </DialogHeader>
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault();
            void action.run(async () => {
              props.onDone(await loginCli(props.cli.name, { method, secret }));
              props.onClose();
            });
          }}
        >
          <ErrorAlert error={action.error} />
          <Field label="Method">
            {(id) => (
              <Choice
                id={id}
                value={method}
                onChange={(v) => {
                  setMethod(v);
                  setSecret("");
                }}
                options={methods.map((m) => ({ value: m, label: METHOD_LABELS[m] }))}
              />
            )}
          </Field>
          <Field label="Secret">
            {(id) =>
              method === "import" ? (
                <Textarea id={id} required rows={6} className="font-mono" autoComplete="off"
                  spellCheck={false} value={secret} onChange={(e) => setSecret(e.target.value)} />
              ) : (
                <Input id={id} required type="password" autoComplete="off" value={secret}
                  onChange={(e) => setSecret(e.target.value)} />
              )
            }
          </Field>
          <DialogFooter>
            <Button type="submit" disabled={action.busy || !secret}>
              {action.busy ? "Logging in…" : "Log in"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export function TestDialog(props: { cli: CLI; onClose: () => void }) {
  const [model, setModel] = useState("");
  const [result, setResult] = useState<Awaited<ReturnType<typeof testCli>> | null>(null);
  const action = useAction();

  return (
    <Dialog open onOpenChange={(open) => !open && props.onClose()}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>Test {props.cli.name}</DialogTitle>
          <DialogDescription>Runs a small prompt. This uses quota.</DialogDescription>
        </DialogHeader>
        <form
          className="flex flex-col gap-4"
          onSubmit={(e) => {
            e.preventDefault();
            setResult(null);
            void action.run(async () => setResult(await testCli(props.cli.name, model)));
          }}
        >
          <ErrorAlert error={action.error} />
          <Field label="Model (optional)">
            {(id) => <Input id={id} value={model} onChange={(e) => setModel(e.target.value)} />}
          </Field>
          {result && (
            <Alert variant={result.ok ? "default" : "destructive"}>
              <AlertTitle>
                {result.ok ? "Passed" : "Failed"} in {(result.duration_ms / 1000).toFixed(1)} s
              </AlertTitle>
              <AlertDescription>
                <pre className="max-h-64 overflow-auto whitespace-pre-wrap">{result.output}</pre>
              </AlertDescription>
            </Alert>
          )}
          <DialogFooter>
            <Button type="submit" disabled={action.busy}>
              {action.busy ? "Testing…" : "Run test"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}
