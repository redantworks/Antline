import { useRef } from "react";
import { Link, useSearchParams } from "react-router-dom";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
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

  if (!columns.data || !items) return <Loading error={columns.error ?? itemsError} />;
  const layout = columns.data;
  const names = new Map(projects.map((p) => [p.id, p.full_name]));

  const drop = (column: Column) => {
    const card = items.find((i) => i.id === dragged.current);
    dragged.current = null;
    if (!card || projectId === null) return;
    const manual_column_id = dropTarget(card, column, layout);
    if (manual_column_id === undefined) return;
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
      <div className="flex items-start gap-4 overflow-x-auto pb-2">
        {layout.map((column) => {
          const cards = items.filter(
            (i) => columnFor(i, layout)?.id === column.id && matchesCard(i, query),
          );
          const status = column.statuses[0];
          const tone = status && TONE_CLASSES[STATUS_TONE[status]];
          return (
            <section
              key={column.id}
              aria-label={column.name}
              className={cn(
                "flex min-h-64 w-72 shrink-0 flex-col gap-3 rounded-xl p-3",
                tone?.soft ?? "bg-muted",
              )}
              onDragOver={(e) => e.preventDefault()}
              onDrop={(e) => {
                e.preventDefault();
                drop(column);
              }}
            >
              <h2 className="flex items-center gap-2 px-1 text-sm font-semibold">
                <span className={cn("size-2 rounded-full", tone?.dot ?? "bg-muted-foreground")} aria-hidden />
                {column.name}
                <Badge variant="outline" className="bg-card">{cards.length}</Badge>
              </h2>
              {cards.map((card) => (
                <div
                  key={card.id}
                  onDragStart={() => {
                    dragged.current = card.id;
                  }}
                >
                  <ItemCard
                    item={card}
                    project={projectId === null ? names.get(card.project_id) : undefined}
                    draggable={projectId !== null && card.status === "todo"}
                    onChange={apply}
                  />
                </div>
              ))}
            </section>
          );
        })}
      </div>
    </div>
  );
}
