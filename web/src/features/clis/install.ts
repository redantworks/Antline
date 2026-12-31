import type { CLI, CLIInstall } from "@/lib/types";

/** Install is offered only for a CLI the server did not find. A manual path
 * would keep hiding the new program, so it has to be cleared first. */
export function canInstall(cli: CLI, install: CLIInstall | undefined): boolean {
  return cli.status === "not_installed" && !cli.manual_path && !!install?.supported;
}

export function installSource(install: CLIInstall): string {
  return `${install.name} ${install.version} is downloaded from ${install.download} and checked against a pinned ${install.verification}. Vendor documentation: ${install.source}. It applies to every account on this server.`;
}
