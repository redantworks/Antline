import { useEffect, useRef } from "react";
import { Badge } from "@/components/ui/badge";
import { ErrorAlert } from "@/components/common";
import { useRunLog } from "@/features/board/live";
import { LOG_LIMIT, logText } from "@/features/board/stream";
import { label } from "@/lib/format";

export function RunLog({ runId, onEnd }: { runId: number; onEnd: () => void }) {
  const { log, error, ended } = useRunLog(runId, onEnd);
  const box = useRef<HTMLDivElement>(null);
  const follow = useRef(true);

  useEffect(() => {
    if (follow.current && box.current) box.current.scrollTop = box.current.scrollHeight;
  }, [log]);

  return (
    <div className="flex flex-col gap-2">
      <ErrorAlert error={error} />
      <div
        ref={box}
        role="log"
        className="flex max-h-96 flex-col gap-1 overflow-auto rounded-md border bg-muted p-3 font-mono text-xs"
        onScroll={(e) => {
          const el = e.currentTarget;
          follow.current = el.scrollHeight - el.scrollTop - el.clientHeight < 40;
        }}
      >
        {log.length === 0 && <p className="text-muted-foreground">No output yet.</p>}
        {log.map((e) => (
          <p
            key={e.seq}
            className={e.type === "error" ? "text-destructive" : undefined}
          >
            <span className="text-muted-foreground">{label(e.type)}: </span>
            <span className="whitespace-pre-wrap break-all">{logText(e)}</span>
          </p>
        ))}
      </div>
      <div className="text-xs text-muted-foreground">
        {log.length === LOG_LIMIT && `Showing the last ${LOG_LIMIT} events. `}
        {ended ? <Badge variant="outline">Ended: {ended}</Badge> : "Live"}
      </div>
    </div>
  );
}
