import { useState } from "react";
import { Button } from "@/components/ui/button";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import {
  ErrorAlert,
  Loading,
  PageHeader,
  ProjectSelect,
  useProjectParam,
} from "@/components/common";
import { getActivity } from "@/features/activity/api";
import { listProjects } from "@/features/projects/api";
import { money, time } from "@/lib/format";
import { useAction, useLoad } from "@/lib/hooks";
import type { Activity, Project } from "@/lib/types";

export function ActivityPage() {
  const projects = useLoad("projects", listProjects);
  const { projectId, setProjectId } = useProjectParam();

  return (
    <div className="flex flex-col gap-6">
      <PageHeader title="Activity" description="Actions and cost history.">
        <ProjectSelect
          allowAll
          projects={projects.data ?? []}
          value={projectId}
          onChange={setProjectId}
        />
      </PageHeader>
      <ErrorAlert error={projects.error} />
      <ActivityList key={projectId ?? "all"} projectId={projectId} projects={projects.data ?? []} />
    </div>
  );
}

function ActivityList(props: { projectId: number | null; projects: Project[] }) {
  const first = useLoad(`activity:${props.projectId}`, () => getActivity(props.projectId, null));
  const [older, setOlder] = useState<{ entries: Activity[]; next: number | null } | null>(null);
  const action = useAction();

  if (!first.data) return <Loading error={first.error} />;
  const entries = [...first.data.entries, ...(older?.entries ?? [])];
  const next = older ? older.next : first.data.next_before;
  const names = new Map(props.projects.map((p) => [p.id, p.full_name]));

  return (
    <div className="flex flex-col gap-4">
      <p className="text-sm">
        Cost today: <span className="font-semibold">{money(first.data.cost_today_usd)}</span>
      </p>
      <ErrorAlert error={action.error} />
      {entries.length === 0 ? (
        <p className="text-sm text-muted-foreground">No activity yet.</p>
      ) : (
        <div className="rounded-xl border bg-card p-2 max-md:border-0 max-md:bg-transparent max-md:p-0">
        <Table className="max-md:block">
          <TableHeader className="max-md:hidden">
            <TableRow>
              <TableHead>Time</TableHead>
              <TableHead>Project</TableHead>
              <TableHead>Action</TableHead>
              <TableHead>Target</TableHead>
              <TableHead>Detail</TableHead>
              <TableHead>Cost</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody className="max-md:flex max-md:flex-col max-md:gap-3 max-md:[&_tr:last-child]:border">
            {entries.map((e) => (
              <TableRow key={e.id} className="max-md:grid max-md:grid-cols-[minmax(0,1fr)_auto] max-md:items-center max-md:rounded-xl max-md:border max-md:bg-card max-md:p-2">
                <TableCell className="whitespace-nowrap max-md:text-xs max-md:text-muted-foreground">{time(e.created_at)}</TableCell>
                <TableCell className="max-md:order-1 max-md:col-span-2 max-md:py-0.5 max-md:break-words max-md:empty:hidden">{names.get(e.project_id) ?? "—"}</TableCell>
                <TableCell className="max-md:order-1 max-md:col-span-2 max-md:py-0.5 max-md:break-words max-md:empty:hidden max-md:font-medium">{e.action}</TableCell>
                <TableCell className="max-md:order-1 max-md:col-span-2 max-md:py-0.5 max-md:break-words max-md:empty:hidden">{e.target}</TableCell>
                <TableCell className="break-all max-md:order-1 max-md:col-span-2 max-md:py-0.5 max-md:text-xs max-md:text-muted-foreground max-md:empty:hidden">{e.detail}</TableCell>
                <TableCell className="max-md:font-semibold">{money(e.cost_usd)}</TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
        </div>
      )}
      {next !== null && (
        <div>
          <Button
            variant="outline"
            disabled={action.busy}
            onClick={() =>
              void action.run(async () => {
                const page = await getActivity(props.projectId, next);
                setOlder({
                  entries: [...(older?.entries ?? []), ...page.entries],
                  next: page.next_before,
                });
              })
            }
          >
            Load older
          </Button>
        </div>
      )}
    </div>
  );
}
