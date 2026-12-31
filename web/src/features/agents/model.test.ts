import { expect, test } from "bun:test";
import { CUSTOM_CHOICE, DEFAULT_CHOICE, chosenModel, modelChoice } from "./model";

const models = ["opus", "sonnet"];

test("Given no model, then CLI default is shown, also with an empty list", () => {
  expect(modelChoice("", models, false)).toBe(DEFAULT_CHOICE);
  expect(modelChoice("", [], false)).toBe(DEFAULT_CHOICE);
});

test("Given a listed model, then it is selected", () => {
  expect(modelChoice("opus", models, false)).toBe("opus");
});

test("Given a saved model that is not listed, then Custom is shown, never blank", () => {
  expect(modelChoice("claude-opus-4-1", models, false)).toBe(CUSTOM_CHOICE);
  expect(modelChoice("opus", [], false)).toBe(CUSTOM_CHOICE);
});

test("Given Custom was picked, then it stays while the typed name matches a listed one", () => {
  expect(modelChoice("opus", models, true)).toBe(CUSTOM_CHOICE);
});

test("Given a choice, then it maps to the stored model", () => {
  expect(chosenModel(DEFAULT_CHOICE, "opus")).toBe("");
  expect(chosenModel("sonnet", "opus")).toBe("sonnet");
  expect(chosenModel(CUSTOM_CHOICE, "opus")).toBe("opus");
});
