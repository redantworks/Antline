import type { CLI, CLIInstall } from "@/lib/types";

export interface InstallReport {
  available: boolean;
  clis: CLIInstall[];
}

/** Why an undetected CLI cannot be installed, or was installed to no effect.
 * null when there is nothing to explain, or the report is still loading. */
export function installNotice(
  cli: CLI,
  report: InstallReport | null,
  loadError: string | null,
): { title: string; text: string } | null {
  if (cli.status !== "not_installed") return null;
  if (!report) {
    return loadError ? { title: "Cannot check the installer", text: loadError } : null;
  }
  if (!report.available) {
    return {
      title: "Installer service is not running",
      text: 'Install from the web is off. Start it on the server with "systemctl enable --now antline-installer.socket antline-installer.service", then reload this page. In development, see "Install" in the README.',
    };
  }
  const install = report.clis.find((i) => i.name === cli.name);
  if (!install) {
    return {
      title: "No install recipe",
      text: `The installer service does not list ${cli.name}. It may be an older version: restart antline-installer.service.`,
    };
  }
  if (install.installed && install.state !== "running" && !cli.manual_path) {
    return {
      title: "Installed but not detected",
      text: `The installer has version ${install.installed}. Run Scan; if it is still missing, restart the agent runner with the same ANTLINE_CLI_DIR as the installer.`,
    };
  }
  return null;
}

/** Install is offered only for a CLI the server did not find. A manual path
 * would keep hiding the new program, so it has to be cleared first. */
export function canInstall(cli: CLI, install: CLIInstall | undefined): boolean {
  return cli.status === "not_installed" && !cli.manual_path && !!install?.supported;
}

/** Update replaces the installer's own version with the pinned one. It is not
 * offered when another copy is the one detected, because that copy would stay. */
export function canUpdate(cli: CLI, install: CLIInstall | undefined): boolean {
  if (!install?.supported || !install.installed || install.state === "running") return false;
  if (cli.status === "not_installed" || cli.manual_path) return false;
  return install.installed !== install.version && cli.version.includes(install.installed);
}

export function installSource(install: CLIInstall): string {
  return `${install.name} ${install.version} is downloaded from ${install.download} and checked against a pinned ${install.verification}. Vendor documentation: ${install.source}. It applies to every account on this server.`;
}
