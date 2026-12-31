import { useState } from "react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import type { Role } from "@/lib/auth";

interface Props {
  busy: boolean;
  error: string | null;
  onSubmit: (input: { name: string; email: string; role: Role }) => Promise<void>;
}

export function UserForm({ busy, error, onSubmit }: Props) {
  const [name, setName] = useState("");
  const [email, setEmail] = useState("");
  const [role, setRole] = useState<Role>("user");

  return (
    <form
      className="flex flex-col gap-4"
      onSubmit={(e) => {
        e.preventDefault();
        void onSubmit({ name, email, role });
      }}
    >
      <div className="flex flex-col gap-2">
        <Label htmlFor="uf-name">Nama</Label>
        <Input
          id="uf-name"
          value={name}
          onChange={(e) => setName(e.target.value)}
          required
        />
      </div>
      <div className="flex flex-col gap-2">
        <Label htmlFor="uf-email">Email</Label>
        <Input
          id="uf-email"
          type="email"
          value={email}
          onChange={(e) => setEmail(e.target.value)}
          required
        />
      </div>
      <div className="flex flex-col gap-2">
        <Label htmlFor="uf-role">Peran</Label>
        <select
          id="uf-role"
          className="flex h-9 w-full rounded-md border border-input bg-background px-3 text-sm"
          value={role}
          onChange={(e) => setRole(e.target.value as Role)}
        >
          <option value="user">user</option>
          <option value="admin">admin</option>
        </select>
      </div>
      {error && <p className="text-sm text-destructive">{error}</p>}
      <Button type="submit" disabled={busy}>
        {busy ? "Menyimpan…" : "Tambah pengguna"}
      </Button>
    </form>
  );
}
