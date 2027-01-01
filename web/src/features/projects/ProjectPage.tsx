import { Plus } from "lucide-react";
import { useSearchParams } from "react-router-dom";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyTitle,
} from "@/components/ui/empty";
import {
  Choice,
  Confirm,
  ErrorAlert,
  Field,
  Loading,
  PageHeader,
  ProjectSelect,
  useProjectParam,
} from "@/components/common";
import { LimitsForm } from "@/components/LimitsForm";
import { Toggle } from "@/components/Toggle";
import { listAgents } from "@/features/agents/api";
import { AddProjectDialog } from "@/features/projects/AddProjectDialog";
import { ColumnsEditor } from "@/features/projects/ColumnsEditor";
import { VerifyForm } from "@/features/projects/VerifyForm";
import {
  deleteProject,
  listProjects,
  updateProject,
  type ProjectPatch,
} from "@/features/projects/api";
import { useAction, useLoad } from "@/lib/hooks";
import type { Project } from "@/lib/types";

export function ProjectPage() {
  const projects = useLoad("projects", listProjects);
  const { projectId, setProjectId } = useProjectParam();
  const [params, setParams] = useSearchParams();

  if (!projects.data) return <Loading error={projects.error} />;
  const list = projects.data;
  const project = list.find((p) => p.id === (projectId ?? list[0]?.id));
  // One update: consecutive setParams calls would overwrite each other.
  const setDialog = (open: boolean, select?: number) =>
    setParams(
      (current) => {
        const out = new URLSearchParams(current);
        out.delete("install");
        if (open) out.set("add", "1");
        else out.delete("add");
        if (select !== undefined) out.set("project", String(select));
        return out;
      },
      { replace: true },
    );
  const addButton = (
    <Button onClick={() => setDialog(true)}>
      <Plus aria-hidden />
      Add project
    </Button>
  );

  return (
    <div className="flex flex-col gap-6">
      <PageHeader title="Project" description="Approval, board, verification and limits.">
        {list.length > 0 && (
          <>
            <ProjectSelect projects={list} value={project?.id ?? null} onChange={setProjectId} />
            {addButton}
          </>
        )}
      </PageHeader>
      {project?.access_error && (
        <ErrorAlert
          error={`Work on ${project.full_name} is stopped: ${project.access_error}. If the app was reinstalled, open Add project and select that organization to reconnect.`}
        />
      )}
      {list.length === 0 && (
        <Card>
          <Empty>
            <EmptyHeader>
              <EmptyTitle>No projects yet</EmptyTitle>
              <EmptyDescription>Add a GitHub repository to start.</EmptyDescription>
            </EmptyHeader>
            <EmptyContent>{addButton}</EmptyContent>
          </Empty>
        </Card>
      )}
      <AddProjectDialog
        open={params.get("add") === "1"}
        installRequested={params.get("install") === "requested"}
        projects={list}
        onClose={() => {
          setDialog(false);
          // Listing repositories can reconnect a reinstalled project.
          void projects.reload();
        }}
        onAdded={(p) => {
          projects.setData([...list, p]);
          setDialog(false, p.id);
        }}
      />
      {project && (
        <ProjectSettings
          key={project.id}
          project={project}
          projects={list}
          onSaved={(p) => projects.setData(list.map((x) => (x.id === p.id ? p : x)))}
          onDeleted={() => {
            projects.setData(list.filter((x) => x.id !== project.id));
            setProjectId(null);
          }}
        />
      )}
    </div>
  );
}

