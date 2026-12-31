import { request } from "@/lib/request";
import { activityPage } from "@/lib/types";

export function getActivity(projectId: number | null, before: number | null, limit = 50) {
  const query = new URLSearchParams({ limit: String(limit) });
  if (projectId !== null) query.set("project_id", String(projectId));
  if (before !== null) query.set("before", String(before));
  return request(activityPage, `/activity?${query}`);
}
