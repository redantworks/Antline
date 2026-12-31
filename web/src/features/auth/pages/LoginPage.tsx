import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { ThemeSelect } from "@/components/ThemeSelect";
import { ssoLoginURL } from "@/features/auth/api";

export function LoginPage() {
  return (
    <div className="flex min-h-screen flex-col bg-gradient-to-b from-brand-soft to-background p-4">
      <div className="flex justify-end">
        <ThemeSelect />
      </div>
      <main className="flex flex-1 items-center justify-center">
        <Card className="w-full max-w-sm text-center shadow-lg">
          <CardHeader className="items-center gap-3">
            <img src="/favicon.svg" alt="" className="size-14" />
            <CardTitle className="text-2xl">Sign in to Antline</CardTitle>
            <CardDescription>
              Authentication is handled by an external provider. The session is kept
              in an httpOnly cookie.
            </CardDescription>
          </CardHeader>
          <CardContent>
            <Button asChild size="lg" className="w-full">
              <a href={ssoLoginURL()}>Sign in with Google</a>
            </Button>
          </CardContent>
        </Card>
      </main>
    </div>
  );
}
