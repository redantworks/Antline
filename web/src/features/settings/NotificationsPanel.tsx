import { useEffect, useState, type ReactNode } from "react";
import { Plus, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Textarea } from "@/components/ui/textarea";
import { ErrorAlert, Field, Loading } from "@/components/common";
import { Toggle } from "@/components/Toggle";
import { getNotify, saveNotify, testNotify } from "@/features/settings/api";
import { EVENTS, toDraft, toPayload, type Draft, type HeaderRow } from "@/features/settings/notify";
import { useAction, useLoad } from "@/lib/hooks";
import type { NotifyEvent, NotifyView } from "@/lib/types";

export function NotificationsPanel() {
  const { data, error, setData } = useLoad("notify", getNotify);
  if (!data) return <Loading error={error} />;
  return <NotifyForm view={data} onSaved={setData} />;
}

function NotifyForm({ view, onSaved }: { view: NotifyView; onSaved: (v: NotifyView) => void }) {
  const [draft, setDraft] = useState<Draft>(() => toDraft(view));
  const [dirty, setDirty] = useState(false);
  const action = useAction();
  const [sent, setSent] = useState("");

  // A new view follows a save or a test; only a save discards the draft.
  useEffect(() => {
    if (!dirty) setDraft(toDraft(view));
  }, [view, dirty]);

  const edit = (change: Partial<Draft>) => {
    setDraft((d) => ({ ...d, ...change }));
    setDirty(true);
    setSent("");
  };
  const { telegram: tg, webhook: hook } = draft;
  const telegram = (v: Partial<Draft["telegram"]>) => edit({ telegram: { ...tg, ...v } });
  const webhook = (v: Partial<Draft["webhook"]>) => edit({ webhook: { ...hook, ...v } });

  const save = () =>
    void action.run(async () => {
      onSaved(await saveNotify(toPayload(draft)));
      setDirty(false);
    });

  const test = (channel: "telegram" | "webhook") =>
    void action.run(async () => {
      setSent("");
      try {
        await testNotify(channel);
        setSent("Test sent.");
      } finally {
        onSaved(await getNotify()); // refreshes the last error
      }
    });

  return (
    <form
      className="flex flex-col gap-4"
      onSubmit={(e) => {
        e.preventDefault();
        save();
      }}
    >
      <ErrorAlert error={action.error} />
      <div className="grid items-start gap-6 xl:grid-cols-2">
        <Channel
          title="Telegram"
          hint="Send notifications through your bot."
          enabled={tg.enabled}
          onEnabled={(enabled) => telegram({ enabled })}
          events={tg.events}
          onEvents={(events) => telegram({ events })}
          lastError={view.telegram.last_error}
          canTest={!dirty && view.telegram.token_set && view.telegram.chat_id !== "" && !action.busy}
          onTest={() => test("telegram")}
        >
          <Field label="Bot token" hint={view.telegram.token_set ? "Saved. Leave empty to keep it." : "From @BotFather."}>
            {(id) => (
              <Input id={id} type="password" autoComplete="off" value={tg.token}
                onChange={(e) => telegram({ token: e.target.value })} />
            )}
          </Field>
          <Field label="Chat id" hint="A number, or @channel.">
            {(id) => <Input id={id} value={tg.chat_id} onChange={(e) => telegram({ chat_id: e.target.value })} />}
          </Field>
        </Channel>
        <Channel
          title="Webhook"
          hint="POST notifications to your own address."
          enabled={hook.enabled}
          onEnabled={(enabled) => webhook({ enabled })}
          events={hook.events}
          onEvents={(events) => webhook({ events })}
          lastError={view.webhook.last_error}
          canTest={!dirty && view.webhook.url_host !== "" && !action.busy}
          onTest={() => test("webhook")}
        >
          <Field
            label="URL"
            hint={view.webhook.url_host ? `Saved for ${view.webhook.url_host}. Leave empty to keep it.` : "http or https."}
          >
            {(id) => (
              <Input id={id} type="url" autoComplete="off" value={hook.url}
                onChange={(e) => webhook({ url: e.target.value })} />
            )}
          </Field>
          <Headers
            rows={hook.headers}
            saved={view.webhook.headers.map((h) => h.name)}
            onChange={(headers) => webhook({ headers })}
          />
          <Field
            label="Body"
            hint="JSON. Available: {{event}} {{title}} {{message}} {{project}} {{url}}. Empty restores the default."
          >
            {(id) => (
              <Textarea id={id} rows={6} className="font-mono" spellCheck={false} value={hook.body}
                onChange={(e) => webhook({ body: e.target.value })} />
            )}
          </Field>
        </Channel>
      </div>
      <div className="flex flex-wrap items-center gap-3">
        <Button type="submit" disabled={action.busy}>
          Save notifications
        </Button>
        <p role="status" className="text-sm text-muted-foreground">
          {sent || (dirty ? "Save before sending a test." : "")}
        </p>
      </div>
    </form>
  );
}

