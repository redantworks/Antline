import { Link } from "react-router-dom";
import { Button } from "@/components/ui/button";
import { Loading, PageHeader, ProjectSelect, useProjectParam } from "@/components/common";
import { TeamPanel } from "@/features/agents/TeamPanel";
import { listProjects } from "@/features/projects/api";
import { useLoad } from "@/lib/hooks";

export function AgentsPage() {
  const projects = useLoad("projects", listProjects);
  const { projectId, setProjectId } = useProjectParam();

  if (!projects.data) return <Loading error={projects.error} />;
  const id = projectId ?? projects.data[0]?.id;

  return (
    <div className="flex flex-col gap-6">
      <PageHeader title="Agents" description="The agent team of a project.">
        <ProjectSelect projects={projects.data} value={id ?? null} onChange={setProjectId} />
      </PageHeader>
      {id === undefined ? (
        <div>
          <Button asChild>
            <Link to="/onboarding">Add your first project</Link>
          </Button>
        </div>
      ) : (
        <TeamPanel key={id} projectId={id} projects={projects.data} />
      )}
    </div>
  );
}
