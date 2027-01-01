import { useCallback, useEffect, useRef, useState, type ReactNode } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { ChevronLeft, ChevronRight } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { ScrollArea } from "@/components/ui/scroll-area";
import {
  ErrorAlert,
  Loading,
  PageHeader,
  ProjectSelect,
  useProjectParam,
} from "@/components/common";
import { patchItem } from "@/features/board/api";
import { ItemCard } from "@/features/board/ItemCard";
import {
  PRESETS,
  STATUS_TONE,
  TONE_CLASSES,
  columnFor,
  dropTarget,
  matchesCard,
  visibleCards,
} from "@/features/board/columns";
import { useItems } from "@/features/board/useItems";
import { listColumns, listProjects } from "@/features/projects/api";
import { useAction, useLoad } from "@/lib/hooks";
import { cn } from "@/lib/utils";
import type { Column, Project } from "@/lib/types";

// Across projects the layouts differ, so the default columns are used.
const ALL_COLUMNS: Column[] = PRESETS.Full.map((c, i) => ({
  id: -i - 1,
  name: c.name,
  position: i,
  statuses: c.statuses,
}));

export function BoardPage() {
  const projects = useLoad("projects", listProjects);
  const { projectId, setProjectId } = useProjectParam();

  if (!projects.data) return <Loading error={projects.error} />;

  return (
    <div className="flex flex-col gap-6">
      <PageHeader title="Board">
        <ProjectSelect allowAll projects={projects.data} value={projectId} onChange={setProjectId} />
      </PageHeader>
      {projects.data.length === 0 ? (
        <div className="flex flex-col items-start gap-3">
          <p className="text-sm text-muted-foreground">No projects yet.</p>
          <Button asChild>
            <Link to="/onboarding">Get started</Link>
          </Button>
        </div>
      ) : (
        <Board key={projectId ?? "all"} projectId={projectId} projects={projects.data} />
      )}
    </div>
  );
}

function Board({ projectId, projects }: { projectId: number | null; projects: Project[] }) {
  const columns = useLoad(`columns:${projectId}`, async () =>
    projectId === null ? ALL_COLUMNS : listColumns(projectId),
  );
  const { items, error: itemsError, apply } = useItems(projectId);
  const action = useAction();
  const dragged = useRef<number | null>(null);
  const query = useSearchParams()[0].get("q") ?? "";
  const [allDone, setAllDone] = useState(false);
  const [over, setOver] = useState<number | null>(null);

  if (!columns.data || !items) return <Loading error={columns.error ?? itemsError} />;
  const layout = columns.data;
  const names = new Map(projects.map((p) => [p.id, p.full_name]));

  // undefined: the dragged card cannot be dropped on this column.
  const targetIn = (column: Column) => {
    const card = items.find((i) => i.id === dragged.current);
    if (!card || projectId === null) return undefined;
    const manual_column_id = dropTarget(card, column, layout);
    return manual_column_id === undefined ? undefined : { card, manual_column_id };
  };

  const drop = (column: Column) => {
    const target = targetIn(column);
    dragged.current = null;
    setOver(null);
    if (!target) return;
    const { card, manual_column_id } = target;
    void action.run(async () => apply(await patchItem(card.id, { manual_column_id })));
  };

  return (
    <div className="flex flex-col gap-3">
      <ErrorAlert error={action.error ?? itemsError} />
      {query && (
        <p role="status" className="text-sm text-muted-foreground">
          Cards matching “{query}”: {items.filter((i) => matchesCard(i, query)).length}
        </p>
      )}
      <Scroller>
        {layout.map((column) => {
          const matching = items.filter(
            (i) => columnFor(i, layout)?.id === column.id && matchesCard(i, query),
          );
          // A search must show every hit, however old.
          const cards = visibleCards(matching, column, allDone || query !== "");
          const hidden = matching.length - cards.length;
          const status = column.statuses[0];
          const tone = status && TONE_CLASSES[STATUS_TONE[status]];
          return (
            <section
              key={column.id}
              aria-label={column.name}
              className={cn(
                "flex min-h-0 snap-start flex-col gap-2 rounded-xl p-2",
                tone?.soft ?? "bg-muted",
                over === column.id && "ring-2 ring-inset ring-ring",
              )}
              onDragOver={(e) => {
                e.preventDefault();
                setOver(targetIn(column) ? column.id : null);
              }}
              onDragLeave={(e) => {
                if (!e.currentTarget.contains(e.relatedTarget as Node | null)) setOver(null);
              }}
              onDragEnd={() => setOver(null)}
              onDrop={(e) => {
                e.preventDefault();
                drop(column);
              }}
            >
              <h2 className="flex items-center gap-2 px-1 pt-1 text-sm font-semibold">
                <span className={cn("size-2 rounded-full", tone?.dot ?? "bg-muted-foreground")} aria-hidden />
                <span className="truncate" title={column.name}>{column.name}</span>
                <Badge variant="outline" className="bg-card">{matching.length}</Badge>
              </h2>
              <ScrollArea className="min-h-0 flex-1">
                <div className="flex flex-col gap-2 p-1 pr-2">
                  {cards.map((card) => (
                    <div
                      key={card.id}
                      onDragStart={() => {
                        dragged.current = card.id;
                      }}
                    >
                      <ItemCard
                        item={card}
                        column={column}
                        project={projectId === null ? names.get(card.project_id) : undefined}
                        draggable={projectId !== null && card.status === "todo"}
                        onChange={apply}
                      />
                    </div>
                  ))}
                  {(hidden > 0 || (allDone && column.statuses.join() === "done")) && (
                    <Button variant="ghost" size="sm" className="shrink-0" onClick={() => setAllDone(!allDone)}>
                      {hidden > 0 ? `Show all ${matching.length}` : "Show fewer"}
                    </Button>
                  )}
                </div>
              </ScrollArea>
            </section>
          );
        })}
      </Scroller>
    </div>
  );
}

