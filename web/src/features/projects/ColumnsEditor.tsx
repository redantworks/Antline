import { useState } from "react";
import { ArrowDown, ArrowUp, Plus, Trash2 } from "lucide-react";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Input } from "@/components/ui/input";
import { Choice, ErrorAlert, Field, Loading } from "@/components/common";
import {
  PRESETS,
  STATUS_NAMES,
  assignStatus,
  moveColumn,
  removeColumn,
  type ColumnDraft,
} from "@/features/board/columns";
import { listColumns, saveColumns } from "@/features/projects/api";
import { useAction, useLoad } from "@/lib/hooks";
import { STATUSES, type Project } from "@/lib/types";

const toDraft = ({ name, statuses }: ColumnDraft): ColumnDraft => ({ name, statuses });

export function ColumnsEditor({ project, projects }: { project: Project; projects: Project[] }) {
  const loaded = useLoad(`columns:${project.id}`, () => listColumns(project.id));
  const [edited, setEdited] = useState<ColumnDraft[] | null>(null);
  const [removing, setRemoving] = useState<number | null>(null);
  const [target, setTarget] = useState("");
  const action = useAction();

  if (!loaded.data) return <Loading error={loaded.error} />;
  const columns: ColumnDraft[] =
    edited ?? loaded.data.map(({ id, name, statuses }) => ({ id, name, statuses }));
  const names = columns.map((c, i) => ({ value: String(i), label: c.name || `Column ${i + 1}` }));
  const others = projects.filter((p) => p.id !== project.id);

  const remove = (index: number) => {
    if (columns[index]?.statuses.length) {
      setTarget("");
      setRemoving(index);
    } else {
      setEdited(removeColumn(columns, index, null));
    }
  };

  return (
    <div className="flex flex-col gap-4">
      <ErrorAlert error={action.error} />
      <div className="flex flex-wrap items-center gap-2">
        {(["Full", "Simple"] as const).map((preset) => (
          <Button key={preset} variant="outline" size="sm" onClick={() => setEdited(PRESETS[preset])}>
            {preset} preset
          </Button>
        ))}
        {others.length > 0 && (
          <div className="w-full sm:w-64">
            <Choice
              label="Copy columns from project"
              placeholder="Copy from project…"
              value=""
              onChange={(v) =>
                void action.run(async () => {
                  setEdited((await listColumns(Number(v))).map(toDraft));
                })
              }
              options={others.map((p) => ({ value: String(p.id), label: p.full_name }))}
            />
          </div>
        )}
      </div>

      {columns.map((c, i) => (
        <div key={c.id ?? `new-${i}`} className="flex flex-wrap items-center gap-2">
          <Input
            aria-label={`Name of column ${i + 1}`}
            className="min-w-40 max-w-56 flex-1 max-md:min-w-24"
            value={c.name}
            onChange={(e) =>
              setEdited(columns.map((x, j) => (j === i ? { ...x, name: e.target.value } : x)))
            }
          />
          <Button
            variant="ghost"
            size="icon"
            aria-label="Move up"
            disabled={i === 0}
            onClick={() => setEdited(moveColumn(columns, i, -1))}
          >
            <ArrowUp aria-hidden />
          </Button>
          <Button
            variant="ghost"
            size="icon"
            aria-label="Move down"
            disabled={i === columns.length - 1}
            onClick={() => setEdited(moveColumn(columns, i, 1))}
          >
            <ArrowDown aria-hidden />
          </Button>
          <Button
            variant="ghost"
            size="icon"
            aria-label="Delete column"
            disabled={columns.length === 1}
            onClick={() => remove(i)}
          >
            <Trash2 aria-hidden />
          </Button>
          {c.statuses.length === 0 && (
            <span className="text-xs text-muted-foreground">Manual column</span>
          )}
        </div>
      ))}
      <div>
        <Button
          variant="outline"
          size="sm"
          onClick={() => setEdited([...columns, { name: "New column", statuses: [] }])}
        >
          <Plus aria-hidden />
          Add column
        </Button>
      </div>

      <div className="grid gap-3 md:grid-cols-3 xl:grid-cols-2">
        {STATUSES.map((s) => (
          <Field key={s} label={`${STATUS_NAMES[s]} cards show in`}>
            {(id) => (
              <Choice
                id={id}
                value={String(columns.findIndex((c) => c.statuses.includes(s)))}
                onChange={(v) => setEdited(assignStatus(columns, s, Number(v)))}
                options={names}
              />
            )}
          </Field>
        ))}
      </div>
      <div>
        <Button
          disabled={!edited || action.busy || columns.some((c) => !c.name.trim())}
          onClick={() =>
            void action.run(async () => {
              loaded.setData(await saveColumns(project.id, columns));
              setEdited(null);
            })
          }
        >
          Save board layout
        </Button>
      </div>

      <Dialog open={removing !== null} onOpenChange={(open) => !open && setRemoving(null)}>
        <DialogContent>
          <DialogHeader>
            <DialogTitle>Delete column</DialogTitle>
            <DialogDescription>
              Choose where its statuses go, so that no card disappears.
            </DialogDescription>
          </DialogHeader>
          <Choice
            label="Target column"
            value={target}
            onChange={setTarget}
            options={names.filter((n) => n.value !== String(removing))}
          />
          <DialogFooter>
            <Button
              disabled={!target}
              onClick={() => {
                if (removing !== null) {
                  setEdited(removeColumn(columns, removing, Number(target)));
                }
                setRemoving(null);
              }}
            >
              Move and delete
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
