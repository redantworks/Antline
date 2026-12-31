import type { ReactNode } from "react";
import { Link, Navigate, useSearchParams } from "react-router-dom";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import {
  ErrorAlert,
  Loading,
  PageHeader,
  ProjectSelect,
  useProjectParam,
} from "@/components/common";
import { TeamPanel } from "@/features/agents/TeamPanel";
import { AddProject } from "@/features/projects/AddProject";
import { VerifyForm } from "@/features/projects/VerifyForm";
import { addPath, addPending } from "@/features/projects/addIntent";
import { listProjects } from "@/features/projects/api";
import { GitHubPanel } from "@/features/settings/GitHubPanel";
import { getConnection } from "@/features/settings/api";
import { useAuth } from "@/lib/auth";
import { useLoad } from "@/lib/hooks";

function Step(props: { number: number; title: string; done: boolean; children: ReactNode }) {
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex flex-wrap items-center gap-3">
          <span
            className="flex size-8 shrink-0 items-center justify-center rounded-full bg-brand-soft text-sm text-brand-ink"
            aria-hidden
          >
            {props.number}
          </span>
          {props.title}
          {props.done && <Badge variant="done">Done</Badge>}
        </CardTitle>
      </CardHeader>
      <CardContent className="flex flex-col gap-3">{props.children}</CardContent>
    </Card>
  );
}

export function OnboardingPage() {
  const { user } = useAuth();
  const connection = useLoad("onboarding-connection", getConnection);
  const projects = useLoad("onboarding-projects", listProjects);
  const { projectId, setProjectId } = useProjectParam();
  const [params] = useSearchParams();

  if (addPending()) {
    return <Navigate to={addPath(params.get("install") === "requested")} replace />;
  }
  if (!connection.data || !projects.data) {
    return <Loading error={connection.error ?? projects.error} />;
  }
  const list = projects.data;
  const project = list.find((p) => p.id === (projectId ?? list[0]?.id));
  const connected = connection.data.connected && !connection.data.revoked;

  return (
    <div className="flex flex-col gap-6">
      <PageHeader title="Get started with Antline" description="Five steps to your first automated card." />
      {params.get("install") === "requested" && (
        <Alert>
          <AlertDescription>
            Installation requested. The organization appears below once an owner approves it.
          </AlertDescription>
        </Alert>
      )}
      <Step number={1} title="Sign in with Google" done>
        <p className="text-sm">Signed in as {user?.email}.</p>
      </Step>
      <Step number={2} title="Connect GitHub" done={connected}>
        <GitHubPanel onChange={() => void connection.reload()} />
      </Step>
      <Step number={3} title="Select a project" done={!!project}>
        {connected ? (
          <>
            {list.length > 0 && (
              <ProjectSelect projects={list} value={project?.id ?? null} onChange={setProjectId} />
            )}
            {project && <ErrorAlert error={project.access_error || null} />}
            <AddProject
              projects={list}
              onAdded={(p) => {
                projects.setData([...list, p]);
                setProjectId(p.id);
              }}
            />
          </>
        ) : (
          <p className="text-sm text-muted-foreground">Connect GitHub first.</p>
        )}
      </Step>
      <Step number={4} title="Build the agent team" done={!!project?.team_ready}>
        {project ? (
          <TeamPanel
            key={project.id}
            projectId={project.id}
            projects={list}
            onChange={() => void projects.reload()}
          />
        ) : (
          <p className="text-sm text-muted-foreground">Select a project first.</p>
        )}
      </Step>
      <Step number={5} title="Verification commands" done={!!project?.verify_commands.length}>
        {project ? (
          <VerifyForm
            key={project.id}
            project={project}
            onSaved={(p) => projects.setData(list.map((x) => (x.id === p.id ? p : x)))}
          />
        ) : (
          <p className="text-sm text-muted-foreground">Select a project first.</p>
        )}
      </Step>
      {project?.team_ready && (
        <div>
          <Button asChild>
            <Link to={`/board?project=${project.id}`}>Open the board</Link>
          </Button>
        </div>
      )}
    </div>
  );
}
