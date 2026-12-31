// Team rules from PRD section 6.
import { ROLES, type AgentInput, type Role } from "@/lib/types";

export const PRESETS: Record<"Duo" | "Trio" | "Full", { name: string; roles: Role[] }[]> = {
  Duo: [
    { name: "Lead", roles: ["orchestrator", "reviewer"] },
    { name: "Builder", roles: ["bug_fixer", "feature_builder"] },
  ],
  Trio: [
    { name: "Orchestrator", roles: ["orchestrator"] },
    { name: "Implementer", roles: ["bug_fixer", "feature_builder"] },
    { name: "Reviewer", roles: ["reviewer"] },
  ],
  Full: [
    { name: "Orchestrator", roles: ["orchestrator"] },
    { name: "Bug fixer", roles: ["bug_fixer"] },
    { name: "Feature builder", roles: ["feature_builder"] },
    { name: "Reviewer", roles: ["reviewer"] },
  ],
};

// agy has no read-only mode, so it cannot plan or review (the server enforces it).
export const rolesFor = (cli: string): readonly Role[] =>
  cli === "agy" ? ["bug_fixer", "feature_builder"] : ROLES;
export const supportsRoles = (cli: string, roles: Role[]) =>
  roles.every((r) => rolesFor(cli).includes(r));

type Member = Pick<AgentInput, "roles" | "enabled" | "cli" | "model">;

export function teamWarnings(agents: Member[]): string[] {
  const active = agents.filter((a) => a.enabled);
  const has = (...roles: Role[]) => active.filter((a) => roles.some((r) => a.roles.includes(r)));
  const implementers = has("bug_fixer", "feature_builder");
  const reviewers = has("reviewer");
  const out: string[] = [];
  if (has("orchestrator").length === 0) out.push("Add an orchestrator: no work can be planned.");
  if (implementers.length === 0) out.push("Add a bug fixer or feature builder.");
  if (reviewers.length === 0) {
    out.push("Without a reviewer, a human reviews every pull request.");
  } else if (
    reviewers.every((r) => implementers.some((i) => i.cli === r.cli && i.model === r.model))
  ) {
    out.push("Consider a reviewer with a different CLI or model than the implementer.");
  }
  return out;
}
