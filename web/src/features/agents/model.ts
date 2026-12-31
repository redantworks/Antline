import { supportsRoles } from "./team";
import type { CLI, CLIName, Role } from "@/lib/types";

// Values of the model dropdown. Radix has no empty item value, and no model
// name contains a space.
export const DEFAULT_CHOICE = "cli default";
export const CUSTOM_CHOICE = "custom model";

/** What the dropdown shows. A saved model that is not listed is a custom one. */
export function modelChoice(value: string, models: string[], custom: boolean): string {
  if (custom || (value && !models.includes(value))) return CUSTOM_CHOICE;
  return value || DEFAULT_CHOICE;
}

/** The model after picking a choice. "Custom…" starts from the current one. */
export function chosenModel(choice: string, current: string): string {
  if (choice === CUSTOM_CHOICE) return current;
  return choice === DEFAULT_CHOICE ? "" : choice;
}

/** Muse's "<id>:contributor" variants let Meta train on what is sent. */
export function usesContributorMode(cli: string, model: string): boolean {
  return cli === "muse" && model.endsWith(":contributor");
}

const usable = (clis: CLI[], roles: Role[]) =>
  clis.filter((c) => c.status === "ready" && supportsRoles(c.name, roles));

/**
 * The ready CLIs. A saved one that is no longer ready stays, labelled, so the
 * dropdown is never blank and never switches by itself.
 */
export function cliOptions(clis: CLI[], current: CLIName, roles: Role[] = []) {
  const options = usable(clis, roles).map((c) => ({ value: c.name, label: c.name }));
  if (current && !options.some((o) => o.value === current)) {
    const status = clis.find((c) => c.name === current)?.status ?? "not_detected";
    // A ready CLI is only left out when it cannot take these roles.
    if (status !== "ready") {
      options.push({ value: current, label: `${current} (${status.replaceAll("_", " ")})` });
    }
  }
  return options;
}

/** The first ready CLI that can take the roles, "" if there is none. */
export function defaultCli(clis: CLI[], roles: Role[] = []): CLIName {
  return usable(clis, roles)[0]?.name ?? "";
}
