import { expect, test } from "bun:test";
import { cliModel } from "./format";

test("a missing model is shown as the CLI default, not a dangling slash", () => {
  expect(cliModel("claude", "")).toBe("claude / default model");
  expect(cliModel("codex", "gpt-x")).toBe("codex / gpt-x");
});
