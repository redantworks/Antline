import { request } from "@/lib/request";
import { arr } from "@/lib/schema";
import { item, itemDetail, type Item } from "@/lib/types";

export const listItems = (projectId: number | null) =>
  request(arr(item), projectId === null ? "/items" : `/items?project_id=${projectId}`);
export const getItem = (id: number) => request(itemDetail, `/items/${id}`);
export const patchItem = (id: number, body: { manual_column_id?: number | null; agent_id?: number }) =>
  request(item, `/items/${id}`, { method: "PATCH", body });
export const itemAction = (
  id: number,
  action: Item["actions"][number],
  body: { head_sha?: string; note?: string } = {},
) => request(item, `/items/${id}/${action}`, { method: "POST", body });
