import { useEffect, useRef, useState } from "react";
import { appendLog } from "@/features/board/stream";
import { errorMessage } from "@/lib/hooks";
import { API } from "@/lib/request";
import type { Schema } from "@/lib/schema";
import { endEvent, item, logEvent, type Item, type LogEvent } from "@/lib/types";

const REOPEN_MS = 5000;

// EventSource reconnects by itself (sending Last-Event-ID) unless the server
// answered with an error; then it is closed for good and opened again here.
function openStream(url: string, setup: (source: EventSource) => void, onLost: (lost: boolean) => void) {
  let source: EventSource;
  let timer: ReturnType<typeof setTimeout> | undefined;
  const connect = () => {
    source = new EventSource(url, { withCredentials: true });
    source.addEventListener("open", () => onLost(false));
    source.addEventListener("error", () => {
      onLost(true);
      if (source.readyState === EventSource.CLOSED) timer = setTimeout(connect, REOPEN_MS);
    });
    setup(source);
  };
  connect();
  return () => {
    clearTimeout(timer);
    source.close();
  };
}

function on<T>(source: EventSource, name: string, schema: Schema<T>, handle: (v: T) => void, onBad: (m: string) => void) {
  source.addEventListener(name, (e) => {
    try {
      handle(schema(JSON.parse((e as MessageEvent<string>).data), name));
    } catch (err) {
      onBad(errorMessage(err));
    }
  });
}

/** Board updates. onOpen fires on every (re)connect so the caller can refetch. */
export function useItemStream(onItem: (i: Item) => void, onOpen: () => void) {
  const [error, setError] = useState<string | null>(null);
  const handlers = useRef({ onItem, onOpen });
  handlers.current = { onItem, onOpen };

  useEffect(
    () =>
      openStream(
        `${API}/events`,
        (source) => {
          source.addEventListener("open", () => handlers.current.onOpen());
          on(source, "item", item, (i) => handlers.current.onItem(i), setError);
        },
        (lost) => setError(lost ? "Live updates lost. Reconnecting…" : null),
      ),
    [],
  );
  return error;
}

export function useRunLog(runId: number, onEnd: () => void) {
  const [log, setLog] = useState<LogEvent[]>([]);
  const [error, setError] = useState<string | null>(null);
  const [ended, setEnded] = useState<string | null>(null);
  const onEndRef = useRef(onEnd);
  onEndRef.current = onEnd;

  useEffect(() => {
    let done = false;
    const close = openStream(
      `${API}/runs/${runId}/events`,
      (source) => {
        on(source, "log", logEvent, (e) => setLog((all) => appendLog(all, e)), setError);
        on(
          source,
          "end",
          endEvent,
          ({ state }) => {
            // Without this EventSource would reconnect forever.
            done = true;
            source.close();
            setEnded(state);
            onEndRef.current();
          },
          setError,
        );
      },
      (lost) => {
        if (!done) setError(lost ? "Log stream lost. Reconnecting…" : null);
      },
    );
    return close;
  }, [runId]);

  return { log, error, ended };
}
