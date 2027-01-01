import { command, request } from "@/lib/request";
import { arr } from "@/lib/schema";
import { account, column, project, repo, type Column, type Project } from "@/lib/types";

export type ProjectPatch = Partial<
  Pick<
    Project,
    | "verify_commands"
    | "auto_process_from"
    | "auto_approval"
    | "auto_approval_external"
    | "daily_task_limit"
    | "daily_budget_usd"
    | "paused"
    | "skip_issues"
    | "skip_features"
    | "skip_pulls"
  >
>;

export type ColumnInput = Pick<Column, "name" | "statuses"> & { id?: number };

export const listProjects = () => request(arr(project), "/projects");
export const listAccounts = () => request(arr(account), "/github/installations");
export const listRepos = (installation: number) =>
  request(arr(repo), `/github/installations/${installation}/repos`);
export const createProject = (installation_id: number, repo_id: number) =>
  request(project, "/projects", { method: "POST", body: { installation_id, repo_id } });
export const updateProject = (id: number, patch: ProjectPatch) =>
  request(project, `/projects/${id}`, { method: "PATCH", body: patch });
export const deleteProject = (id: number) => command(`/projects/${id}`, { method: "DELETE" });
export const listColumns = (id: number) => request(arr(column), `/projects/${id}/columns`);
export const saveColumns = (id: number, columns: ColumnInput[]) =>
  request(arr(column), `/projects/${id}/columns`, { method: "PUT", body: { columns } });
