import type { NotifyEvent, NotifyView } from "@/lib/types";

export const EVENTS: { value: NotifyEvent; label: string }[] = [
  { value: "needs_human", label: "A card needs you" },
  { value: "ready", label: "Ready to merge" },
  { value: "done", label: "Done" },
  { value: "cli_update", label: "Agent CLI update" },
];

const DEFAULT_EVENTS: NotifyEvent[] = ["needs_human", "ready"];

export interface HeaderRow {
  key: number; // stable React key
  name: string;
  value: string; // empty keeps the stored value
}

export interface Draft {
  telegram: { enabled: boolean; token: string; chat_id: string; events: NotifyEvent[] };
  webhook: {
    enabled: boolean;
    url: string;
    headers: HeaderRow[];
    body: string;
    events: NotifyEvent[];
  };
}

export function toDraft({ telegram: t, webhook: w }: NotifyView): Draft {
  return {
    telegram: {
      enabled: t.enabled,
      token: "",
      chat_id: t.chat_id,
      events: t.token_set || t.events.length ? t.events : DEFAULT_EVENTS,
    },
    webhook: {
      enabled: w.enabled,
      url: "",
      headers: w.headers.map((h, key) => ({ key, name: h.name, value: "" })),
      body: w.body,
      events: w.url_host || w.events.length ? w.events : DEFAULT_EVENTS,
    },
  };
}

export function toPayload({ telegram, webhook }: Draft) {
  const headers = webhook.headers
    .map((h) => ({ name: h.name.trim(), value: h.value }))
    .filter((h) => h.name !== "" || h.value !== "");
  return { telegram, webhook: { ...webhook, headers } };
}
