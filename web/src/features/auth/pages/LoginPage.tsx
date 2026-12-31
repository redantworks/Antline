import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { ssoLoginURL } from "@/features/auth/api";

export function LoginPage() {
  return (
    <div className="flex min-h-screen items-center justify-center p-4">
      <Card className="w-full max-w-sm">
        <CardHeader>
          <CardTitle>Masuk</CardTitle>
          <CardDescription>
            Auth ditangani provider luar. Sesi disimpan di cookie httpOnly.
          </CardDescription>
        </CardHeader>
        <CardContent>
          <Button asChild className="w-full">
            <a href={ssoLoginURL()}>Masuk dengan Google</a>
          </Button>
        </CardContent>
      </Card>
    </div>
  );
}
