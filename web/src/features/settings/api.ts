import { command, request } from "@/lib/request";
import { connection, githubApp, manifest, notifyView, settings } from "@/lib/types";
import type { toPayload } from "@/features/settings/notify";
import type { Limits } from "@/components/LimitsForm";

export const getConnection = () => request(connection, "/github/connection");
export const getApp = () => request(githubApp, "/github/app");
export const createManifest = (organization: string) =>
  request(manifest, "/github/app/manifest", {
    method: "POST",
    body: organization ? { organization } : {},
  });
export const disconnect = () => command("/github/connection", { method: "DELETE" });
export const getSettings = () => request(settings, "/settings");
export const saveLimits = (body: Limits) =>
  request(settings, "/settings", { method: "PATCH", body });
export const setPaused = (paused: boolean) =>
  request(settings, "/settings/pause", { method: "POST", body: { paused } });
export const getNotify = () => request(notifyView, "/settings/notifications");
export const saveNotify = (body: ReturnType<typeof toPayload>) =>
  request(notifyView, "/settings/notifications", { method: "PUT", body });
// A test retries on the server, which can outlast the default timeout.
export const testNotify = (channel: "telegram" | "webhook") =>
  command("/settings/notifications/test", { method: "POST", body: { channel }, timeoutMs: 45_000 });