function ProjectSettings(props: {
  project: Project;
  projects: Project[];
  onSaved: (p: Project) => void;
  onDeleted: () => void;
}) {
  const { project } = props;
  const agents = useLoad(`agents:${project.id}`, () => listAgents(project.id));
  const action = useAction();
  const hasReviewer = !!agents.data?.some((a) => a.enabled && a.roles.includes("reviewer"));
  const patch = (p: ProjectPatch) =>
    void action.run(async () => props.onSaved(await updateProject(project.id, p)));

  return (
    <>
      <ErrorAlert error={action.error ?? agents.error} />
      <div className="grid items-start gap-6 xl:grid-cols-2">
        <div className="flex min-w-0 flex-col gap-6">
          <Card>
            <CardHeader>
              <CardTitle>Automation</CardTitle>
            </CardHeader>
            <CardContent className="flex flex-col gap-5">
              <Toggle
                label="Paused"
                hint="No new work is started for this project."
                checked={project.paused}
                disabled={action.busy}
                onChange={(paused) => patch({ paused })}
              />
              <Toggle
                label="Issues"
                hint="Process issues that are not labeled as a feature request."
                checked={!project.skip_issues}
                disabled={action.busy}
                onChange={(v) => patch({ skip_issues: !v })}
              />
              <Toggle
                label="Feature requests"
                hint="Process issues labeled enhancement, feature or feature request."
                checked={!project.skip_features}
                disabled={action.busy}
                onChange={(v) => patch({ skip_features: !v })}
              />
              <Toggle
                label="Pull requests"
                hint="Review pull requests not made by Antline."
                checked={!project.skip_pulls}
                disabled={action.busy}
                onChange={(v) => patch({ skip_pulls: !v })}
              />
              <Field
                label="Auto-process from"
                hint={
                  project.auto_process_from === "everyone"
                    ? "Warning: on a public repository anyone can spend your quota and try to inject instructions."
                    : "Issues and PRs from others wait in Todo until you click Process."
                }
              >
                {(id) => (
                  <Choice
                    id={id}
                    value={project.auto_process_from}
                    disabled={action.busy}
                    onChange={(auto_process_from) => patch({ auto_process_from })}
                    options={[
                      { value: "collaborators", label: "Collaborators only" },
                      { value: "everyone", label: "Everyone" },
                    ]}
                  />
                )}
              </Field>
              <Toggle
                label="Auto approval"
                hint={
                  hasReviewer
                    ? "Pull requests made by Antline that pass review are merged without waiting for you."
                    : "Needs an enabled reviewer in the agent team."
                }
                checked={project.auto_approval}
                disabled={action.busy || (!hasReviewer && !project.auto_approval)}
                onChange={(v) =>
                  patch(v ? { auto_approval: v } : { auto_approval: v, auto_approval_external: v })
                }
              />
              <Toggle
                label="Auto approval for external pull requests"
                hint="Also merges pull requests not made by Antline, including forks. Requires auto approval."
                checked={project.auto_approval_external}
                disabled={action.busy || !project.auto_approval}
                onChange={(auto_approval_external) => patch({ auto_approval_external })}
              />
            </CardContent>
          </Card>
          <Card>
            <CardHeader>
              <CardTitle>Verification</CardTitle>
            </CardHeader>
            <CardContent>
              <VerifyForm project={project} onSaved={props.onSaved} />
            </CardContent>
          </Card>
          <Card>
            <CardHeader>
              <CardTitle>Limits</CardTitle>
            </CardHeader>
            <CardContent>
              <LimitsForm
                value={project}
                onSave={async (v) => props.onSaved(await updateProject(project.id, v))}
              />
            </CardContent>
          </Card>
        </div>
        <Card className="min-w-0">
          <CardHeader>
            <CardTitle>Board columns</CardTitle>
          </CardHeader>
          <CardContent>
            <ColumnsEditor project={project} projects={props.projects} />
          </CardContent>
        </Card>
      </div>
      <div className="flex justify-end border-t pt-6">
        <Confirm
          trigger={
            <Button variant="destructive" disabled={action.busy}>
              Delete project
            </Button>
          }
          title={`Delete ${project.full_name}?`}
          description="Its cards, agent team and history are removed. The GitHub repository is not touched."
          action="Delete project"
          onConfirm={() =>
            void action.run(async () => {
              await deleteProject(project.id);
              props.onDeleted();
            })
          }
        />
      </div>
    </>
  );
}
