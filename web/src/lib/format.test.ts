import { expect, test } from "bun:test";
import { cliModel, runBy } from "./format";

test("a missing model is shown as the CLI default, not a dangling slash", () => {
  expect(cliModel("claude", "")).toBe("claude / default model");
  expect(cliModel("codex", "gpt-x")).toBe("codex / gpt-x");
});

test("Given a run without a CLI, then only its name is shown", () => {
  expect(runBy({ name: "Antline", cli: "", model: "" })).toBe("Antline");
  expect(runBy({ name: "Ann", cli: "claude", model: "" })).toBe("Ann (claude / default model)");
});
