import { expect, test } from "bun:test";
import { canInstall, installSource } from "./install";
import type { CLI, CLIInstall } from "@/lib/types";

const cli = { name: "codex", status: "not_installed", manual_path: "" } as CLI;
const recipe = {
  name: "codex",
  version: "1.0",
  supported: true,
  download: "https://vendor.example/codex.tgz",
  source: "https://vendor.example/docs",
  verification: "SHA-256",
} as CLIInstall;

test("Given an undetected CLI with a recipe, then Install is offered", () => {
  expect(canInstall(cli, recipe)).toBe(true);
});

test("Given it is installed, has a manual path, or has no recipe, then it is not", () => {
  expect(canInstall({ ...cli, status: "not_logged_in" }, recipe)).toBe(false);
  expect(canInstall({ ...cli, manual_path: "/x/codex" }, recipe)).toBe(false);
  expect(canInstall(cli, { ...recipe, supported: false })).toBe(false);
  expect(canInstall(cli, undefined)).toBe(false);
});

test("Given the confirmation, then it names the download and the check", () => {
  expect(installSource(recipe)).toContain("https://vendor.example/codex.tgz");
  expect(installSource(recipe)).toContain("SHA-256");
});
