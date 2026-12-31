import { Code, ListChecks, ShieldCheck } from "lucide-react";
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

const POINTS = [
  { icon: ListChecks, text: "Plans each issue into tasks" },
  { icon: Code, text: "Writes and reviews the code" },
  { icon: ShieldCheck, text: "You approve every merge (unless auto approval is on)" },
];

export function LoginPage() {
  return (
    <div className="relative flex min-h-dvh flex-col overflow-hidden bg-gradient-to-b from-brand-soft to-background p-4">
      <Background />
      <div className="relative flex justify-end">
        <ThemeSelect />
      </div>
      <main className="relative flex flex-1 items-center justify-center">
        <Card className="w-full max-w-sm text-center shadow-lg">
          <CardHeader className="items-center gap-3">
            <img src="/favicon.svg" alt="" className="size-14" />
            <CardTitle className="text-2xl">Welcome to Antline</CardTitle>
            <CardDescription className="text-balance">
              AI agents that turn your GitHub issues into reviewed pull requests.
            </CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-5">
            <ul className="flex flex-col gap-3 text-left text-sm">
              {POINTS.map((p) => (
                <li key={p.text} className="flex items-center gap-3">
                  <span className="flex size-8 shrink-0 items-center justify-center rounded-md bg-brand-soft text-brand-ink">
                    <p.icon className="size-4" aria-hidden />
                  </span>
                  {p.text}
                </li>
              ))}
            </ul>
            <div className="flex flex-col gap-2">
              <Button asChild size="lg" className="w-full">
                <a href={ssoLoginURL()}>Sign in with Google</a>
              </Button>
              <p className="text-xs text-muted-foreground">Access is limited to approved accounts.</p>
            </div>
          </CardContent>
        </Card>
      </main>
    </div>
  );
}

/** Decoration: ant trails leading to a kanban board, in two opposite corners. */
function Background() {
  return (
    <div aria-hidden className="pointer-events-none absolute inset-0">
      <svg viewBox="0 0 440 300" fill="none" className="absolute -right-6 top-16 w-64 opacity-60 sm:right-8 sm:w-[28rem]">
        {[150, 250, 350].map((x, column) => (
          <g key={x}>
            <rect x={x} y="20" width="84" height="190" rx="12" className="fill-card stroke-border" />
            <rect x={x + 12} y="34" width="36" height="7" rx="3.5" className="fill-brand" />
            {Array.from({ length: 3 - column }, (_, row) => (
              <rect key={row} x={x + 10} y={54 + row * 46} width="64" height="36" rx="7"
                className="fill-brand-soft stroke-brand/40" />
            ))}
          </g>
        ))}
        <Trail path="M-10 280C80 290 40 150 140 130" ants={[[22, 275, -12], [58, 221, -68], [110, 141, -28]]} />
      </svg>
      <svg viewBox="0 0 440 200" fill="none" className="absolute -left-6 bottom-4 w-80 opacity-60 sm:left-4 sm:w-[34rem]">
        <Trail path="M0 170C90 190 130 70 220 90S350 150 440 40"
          ants={[[45, 169, 0], [120, 125, -40], [220, 90, 12], [318, 123, 14], [400, 80, -44]]} />
      </svg>
    </div>
  );
}

/** A dashed path with ants walking along it: [x, y, heading in degrees]. */
function Trail({ path, ants }: { path: string; ants: [number, number, number][] }) {
  return (
    <g className="text-brand">
      <path d={path} stroke="currentColor" strokeWidth="2" strokeLinecap="round" strokeDasharray="2 10" />
      {ants.map(([x, y, turn]) => (
        <g key={x} transform={`translate(${x} ${y}) rotate(${turn})`} fill="currentColor"
          stroke="currentColor" strokeWidth="1.5" strokeLinecap="round">
          <circle cx="-9" r="4" />
          <circle r="3.5" />
          <circle cx="9" r="5" />
          <path d="M-3 -2L-8 -10M0 -2V-11M3 -2L8 -10M-3 2L-8 10M0 2V11M3 2L8 10M12 -3L18 -8M12 3L18 8" />
        </g>
      ))}
    </g>
  );
}
