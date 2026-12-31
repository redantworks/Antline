import { useState } from "react";
import { RefreshCw } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import { Confirm, ErrorAlert, Field, Loading, PageHeader } from "@/components/common";
import { LoginDialog, TestDialog } from "@/features/clis/dialogs";
import { InstallPanel } from "@/features/clis/InstallPanel";
import { listClis, listInstalls, logoutCli, scanClis, setCliPath } from "@/features/clis/api";
import { loginMethods } from "@/features/clis/login";
import { label, time } from "@/lib/format";
import { useAction, useLoad } from "@/lib/hooks";
import type { CLI } from "@/lib/types";

export function ClisPage() {
  const clis = useLoad("clis", listClis);
  const installs = useLoad("cli-installs", listInstalls);
  const action = useAction();
  const [dialog, setDialog] = useState<{ kind: "login" | "test"; cli: CLI } | null>(null);

  if (!clis.data) return <Loading error={clis.error} />;
  const replace = (next: CLI) =>
    clis.setData((all) => all && all.map((c) => (c.name === next.name ? next : c)));

  return (
    <div className="flex flex-col gap-6">
      <PageHeader title="CLIs" description="Agent command line tools installed on the server.">
        <Button
          disabled={action.busy}
          onClick={() => void action.run(async () => clis.setData(await scanClis()))}
        >
          <RefreshCw aria-hidden />
          {action.busy ? "Working…" : "Scan"}
        </Button>
      </PageHeader>
      <ErrorAlert error={action.error ?? installs.error} />
      {installs.data?.available && !installs.data.isolated && (
        <Alert variant="destructive">
          <AlertTitle>Installer isolation is off</AlertTitle>
          <AlertDescription>
            Agent jobs run as the user that owns the installed programs and can change them.
            Use this in development only.
          </AlertDescription>
        </Alert>
      )}
      {clis.data.length === 0 && (
        <p className="text-sm text-muted-foreground">Nothing detected yet. Run a scan.</p>
      )}
      <div className="grid gap-4 lg:grid-cols-2">
        {clis.data.map((c) => (
          <Card key={c.name}>
            <CardHeader className="flex-row items-center justify-between">
              <CardTitle>{c.name}</CardTitle>
              <Badge variant={c.status === "ready" ? "done" : c.status === "not_logged_in" ? "review" : "needs"}>
                {label(c.status)}
              </Badge>
            </CardHeader>
            <CardContent className="flex flex-col gap-3 text-sm">
              <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 break-all">
                <dt className="text-muted-foreground">Version</dt>
                <dd>{c.version || "—"}</dd>
                <dt className="text-muted-foreground">Path</dt>
                <dd>{c.path || "—"}</dd>
                <dt className="text-muted-foreground">Models</dt>
                <dd>{c.models.join(", ") || "—"}</dd>
                <dt className="text-muted-foreground">Checked</dt>
                <dd>{time(c.checked_at)}</dd>
              </dl>
              {c.detail && <p className="text-muted-foreground">{c.detail}</p>}
              {c.name === "opencode" && c.status !== "not_installed" && (
                <p className="text-muted-foreground">
                  Free models receive your repository code, and some (including Big Pickle, the
                  default without a login) may use it for training.{" "}
                  <a className="underline" href="https://opencode.ai/docs/zen/" target="_blank"
                    rel="noreferrer">
                    OpenCode privacy notes
                  </a>
                </p>
              )}
              {!c.isolated && c.status !== "not_installed" && (
                <p className="text-muted-foreground">
                  Not isolated from repository config: it only works on items by collaborators.
                </p>
              )}
              <InstallPanel
                cli={c}
                report={installs.data}
                loadError={installs.error}
                reload={installs.reload}
                onDone={replace}
              />
              <ManualPath key={c.manual_path} cli={c} onSaved={replace} />
              <div className="flex flex-wrap gap-2">
                {loginMethods(c.name).length > 0 && (
                  <Button size="sm" disabled={c.status === "not_installed"}
                    onClick={() => setDialog({ kind: "login", cli: c })}>
                    Log in
                  </Button>
                )}
                {loginMethods(c.name).length > 0 && (
                  <Confirm
                    trigger={
                      <Button size="sm" variant="outline"
                        disabled={c.status !== "ready" || action.busy}>
                        Log out
                      </Button>
                    }
                    title={`Log out of ${c.name}?`}
                    description="This affects every account on this server."
                    action="Log out"
                    onConfirm={() =>
                      void action.run(async () => replace(await logoutCli(c.name)))
                    }
                  />
                )}
                {c.name !== "agy" && ( // a test is read-only, which agy cannot do
                  <Button size="sm" variant="outline" disabled={c.status !== "ready"}
                    onClick={() => setDialog({ kind: "test", cli: c })}>
                    Test
                  </Button>
                )}
              </div>
            </CardContent>
          </Card>
        ))}
      </div>
      {dialog?.kind === "login" && (
        <LoginDialog cli={dialog.cli} onClose={() => setDialog(null)} onDone={replace} />
      )}
      {dialog?.kind === "test" && <TestDialog cli={dialog.cli} onClose={() => setDialog(null)} />}
    </div>
  );
}

function ManualPath({ cli, onSaved }: { cli: CLI; onSaved: (c: CLI) => void }) {
  const [path, setPath] = useState(cli.manual_path);
  const action = useAction();
  return (
    <form
      className="flex flex-col gap-2"
      onSubmit={(e) => {
        e.preventDefault();
        void action.run(async () => onSaved(await setCliPath(cli.name, path.trim())));
      }}
    >
      <ErrorAlert error={action.error} />
      <Field label="Manual path" hint={`Absolute path ending in ${cli.name}; empty to search.`}>
        {(id) => (
          <div className="flex gap-2">
            <Input id={id} value={path} onChange={(e) => setPath(e.target.value)} />
            <Button type="submit" variant="outline"
              disabled={action.busy || path === cli.manual_path}>
              Save
            </Button>
          </div>
        )}
      </Field>
    </form>
  );
}
