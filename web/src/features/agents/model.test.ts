import { expect, test } from "bun:test";
import {
  CUSTOM_CHOICE,
  DEFAULT_CHOICE,
  chosenModel,
  cliOptions,
  defaultCli,
  modelChoice,
  usesContributorMode,
} from "./model";
import type { CLI } from "@/lib/types";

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

test("Given a Muse contributor variant, then it is flagged, and nothing else", () => {
  expect(usesContributorMode("muse", "muse-a:contributor")).toBe(true);
  expect(usesContributorMode("muse", "muse-a")).toBe(false);
  expect(usesContributorMode("muse", "")).toBe(false);
  expect(usesContributorMode("opencode", "x/y:contributor")).toBe(false);
});

const cli = (name: string, status: CLI["status"]): CLI => ({
  name, status, path: "", manual_path: "", version: "", detail: "",
  models: [], isolated: true, checked_at: null,
});
const clis = [
  cli("claude", "not_logged_in"),
  cli("codex", "error"),
  cli("muse", "not_installed"),
  cli("agy", "ready"),
  cli("opencode", "ready"),
];
const values = (o: { value: string }[]) => o.map((x) => x.value);

test("Given mixed statuses, then only ready CLIs are offered", () => {
  expect(values(cliOptions(clis, ""))).toEqual(["agy", "opencode"]);
  expect(values(cliOptions(clis, "opencode"))).toEqual(["agy", "opencode"]);
});

test("Given a saved CLI that is not ready, then it is kept and labelled", () => {
  expect(cliOptions(clis, "claude")).toContainEqual({
    value: "claude",
    label: "claude (not logged in)",
  });
  expect(cliOptions(clis, "gone")).toContainEqual({ value: "gone", label: "gone (not detected)" });
  expect(cliOptions([], "claude")).toEqual([{ value: "claude", label: "claude (not detected)" }]);
});

test("Given a role agy cannot take, then agy is not offered or defaulted", () => {
  expect(values(cliOptions(clis, "", ["reviewer"]))).toEqual(["opencode"]);
  expect(values(cliOptions(clis, "agy", ["reviewer"]))).toEqual(["opencode"]);
  expect(defaultCli(clis, ["reviewer"])).toBe("opencode");
});

test("Given defaults, then the first ready CLI is picked, else none", () => {
  expect(defaultCli(clis)).toBe("agy");
  expect(defaultCli([cli("claude", "not_logged_in")])).toBe("");
  expect(defaultCli([])).toBe("");
});
