import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useMemo,
  useState,
  type ReactNode,
} from "react";
import { Navigate, useLocation } from "react-router-dom";
import { Spinner } from "@/components/ui/spinner";
import { api, clearCsrfToken } from "@/lib/api";

export interface SessionUser {
  id: number;
  name: string;
  email: string;
  avatar_url: string;
}

interface AuthState {
  status: "loading" | "authed" | "guest";
  user: SessionUser | null;
  logout: () => Promise<void>;
  updateProfile: (input: { name?: string; avatar_key?: string }) => Promise<void>;
}

const AuthContext = createContext<AuthState | null>(null);

export function AuthProvider({ children }: { children: ReactNode }) {
  const [status, setStatus] = useState<AuthState["status"]>("loading");
  const [user, setUser] = useState<SessionUser | null>(null);

  useEffect(() => {
    api<SessionUser>("/api/v1/auth/me")
      .then((u) => {
        setUser(u);
        setStatus("authed");
      })
      .catch(() => setStatus("guest"));
  }, []);

  const logout = useCallback(async () => {
    await api("/api/v1/auth/logout", { method: "POST" }).catch(() => {});
    clearCsrfToken();
    setUser(null);
    setStatus("guest");
  }, []);

  const updateProfile = useCallback(
    async (input: { name?: string; avatar_key?: string }) => {
      const u = await api<SessionUser>("/api/v1/users/me", {
        method: "PATCH",
        body: JSON.stringify(input),
      });
      setUser(u);
    },
    [],
  );

  const value = useMemo(
    () => ({ status, user, logout, updateProfile }),
    [status, user, logout, updateProfile],
  );
  return <AuthContext.Provider value={value}>{children}</AuthContext.Provider>;
}

export function useAuth(): AuthState {
  const ctx = useContext(AuthContext);
  if (!ctx) throw new Error("useAuth must be used inside AuthProvider");
  return ctx;
}

export function ProtectedRoute({ children }: { children: ReactNode }) {
  const { status } = useAuth();
  const location = useLocation();
  if (status === "loading") {
    return (
      <div className="flex min-h-screen items-center justify-center gap-2 text-muted-foreground">
        <Spinner aria-hidden />
        Loading session…
      </div>
    );
  }
  if (status === "guest") {
    return <Navigate to="/login" state={{ from: location }} replace />;
  }
  return <>{children}</>;
}
