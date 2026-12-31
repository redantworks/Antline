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
        <div className="rounded-xl border bg-card p-2">
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>Time</TableHead>
              <TableHead>Project</TableHead>
              <TableHead>Action</TableHead>
              <TableHead>Target</TableHead>
              <TableHead>Detail</TableHead>
              <TableHead>Cost</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {entries.map((e) => (
              <TableRow key={e.id}>
                <TableCell className="whitespace-nowrap">{time(e.created_at)}</TableCell>
                <TableCell>{names.get(e.project_id) ?? "—"}</TableCell>
                <TableCell>{e.action}</TableCell>
                <TableCell>{e.target}</TableCell>
                <TableCell className="break-all">{e.detail}</TableCell>
                <TableCell>{money(e.cost_usd)}</TableCell>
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
