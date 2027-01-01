import { expect, test } from "bun:test";
import { toDraft, toPayload } from "@/features/settings/notify";
import type { NotifyView } from "@/lib/types";

const empty: NotifyView = {
  telegram: { enabled: false, token_set: false, chat_id: "", events: [], last_error: "" },
  webhook: { enabled: false, url_host: "", headers: [], body: "{}", events: [], last_error: "" },
};

test("a new channel starts with the events that need a person", () => {
  expect(toDraft(empty).webhook.events).toEqual(["needs_human", "ready"]);
  expect(toDraft(empty).telegram.events).toEqual(["needs_human", "ready"]);
});

test("a configured channel keeps its own events, even none", () => {
  const view = { ...empty, telegram: { ...empty.telegram, token_set: true } };
  expect(toDraft(view).telegram.events).toEqual([]);
});

test("stored secrets are sent empty and blank header rows dropped", () => {
  const view = {
    ...empty,
    webhook: { ...empty.webhook, url_host: "h.example", headers: [{ name: "Authorization" }] },
  };
  const draft = toDraft(view);
  draft.webhook.headers.push({ key: 9, name: " ", value: "" }, { key: 10, name: " X-A ", value: "1" });
  const out = toPayload(draft);
  expect(out.webhook.url).toBe("");
  expect(out.telegram.token).toBe("");
  expect(out.webhook.headers).toEqual([
    { name: "Authorization", value: "" },
    { name: "X-A", value: "1" },
  ]);
});
