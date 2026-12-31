import { useRef, useState } from "react";
import { NavLink, Outlet, useNavigate } from "react-router-dom";
import { Camera, LayoutDashboard, LogOut, Users } from "lucide-react";
import { Avatar, AvatarFallback, AvatarImage, initials } from "@/components/ui/avatar";
import { Button } from "@/components/ui/button";
import { useAuth } from "@/lib/auth";
import { uploadAsset } from "@/features/users/api";
import { cn } from "@/lib/utils";

const NAV = [
  { to: "/", label: "Dasbor", icon: LayoutDashboard, end: true },
  { to: "/users", label: "Pengguna", icon: Users, end: false },
];

export function AppLayout() {
  const { user, logout, updateProfile } = useAuth();
  const navigate = useNavigate();
  const fileRef = useRef<HTMLInputElement>(null);
  const [uploading, setUploading] = useState(false);
  const [uploadError, setUploadError] = useState<string | null>(null);

  async function handleLogout() {
    await logout();
    navigate("/login");
  }

  async function handleAvatarPick(e: React.ChangeEvent<HTMLInputElement>) {
    const file = e.target.files?.[0];
    e.target.value = "";
    if (!file) return;
    setUploading(true);
    setUploadError(null);
    try {
      const asset = await uploadAsset("avatar", file);
      await updateProfile({ avatar_key: asset.key });
    } catch (err) {
      setUploadError(err instanceof Error ? err.message : "Gagal mengunggah avatar");
    } finally {
      setUploading(false);
    }
  }

  return (
    <div className="flex min-h-screen bg-background">
      <aside className="flex w-60 flex-col gap-6 border-r p-6">
        <p className="text-lg font-semibold">Redantworks</p>
        <nav className="flex flex-col gap-1">
          {NAV.map((item) => (
            <NavLink
              key={item.to}
              to={item.to}
              end={item.end}
              className={({ isActive }) =>
                cn(
                  "flex items-center gap-3 rounded-md px-3 py-2 text-sm font-medium",
                  isActive
                    ? "bg-primary text-primary-foreground"
                    : "text-foreground hover:bg-muted",
                )
              }
            >
              <item.icon aria-hidden />
              {item.label}
            </NavLink>
          ))}
        </nav>
        <div className="mt-auto flex flex-col gap-3">
          <div className="flex items-center gap-3">
            <button
              type="button"
              title="Ganti avatar"
              disabled={uploading}
              onClick={() => fileRef.current?.click()}
              className="relative rounded-full focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-ring disabled:opacity-60"
            >
              <Avatar className="size-9">
                {user?.avatar_url && (
                  <AvatarImage src={user.avatar_url} alt={user?.name} />
                )}
                <AvatarFallback>{initials(user?.name ?? "?")}</AvatarFallback>
              </Avatar>
              <span className="absolute -bottom-0.5 -right-0.5 flex size-4 items-center justify-center rounded-full border bg-background">
                <Camera aria-hidden className="size-2.5" />
              </span>
            </button>
            <input
              ref={fileRef}
              type="file"
              accept=".jpg,.jpeg,.webp,.svg"
              className="hidden"
              onChange={handleAvatarPick}
            />
            <div className="flex flex-col gap-0.5 text-sm">
              <span className="font-medium">{user?.name}</span>
              <span className="text-muted-foreground">
                {uploading ? "Mengunggah…" : user?.role}
              </span>
            </div>
          </div>
          {uploadError && <p className="text-xs text-destructive">{uploadError}</p>}
          <Button variant="outline" onClick={handleLogout}>
            <LogOut aria-hidden />
            Keluar
          </Button>
        </div>
      </aside>
      <main className="flex-1 p-8">
        <Outlet />
      </main>
    </div>
  );
}
