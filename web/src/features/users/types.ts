import type { Role } from "@/lib/auth";

export interface User {
  id: number;
  name: string;
  email: string;
  avatar_url: string;
  role: Role;
  created_at: string;
}

export interface PagedUsers {
  data: User[];
  total: number;
  page: number;
  limit: number;
}
