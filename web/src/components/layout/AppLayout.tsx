import { useEffect, useState } from "react";
import { NavLink, Outlet, useLocation, useNavigate, useSearchParams } from "react-router-dom";
import {
  Bot,
  FolderGit2,
  History,
  Home,
  Menu,
  Search,
  Settings,
  SquareKanban,
  SquareTerminal,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { ScrollArea } from "@/components/ui/scroll-area";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetTitle,
  SheetTrigger,
} from "@/components/ui/sheet";
import { ThemeSelect } from "@/components/ThemeSelect";
import { AccountSheet } from "@/components/layout/AccountSheet";
import { NotificationBell } from "@/features/notifications/NotificationBell";

const NAV = [
  { to: "/", label: "Dashboard", icon: Home, end: true },
  { to: "/board", label: "Board", icon: SquareKanban, end: false },
  { to: "/project", label: "Project", icon: FolderGit2, end: false },
  { to: "/agents", label: "Agents", icon: Bot, end: false },
  { to: "/clis", label: "CLIs", icon: SquareTerminal, end: false },
  { to: "/activity", label: "Activity", icon: History, end: false },
  { to: "/settings", label: "Settings", icon: Settings, end: false },
];

function Brand() {
  return (
    <p className="flex items-center gap-2 px-2 text-xl font-bold tracking-tight">
      <img src="/favicon.svg" alt="" className="size-8" />
      Antline
    </p>
  );
}

function Nav({ onNavigate }: { onNavigate?: () => void }) {
  return (
    <nav aria-label="Main" className="flex flex-col gap-1">
      {NAV.map((item) => (
        <Button key={item.to} asChild variant="nav" size="lg" className="px-3">
          {/* NavLink sets aria-current, which the variant styles. */}
          <NavLink to={item.to} end={item.end} onClick={onNavigate}>
            <item.icon aria-hidden />
            {item.label}
          </NavLink>
        </Button>
      ))}
    </nav>
  );
}

/** Filters the board as you type there; elsewhere Enter opens the board. */
function CardSearch() {
  const [params, setParams] = useSearchParams();
  const onBoard = useLocation().pathname === "/board";
  const navigate = useNavigate();
  const [draft, setDraft] = useState("");
  const q = params.get("q") ?? "";

  useEffect(() => setDraft(q), [q]);

  return (
    <form
      role="search"
      className="relative min-w-0 max-w-md flex-1"
      onSubmit={(e) => {
        e.preventDefault();
        if (!onBoard) navigate(`/board?${new URLSearchParams({ q: draft })}`);
      }}
    >
      <Search className="pointer-events-none absolute left-3 top-2.5 size-4 text-muted-foreground" aria-hidden />
      <Input
        type="search"
        aria-label="Search cards by title or number"
        placeholder="Search cards…"
        className="rounded-full bg-muted pl-9"
        value={onBoard ? q : draft}
        onChange={(e) => {
          const value = e.target.value;
          setDraft(value);
          if (!onBoard) return;
          setParams(
            (current) => {
              const out = new URLSearchParams(current);
              if (value) out.set("q", value);
              else out.delete("q");
              return out;
            },
            { replace: true },
          );
        }}
      />
    </form>
  );
}

export function AppLayout() {
  const [menu, setMenu] = useState(false);
  return (
    <div className="flex min-h-screen">
      {/* The column is as tall as the page; its content stays in view. */}
      <aside className="hidden w-60 shrink-0 border-r bg-card lg:block">
        {/* Radix sets position on the scroll area, so sticky goes around it. */}
        <div className="sticky top-0">
          <ScrollArea className="max-h-screen">
            <div className="flex flex-col gap-6 p-4">
              <Brand />
              <Nav />
            </div>
          </ScrollArea>
        </div>
      </aside>
      <div className="flex min-w-0 flex-1 flex-col">
        <header className="flex items-center gap-2 border-b bg-card px-4 py-3 sm:gap-3 lg:px-8">
          <Sheet open={menu} onOpenChange={setMenu}>
            <SheetTrigger asChild>
              <Button variant="ghost" size="icon" aria-label="Open menu" className="shrink-0 lg:hidden">
                <Menu aria-hidden />
              </Button>
            </SheetTrigger>
            <SheetContent side="left" className="flex w-64 flex-col gap-6 bg-card p-4">
              <SheetTitle className="sr-only">Menu</SheetTitle>
              <SheetDescription className="sr-only">Pages of Antline</SheetDescription>
              <Brand />
              <Nav onNavigate={() => setMenu(false)} />
            </SheetContent>
          </Sheet>
          <CardSearch />
          <div className="ml-auto flex items-center gap-2">
            <NotificationBell />
            <ThemeSelect />
            <AccountSheet />
          </div>
        </header>
        {/* Each page fades in when it mounts. */}
        <main className="min-w-0 flex-1 p-4 lg:p-8 motion-safe:[&>*]:animate-in motion-safe:[&>*]:fade-in-0 motion-safe:[&>*]:duration-200">
          <Outlet />
        </main>
      </div>
    </div>
  );
}
