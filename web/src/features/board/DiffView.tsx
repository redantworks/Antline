import { ScrollArea } from "@/components/ui/scroll-area";
import { cn } from "@/lib/utils";

const MAX_LINES = 3000;

export function DiffView({ diff }: { diff: string }) {
  if (!diff) return <p className="text-sm text-muted-foreground">No changes yet.</p>;
  const all = diff.split("\n");
  return (
    <div className="flex flex-col gap-2">
      <ScrollArea orientation="both" className="max-h-screen rounded-xl border bg-card">
        <pre className="p-3 font-mono text-xs">
          {all.slice(0, MAX_LINES).map((line, i) => (
            <span
              key={i}
              className={cn(
                "block min-h-4",
                line.startsWith("diff --git") && "pt-3 font-semibold",
                line.startsWith("@@") && "text-muted-foreground",
                line.startsWith("+") && "bg-done-soft text-done-ink",
                line.startsWith("-") && "bg-needs-soft text-needs-ink",
              )}
            >
              {line}
            </span>
          ))}
        </pre>
      </ScrollArea>
      {all.length > MAX_LINES && (
        <p className="text-xs text-muted-foreground">
          Showing {MAX_LINES} of {all.length} lines. See the pull request on GitHub for the rest.
        </p>
      )}
    </div>
  );
}
