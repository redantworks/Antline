import { expect, test } from "bun:test";
import { canInstall, canUpdate, installNotice, installSource } from "./install";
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

const report = { available: true, clis: [recipe] };

test("Given the installer is unreachable, then it says how to start it", () => {
  const notice = installNotice(cli, { available: false, clis: [] }, null);
  expect(notice?.text).toContain("systemctl enable --now antline-installer.socket antline-installer.service");
});

test("Given the request failed, then the error is shown, and nothing while loading", () => {
  expect(installNotice(cli, null, "boom")?.text).toBe("boom");
  expect(installNotice(cli, null, null)).toBeNull();
});

test("Given the CLI is missing from the report, then it is not silent", () => {
  expect(installNotice(cli, { available: true, clis: [] }, null)?.title).toBe("No install recipe");
});

test("Given it was installed but is not detected, then it says so", () => {
  const done = { available: true, clis: [{ ...recipe, installed: "1.0", state: "done" as const }] };
  expect(installNotice(cli, done, null)?.title).toBe("Installed but not detected");
});

test("Given a detected CLI or an offered install, then there is no notice", () => {
  expect(installNotice({ ...cli, status: "ready" }, { available: false, clis: [] }, null)).toBeNull();
  expect(installNotice(cli, report, null)).toBeNull();
});

const managed = { ...cli, status: "ready" as const, version: "codex-cli 0.9" };
const newer = { ...recipe, installed: "0.9", state: "idle" as const };

test("Given an older managed version in use, then Update is offered", () => {
  expect(canUpdate(managed, newer)).toBe(true);
  expect(canUpdate(managed, { ...newer, state: "failed" })).toBe(true);
});

test("Given nothing to update, or an update that would not take effect, then it is not", () => {
  expect(canUpdate(managed, { ...newer, installed: "1.0" })).toBe(false);
  expect(canUpdate(managed, { ...newer, installed: "" })).toBe(false);
  expect(canUpdate(managed, { ...newer, supported: false })).toBe(false);
  expect(canUpdate(managed, { ...newer, state: "running" })).toBe(false);
  expect(canUpdate({ ...managed, manual_path: "/x/codex" }, newer)).toBe(false);
  expect(canUpdate({ ...managed, version: "codex-cli 2.0" }, newer)).toBe(false);
  expect(canUpdate({ ...managed, status: "not_installed" }, newer)).toBe(false);
  expect(canUpdate(managed, undefined)).toBe(false);
});
