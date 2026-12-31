import { useEffect, useState } from "react";
import {
  Card,
  CardContent,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { api } from "@/lib/api";

export function DashboardPage() {
  const [apiStatus, setApiStatus] = useState("memeriksa…");

  useEffect(() => {
    api<{ status: string }>("/health")
      .then((d) => setApiStatus(d.status))
      .catch(() => setApiStatus("tidak terjangkau"));
  }, []);

  return (
    <div className="flex flex-col gap-6">
      <div>
        <h1 className="text-2xl font-semibold">Dasbor</h1>
        <p className="text-sm text-muted-foreground">
          Ringkasan status layanan.
        </p>
      </div>
      <div className="grid gap-4 md:grid-cols-2">
        <Card>
          <CardHeader>
            <CardTitle>API</CardTitle>
          </CardHeader>
          <CardContent>
            <p className="text-sm">Status: {apiStatus}</p>
            <p className="text-sm text-muted-foreground">
              Sesi memakai cookie httpOnly + header CSRF otomatis.
            </p>
          </CardContent>
        </Card>
        <Card>
          <CardHeader>
            <CardTitle>Keamanan</CardTitle>
          </CardHeader>
          <CardContent>
            <p className="text-sm">
              CSP, cookie httpOnly, dan CSRF aktif di semua respons API.
            </p>
          </CardContent>
        </Card>
      </div>
    </div>
  );
}
