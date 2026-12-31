import { useEffect, useRef, useState } from "react";
import { ExternalLink } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Spinner } from "@/components/ui/spinner";
import { Choice, ErrorAlert, Field } from "@/components/common";
import { cancelOAuth, oauthStatus, scanClis, sendOAuthInput, startOAuth } from "@/features/clis/api";
import { isActive, pollLogin, safeLink, type Provider } from "@/features/clis/login";
import { errorMessage, useAction } from "@/lib/hooks";
import type { Infer } from "@/lib/schema";
import type { CLI, loginSession } from "@/lib/types";

const POLL_MS = 1500;

type Session = Infer<typeof loginSession>;

const ENDED: Record<string, string> = {
  failed: "Sign-in failed",
  canceled: "Sign-in canceled",
  expired: "Sign-in expired",
};

/** Drives the CLI's own OAuth login, which runs on the server. */
export function OAuthLogin(props: {
  cli: CLI;
  providers: Provider[];
  onDone: (c: CLI) => void;
  onActive: (active: boolean) => void;
}) {
  const { cli, onDone, onActive } = props;
  const [provider, setProvider] = useState(props.providers[0]?.value ?? "");
  const [session, setSession] = useState<Session | null>(null);
  const [pollError, setPollError] = useState<string | null>(null);
  const [code, setCode] = useState("");
  const start = useAction();
  const send = useAction();
  const selected = props.providers.find((p) => p.value === provider);
  const id = session?.id;
  const active = !!session && isActive(session.state) && !pollError;

  // Closing the dialog ends the login on the server.
  const live = useRef<string | null>(null);
  const mounted = useRef(true);
  live.current = session && isActive(session.state) ? session.id : null;
  const abandon = (sessionId: string) =>
    // It may have just ended; an unpolled one also times out on the server.
    void cancelOAuth(cli.name, sessionId).catch((err) => console.warn(errorMessage(err)));
  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      if (live.current) abandon(live.current);
    };
  }, []);

  useEffect(() => {
    onActive(active);
    return () => onActive(false); // switching tabs unmounts this
  }, [active, onActive]);

  useEffect(() => {
    if (!id || !active) return;
    return pollLogin(
      () => oauthStatus(cli.name, id),
      setSession,
      (err) => {
        setPollError(errorMessage(err));
        abandon(id);
      },
      POLL_MS,
    );
  }, [cli.name, id, active]);

  // The login is stored; scanning updates the status shown.
  const [scanError, setScanError] = useState<string | null>(null);
  const done = session?.state === "done";
  const doneRef = useRef(onDone);
  doneRef.current = onDone;
  useEffect(() => {
    if (!done) return;
    scanClis()
      .then((all) => {
        const next = all.find((c) => c.name === cli.name);
        if (next) doneRef.current(next);
      })
      .catch((err) => setScanError(errorMessage(err)));
  }, [done, cli.name]);

  const begin = () =>
    void start.run(async () => {
      setPollError(null);
      setCode("");
      const next = await startOAuth(cli.name, provider);
      if (mounted.current) setSession(next);
      else abandon(next.id);
    });

  const link = session && selected ? safeLink(session.url, selected.host) : "";

  return (
    <div className="flex flex-col gap-4 pt-2">
      <ErrorAlert error={start.error ?? send.error ?? pollError ?? scanError} />
      {props.providers.length > 1 && (
        <Field label="Provider">
          {(fieldId) => (
            <Choice
              id={fieldId}
              value={provider}
              disabled={active || start.busy}
              onChange={setProvider}
              options={props.providers.map((p) => ({ value: p.value, label: p.label }))}
            />
          )}
        </Field>
      )}
      <p className="text-sm text-muted-foreground">{selected?.note}</p>

      {active && (
        <>
          {link ? (
            <div className="flex flex-col gap-2">
              <Button asChild variant="outline">
                <a href={link} target="_blank" rel="noopener noreferrer">
                  <ExternalLink aria-hidden />
                  Open sign-in page
                </a>
              </Button>
              <p className="break-all text-xs text-muted-foreground">{link}</p>
            </div>
          ) : (
            <p className="flex items-center gap-2 text-sm text-muted-foreground">
              <Spinner /> Waiting for the sign-in link…
            </p>
          )}
          {session.code && (
            <div className="flex flex-col gap-1">
              <p className="text-sm">Enter this code on that page:</p>
              <p className="select-all font-mono text-2xl font-semibold tracking-widest">{session.code}</p>
            </div>
          )}
          {session.needs_input && (
            <form
              className="flex flex-col gap-2"
              onSubmit={(e) => {
                e.preventDefault();
                void send.run(async () => {
                  await sendOAuthInput(cli.name, session.id, code.trim());
                  setCode("");
                });
              }}
            >
              <Field label="Code from the browser">
                {(fieldId) => (
                  <div className="flex gap-2">
                    <Input id={fieldId} value={code} autoComplete="off" spellCheck={false}
                      onChange={(e) => setCode(e.target.value)} />
                    <Button type="submit" disabled={send.busy || !code.trim()}>
                      Submit
                    </Button>
                  </div>
                )}
              </Field>
            </form>
          )}
          {session.message && <p className="text-sm text-muted-foreground">{session.message}</p>}
          <Button
            variant="ghost"
            onClick={() => {
              abandon(session.id);
              setSession(null);
            }}
          >
            Cancel sign-in
          </Button>
        </>
      )}

      {done && (
        <Alert>
          <AlertTitle>Signed in</AlertTitle>
          <AlertDescription>The login is stored on the server.</AlertDescription>
        </Alert>
      )}
      {session && ENDED[session.state] && (
        <Alert variant="destructive">
          <AlertTitle>{ENDED[session.state]}</AlertTitle>
          <AlertDescription>{session.message}</AlertDescription>
        </Alert>
      )}
      {!active && !done && (
        <Button disabled={start.busy} onClick={begin}>
          {start.busy ? "Starting…" : session ? "Try again" : `Sign in with ${selected?.label ?? ""}`}
        </Button>
      )}
    </div>
  );
}
