import { request } from "@/lib/request";
import { arr } from "@/lib/schema";
import { cli, cliTest, type CLIName } from "@/lib/types";

// Scans, logins and tests run a CLI and can take much longer than a normal call.
const SLOW = 5 * 60_000;

export interface Credential {
  method: "token" | "api_key" | "import";
  secret: string;
}

export const listClis = () => request(arr(cli), "/clis");
export const scanClis = () =>
  request(arr(cli), "/clis/scan", { method: "POST", body: {}, timeoutMs: SLOW });
export const setCliPath = (name: CLIName, manual_path: string) =>
  request(cli, `/clis/${encodeURIComponent(name)}`, { method: "PATCH", body: { manual_path }, timeoutMs: SLOW });
export const loginCli = (name: CLIName, body: Credential) =>
  request(cli, `/clis/${encodeURIComponent(name)}/login`, { method: "POST", body, timeoutMs: SLOW });
export const logoutCli = (name: CLIName) =>
  request(cli, `/clis/${encodeURIComponent(name)}/logout`, { method: "POST", body: {}, timeoutMs: SLOW });
export const testCli = (name: CLIName, model: string) =>
  request(cliTest, `/clis/${encodeURIComponent(name)}/test`, {
    method: "POST",
    body: model ? { model } : {},
    timeoutMs: SLOW,
  });