function Channel(props: {
  title: string;
  hint: string;
  enabled: boolean;
  onEnabled: (v: boolean) => void;
  events: NotifyEvent[];
  onEvents: (v: NotifyEvent[]) => void;
  lastError: string;
  canTest: boolean;
  onTest: () => void;
  children: ReactNode;
}) {
  return (
    <Card className="min-w-0">
      <CardHeader>
        <CardTitle>{props.title}</CardTitle>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <Toggle label={`Use ${props.title}`} hint={props.hint} checked={props.enabled} onChange={props.onEnabled} />
        {props.children}
        <fieldset className="flex flex-col gap-2">
          <legend className="mb-2 text-sm font-medium">Send when</legend>
          {EVENTS.map((e) => (
            <Label key={e.value} className="flex items-center gap-2 font-normal">
              <Checkbox
                checked={props.events.includes(e.value)}
                onCheckedChange={(on) =>
                  props.onEvents(
                    on === true ? [...props.events, e.value] : props.events.filter((v) => v !== e.value),
                  )
                }
              />
              {e.label}
            </Label>
          ))}
        </fieldset>
        {props.lastError && (
          <p className="break-words text-xs text-destructive">Last send failed: {props.lastError}</p>
        )}
        <Button type="button" variant="outline" className="self-start" disabled={!props.canTest} onClick={props.onTest}>
          Send test
        </Button>
      </CardContent>
    </Card>
  );
}

function Headers(props: { rows: HeaderRow[]; saved: string[]; onChange: (rows: HeaderRow[]) => void }) {
  const { rows, onChange } = props;
  const set = (key: number, v: Partial<HeaderRow>) =>
    onChange(rows.map((r) => (r.key === key ? { ...r, ...v } : r)));
  return (
    <fieldset className="flex flex-col gap-2">
      <legend className="mb-2 text-sm font-medium">Headers</legend>
      {rows.map((row) => (
        <div key={row.key} className="flex items-center gap-2">
          <Input aria-label="Header name" placeholder="Name" value={row.name}
            onChange={(e) => set(row.key, { name: e.target.value })} />
          <Input aria-label="Header value" type="password" autoComplete="off"
            placeholder={props.saved.includes(row.name) ? "Saved" : "Value"} value={row.value}
            onChange={(e) => set(row.key, { value: e.target.value })} />
          <Button type="button" variant="ghost" size="icon" className="shrink-0" aria-label="Remove header"
            onClick={() => onChange(rows.filter((r) => r.key !== row.key))}>
            <Trash2 aria-hidden />
          </Button>
        </div>
      ))}
      <Button type="button" variant="outline" size="sm" className="self-start"
        onClick={() => onChange([...rows, { key: Math.max(-1, ...rows.map((r) => r.key)) + 1, name: "", value: "" }])}>
        <Plus aria-hidden />
        Add header
      </Button>
    </fieldset>
  );
}
