import { expect, test } from "bun:test";
import { PRESETS, rolesFor, supportsRoles, teamWarnings } from "./team";

const build = (model: string) =>
  PRESETS.Duo.map((p, i) => ({
    roles: p.roles,
    enabled: true,
    cli: "claude" as const,
    model: i === 0 ? model : "a",
  }));

test("Given an empty team, then orchestrator, implementer and reviewer are flagged", () => {
  expect(teamWarnings([])).toHaveLength(3);
});

test("Given a Duo with different models, then there is no warning", () => {
  expect(teamWarnings(build("b"))).toEqual([]);
});

test("Given a reviewer equal to the implementer, then another model is suggested", () => {
  expect(teamWarnings(build("a"))[0]).toContain("different CLI or model");
});

test("Given disabled agents, then they do not count", () => {
  expect(teamWarnings(build("b").map((a) => ({ ...a, enabled: false })))).toHaveLength(3);
});

test("Given agy, then it cannot be an orchestrator or reviewer", () => {
  expect(rolesFor("agy")).toEqual(["bug_fixer", "feature_builder"]);
  expect(supportsRoles("agy", ["reviewer"])).toBe(false);
  expect(supportsRoles("claude", ["orchestrator", "reviewer"])).toBe(true);
});
