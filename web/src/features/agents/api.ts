import { command, request } from "@/lib/request";
import { arr } from "@/lib/schema";
import { agent, type AgentInput } from "@/lib/types";

export const listAgents = (projectId: number) =>
  request(arr(agent), `/projects/${projectId}/agents`);
export const createAgent = (projectId: number, body: AgentInput) =>
  request(agent, `/projects/${projectId}/agents`, { method: "POST", body });
export const updateAgent = (id: number, body: Partial<AgentInput>) =>
  request(agent, `/agents/${id}`, { method: "PATCH", body });
export const deleteAgent = (id: number) => command(`/agents/${id}`, { method: "DELETE" });
