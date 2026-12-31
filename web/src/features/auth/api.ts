import { api } from "@/lib/api";

const BASE = import.meta.env.VITE_API_URL ?? "";

// URL that starts a login with the external provider (Google / generic OIDC).
export function ssoLoginURL(): string {
  return `${BASE}/api/v1/auth/oidc/login`;
}

export interface UploadedAsset {
  key: string;
  url: string;
  type: string;
  size: number;
}

export function uploadAsset(type: string, file: File) {
  const form = new FormData();
  form.set("type", type);
  form.set("file", file);
  return api<UploadedAsset>("/api/v1/assets", {
    method: "POST",
    body: form,
  });
}
