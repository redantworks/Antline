import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { ScrollArea } from "@/components/ui/scroll-area";
import { label, runBy } from "@/lib/format";
import type { Run } from "@/lib/types";

export function CheckList({ checks }: { checks: Run["checks"] }) {
  return (
    <>
      {checks.length === 0 && (
        <p className="text-sm text-muted-foreground">No verification results.</p>
      )}
      {checks.map((c, i) => (
        <Card key={i}>
          <CardHeader>
            <CardTitle className="flex items-center justify-between gap-3 font-mono text-sm">
              <span className="min-w-0 break-all">{c.command}</span>
              <Badge className="shrink-0 whitespace-nowrap" variant={c.exit_code === 0 ? "done" : "needs"}>
                {c.exit_code === 0 ? "Passed" : `Failed (${c.exit_code})`}
              </Badge>
            </CardTitle>
          </CardHeader>
          <CardContent>
            <ScrollArea className="max-h-64">
              <pre className="whitespace-pre-wrap [overflow-wrap:anywhere] text-xs">{c.output}</pre>
            </ScrollArea>
          </CardContent>
        </Card>
      ))}
    </>
  );
}

export function ReviewList({ runs }: { runs: Run[] }) {
  return (
    <>
      {runs.length === 0 && <p className="text-sm text-muted-foreground">No review yet.</p>}
      {runs.map((run) => (
        <Card key={run.id}>
          <CardHeader>
            <CardTitle className="flex items-center justify-between gap-3 text-sm">
              {runBy(run.agent)}
              <Badge className="shrink-0 whitespace-nowrap" variant={run.verdict?.verdict === "pass" ? "done" : "needs"}>
                {label(run.verdict?.verdict ?? "")}
              </Badge>
            </CardTitle>
          </CardHeader>
          <CardContent className="flex flex-col gap-2 text-sm">
            <p className="whitespace-pre-wrap">{run.verdict?.summary}</p>
            {run.verdict?.findings.map((f, i) => (
              <div key={i}>
                <Badge variant={f.severity === "blocker" ? "needs" : "review"}>
                  {label(f.severity)}
                </Badge>{" "}
                <span className="font-mono text-xs">
                  {f.file}:{f.line}
                </span>{" "}
                {f.note}
              </div>
            ))}
          </CardContent>
        </Card>
      ))}
    </>
  );
}
