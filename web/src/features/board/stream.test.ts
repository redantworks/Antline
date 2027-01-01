import { describe, expect, test } from "bun:test";
import { appendLog, logText, mergeList, upsertItem } from "./stream";
import type { Item, LogEvent } from "@/lib/types";

const card = (id: number, updated_at: string, title = "") =>
  ({ id, updated_at, title }) as Item;
const event = (seq: number, data: unknown = { text: "x" }) =>
  ({ seq, type: "message", at: "", data }) as LogEvent;

describe("board updates", () => {
  test("Given an older copy, then the newer card is kept", () => {
    const now = [card(1, "2026-01-02T00:00:00Z", "new")];
    expect(upsertItem(now, card(1, "2026-01-01T00:00:00Z", "old"))[0]?.title).toBe("new");
    expect(mergeList(now, [card(1, "2026-01-01T00:00:00Z", "old")])[0]?.title).toBe("new");
  });

  test("Given an unknown or deleted card, then it is added or dropped", () => {
    expect(upsertItem([], card(1, "2026-01-01T00:00:00Z"))).toHaveLength(1);
    expect(mergeList([card(1, "2026-01-01T00:00:00Z")], [])).toEqual([]);
  });

  test("Given a card that became hidden, then it leaves the board", () => {
    const shown = [card(1, "2026-01-01T00:00:00Z")];
    const hidden = { ...card(1, "2026-01-02T00:00:00Z"), hidden: true };
    expect(upsertItem(shown, hidden)).toEqual([]);
    expect(upsertItem([], hidden)).toEqual([]);
    expect(mergeList(shown, [hidden])).toEqual([]);
  });

  test("Given an older hidden copy, then the newer card stays", () => {
    const shown = [card(1, "2026-01-02T00:00:00Z")];
    const stale = { ...card(1, "2026-01-01T00:00:00Z"), hidden: true };
    expect(upsertItem(shown, stale)).toEqual(shown);
    expect(mergeList(shown, [stale])).toEqual(shown);
  });
});

describe("run log", () => {
  test("Given a replayed event, then it is not shown twice", () => {
    const log = appendLog([], event(1));
    expect(appendLog(log, event(1))).toBe(log);
  });

  test("Given more events than the limit, then the oldest are dropped", () => {
    const log = [1, 2, 3].reduce<LogEvent[]>((all, n) => appendLog(all, event(n), 2), []);
    expect(log.map((e) => e.seq)).toEqual([2, 3]);
  });

  test("Given unexpected or null data, then it is still printable", () => {
    expect(logText(event(1, null))).toBe("null");
    expect(logText(event(1, { name: "edit" }))).toBe('{"name":"edit"}');
    expect(logText(event(1, { text: "hi" }))).toBe("hi");
  });
});
