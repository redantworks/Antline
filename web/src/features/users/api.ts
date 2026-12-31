import { api } from "@/lib/api";
import type { SessionUser } from "@/lib/auth";
import type { PagedUsers, User } from "./types";
import type { Role } from "@/lib/auth";

export function listUsers(params: { q?: string; role?: string; page?: number }) {
  const search = new URLSearchParams();
  if (params.q) search.set("q", params.q);
  if (params.role) search.set("role", params.role);
  if (params.page) search.set("page", String(params.page));
  const qs = search.toString();
  return api<PagedUsers>(`/api/v1/users${qs ? `?${qs}` : ""}`);
}

export function createUser(input: {
  name: string;
  email: string;
  role: Role;
}) {
  return api<User>("/api/v1/users", {
    method: "POST",
    body: JSON.stringify(input),
  });
}

export function updateUser(id: number, input: { name?: string; role?: Role }) {
  return api<User>(`/api/v1/users/${id}`, {
    method: "PATCH",
    body: JSON.stringify(input),
  });
}

export function deleteUser(id: number) {
  return api<void>(`/api/v1/users/${id}`, { method: "DELETE" });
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

export function updateMe(input: { name?: string; avatar_key?: string }) {
  return api<SessionUser>("/api/v1/users/me", {
    method: "PATCH",
    body: JSON.stringify(input),
  });
}
