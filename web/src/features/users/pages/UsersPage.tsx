import { useEffect, useState } from "react";
import { Pencil, Trash2 } from "lucide-react";
import { Avatar, AvatarFallback, AvatarImage, initials } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Input } from "@/components/ui/input";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { useAuth } from "@/lib/auth";
import { createUser, deleteUser, listUsers, updateUser } from "../api";
import type { User } from "../types";
import { UserForm } from "../components/UserForm";

export function UsersPage() {
  const { user: me } = useAuth();
  const isAdmin = me?.role === "admin";
  const [users, setUsers] = useState<User[]>([]);
  const [total, setTotal] = useState(0);
  const [q, setQ] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);

  async function refresh() {
    try {
      const res = await listUsers({ q });
      setUsers(res.data);
      setTotal(res.total);
      setError(null);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Gagal memuat");
    }
  }

  useEffect(() => {
    void refresh();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  return (
    <div className="flex flex-col gap-6">
      <div>
        <h1 className="text-2xl font-semibold">Pengguna</h1>
        <p className="text-sm text-muted-foreground">
          {total} akun terdaftar. Hanya admin yang bisa menambah atau menghapus.
        </p>
      </div>

      <Card>
        <CardHeader>
          <CardTitle>Cari</CardTitle>
        </CardHeader>
        <CardContent>
          <form
            className="flex gap-2"
            onSubmit={(e) => {
              e.preventDefault();
              void refresh();
            }}
          >
            <Input
              placeholder="Nama atau email…"
              value={q}
              onChange={(e) => setQ(e.target.value)}
            />
            <Button type="submit" variant="outline">
              Cari
            </Button>
          </form>
        </CardContent>
      </Card>

      {error && <p className="text-sm text-destructive">{error}</p>}

      <Card>
        <CardHeader>
          <CardTitle>Daftar pengguna</CardTitle>
        </CardHeader>
        <CardContent>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Nama</TableHead>
                <TableHead>Email</TableHead>
                <TableHead>Peran</TableHead>
                {isAdmin && <TableHead>Aksi</TableHead>}
              </TableRow>
            </TableHeader>
            <TableBody>
              {users.map((u) => (
                <TableRow key={u.id}>
                  <TableCell>
                    <div className="flex items-center gap-3">
                      <Avatar className="size-8">
                        {u.avatar_url && (
                          <AvatarImage src={u.avatar_url} alt={u.name} />
                        )}
                        <AvatarFallback>{initials(u.name)}</AvatarFallback>
                      </Avatar>
                      <span className="font-medium">{u.name}</span>
                    </div>
                  </TableCell>
                  <TableCell>{u.email}</TableCell>
                  <TableCell>
                    <Badge variant={u.role === "admin" ? "default" : "secondary"}>
                      {u.role}
                    </Badge>
                  </TableCell>
                  {isAdmin && (
                    <TableCell>
                      <div className="flex gap-2">
                        <Button
                          size="icon"
                          variant="outline"
                          title={
                            u.role === "admin"
                              ? "Turunkan ke user"
                              : "Naikkan ke admin"
                          }
                          onClick={() =>
                            updateUser(u.id, {
                              role: u.role === "admin" ? "user" : "admin",
                            }).then(refresh)
                          }
                        >
                          <Pencil aria-hidden />
                        </Button>
                        <Button
                          size="icon"
                          variant="outline"
                          title="Hapus"
                          disabled={u.id === me?.id}
                          onClick={() =>
                            confirm(`Hapus ${u.email}?`) &&
                            deleteUser(u.id).then(refresh)
                          }
                        >
                          <Trash2 aria-hidden />
                        </Button>
                      </div>
                    </TableCell>
                  )}
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </CardContent>
      </Card>

      {isAdmin && (
        <Card>
          <CardHeader>
            <CardTitle>Tambah pengguna</CardTitle>
            <CardDescription>Hanya admin yang melihat form ini.</CardDescription>
          </CardHeader>
          <CardContent>
            <UserForm
              busy={busy}
              error={error}
              onSubmit={async (input) => {
                setBusy(true);
                try {
                  await createUser(input);
                  await refresh();
                } catch (err) {
                  setError(err instanceof Error ? err.message : "Gagal menyimpan");
                } finally {
                  setBusy(false);
                }
              }}
            />
          </CardContent>
        </Card>
      )}
    </div>
  );
}
