import { useEffect, useRef } from "react";
import { Download, RefreshCw } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Spinner } from "@/components/ui/spinner";
import { Confirm, ErrorAlert } from "@/components/common";
import { installCli, scanClis } from "@/features/clis/api";
import { canInstall, canUpdate, installNotice, installSource, type InstallReport } from "@/features/clis/install";
import { useAction } from "@/lib/hooks";
import type { CLI, CLIInstall } from "@/lib/types";

const POLL_MS = 2000;

/** The installer's part of one CLI card. */
export function InstallPanel(props: {
  cli: CLI;
  report: InstallReport | null;
  loadError: string | null;
  reload: () => Promise<void>;
  onDone: (c: CLI) => void;
}) {
  const { cli, report, loadError, reload, onDone } = props;
  const install: CLIInstall | undefined = report?.clis.find((i) => i.name === cli.name);
  const start = useAction();
  const scan = useAction();
  const running = install?.state === "running";
  const wasRunning = useRef(running);

  // An interval, so that one failed reload does not end the polling.
  useEffect(() => {
    if (!running) return;
    const timer = setInterval(() => void reload(), POLL_MS);
    return () => clearInterval(timer);
  }, [running, reload]);

  useEffect(() => {
    const finished = wasRunning.current && install?.state === "done";
    wasRunning.current = running;
    if (!finished) return;
    void scan.run(async () => {
      const next = (await scanClis()).find((c) => c.name === cli.name);
      if (next) onDone(next);
    });
  }, [install?.state]);

  const notice = scan.busy ? null : installNotice(cli, report, loadError);
  const alert = notice && (
    <Alert>
      <AlertTitle>{notice.title}</AlertTitle>
      <AlertDescription className="break-words">{notice.text}</AlertDescription>
    </Alert>
  );
  if (!install) return alert;
  const update = canUpdate(cli, install);
  const offered = update || canInstall(cli, install);
  const failed = install.state === "failed" && !!install.installed;
  const rescanning = scan.busy || !!scan.error;
  if (cli.status !== "not_installed" && !running && !update && !failed && !rescanning) return null;
  const verb = update ? "Update" : "Install";

  return (
    <div className="flex flex-col gap-2">
      <ErrorAlert error={start.error ?? scan.error} />
      {alert}
      {install.state === "failed" && (
        <Alert variant="destructive">
          <AlertTitle>{verb} failed</AlertTitle>
          <AlertDescription className="break-all">{install.error}</AlertDescription>
        </Alert>
      )}
      {install.log.length > 0 && (
        <ScrollArea className="max-h-32 rounded-md bg-muted" viewportProps={{ role: "log" }}>
          <pre className="whitespace-pre-wrap break-all p-2 text-xs">{install.log.join("\n")}</pre>
        </ScrollArea>
      )}
      {running ? (
        <p className="flex items-center gap-2 text-muted-foreground">
          <Spinner /> Installing {install.version}…
        </p>
      ) : offered ? (
        <Confirm
          trigger={
            <Button size="sm" className="self-start" disabled={start.busy}>
              {update ? <RefreshCw aria-hidden /> : <Download aria-hidden />}
              {update ? `Update to ${install.version}` : "Install"}
            </Button>
          }
          title={`${verb} ${cli.name}?`}
          description={installSource(install)}
          action={verb}
          onConfirm={() =>
            void start.run(async () => {
              await installCli(cli.name);
              await reload();
            })
          }
        />
      ) : (
        <p className="break-all text-muted-foreground">
          {cli.manual_path ? "Clear the manual path to install from here." : `Install by hand: ${install.manual}`}
        </p>
      )}
    </div>
  );
}
