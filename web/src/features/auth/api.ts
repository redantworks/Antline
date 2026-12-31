const BASE = import.meta.env.VITE_API_URL ?? "";

// URL untuk memulai login via provider luar (Google / OIDC generik).
export function ssoLoginURL(): string {
  return `${BASE}/api/v1/auth/oidc/login`;
}