/** Columns share the width and only scroll sideways, with buttons, when they cannot fit. */
function Scroller({ children }: { children: ReactNode }) {
  const node = useRef<HTMLDivElement>(null);
  const [more, setMore] = useState({ left: false, right: false });
  const measure = useCallback(() => {
    const el = node.current;
    if (!el) return;
    const left = el.scrollLeft > 1;
    const right = el.scrollLeft + el.clientWidth < el.scrollWidth - 1;
    setMore((m) => (m.left === left && m.right === right ? m : { left, right }));
  }, []);
  useEffect(() => {
    if (!node.current) return;
    const observer = new ResizeObserver(measure);
    observer.observe(node.current);
    return () => observer.disconnect();
  }, [measure]);
  const scroll = (by: -1 | 1) =>
    node.current?.scrollBy({ left: by * node.current.clientWidth * 0.8, behavior: "smooth" });

  return (
    <div className="flex h-[calc(100dvh-13rem)] min-h-96 flex-col gap-2">
      {(more.left || more.right) && (
        <div className="flex items-center justify-end gap-2">
          <span className="text-xs text-muted-foreground">More columns</span>
          <Button variant="outline" size="icon" className="size-8" aria-label="Scroll columns left"
            disabled={!more.left} onClick={() => scroll(-1)}>
            <ChevronLeft aria-hidden />
          </Button>
          <Button variant="outline" size="icon" className="size-8" aria-label="Scroll columns right"
            disabled={!more.right} onClick={() => scroll(1)}>
            <ChevronRight aria-hidden />
          </Button>
        </div>
      )}
      <ScrollArea
        orientation="horizontal"
        className="min-h-0 flex-1"
        viewportProps={{
          ref: node,
          onScroll: measure,
          // The grid takes the viewport's size, not that of its columns.
          className: "snap-x snap-proximity [&>div]:!flex [&>div]:h-full",
        }}
      >
        <div className="grid min-w-0 flex-1 grid-flow-col grid-rows-1 auto-cols-[85%] gap-3 pb-3 sm:auto-cols-[minmax(11rem,1fr)]">
          {children}
        </div>
      </ScrollArea>
    </div>
  );
}
