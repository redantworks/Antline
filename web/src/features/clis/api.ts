import { command, request } from "@/lib/request";
import { arr } from "@/lib/schema";
import { cli, cliInstall, cliInstalls, cliTest, loginSession, type CLIName } from "@/lib/types";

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
const oauthPath = (name: CLIName, id?: string) =>
  `/clis/${encodeURIComponent(name)}/oauth${id ? `/${encodeURIComponent(id)}` : ""}`;
export const startOAuth = (name: CLIName, provider: string) =>
  request(loginSession, oauthPath(name), {
    method: "POST",
    body: provider ? { provider } : {},
    timeoutMs: SLOW,
  });
export const oauthStatus = (name: CLIName, id: string) => request(loginSession, oauthPath(name, id));
export const sendOAuthInput = (name: CLIName, id: string, input: string) =>
  command(`${oauthPath(name, id)}/input`, { method: "POST", body: { input } });
export const cancelOAuth = (name: CLIName, id: string) =>
  command(oauthPath(name, id), { method: "DELETE" });
export const logoutCli = (name: CLIName) =>
  request(cli, `/clis/${encodeURIComponent(name)}/logout`, { method: "POST", body: {}, timeoutMs: SLOW });
export const listInstalls = () => request(cliInstalls, "/clis/installs");
export const installCli = (name: CLIName) =>
  request(cliInstall, `/clis/${encodeURIComponent(name)}/install`, { method: "POST", body: {} });
export const testCli = (name: CLIName, model: string) =>
  request(cliTest, `/clis/${encodeURIComponent(name)}/test`, {
    method: "POST",
    body: model ? { model } : {},
    timeoutMs: SLOW,
  });
