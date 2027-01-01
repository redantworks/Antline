import { useEffect } from "react";
import { Link, useLocation } from "react-router-dom";
import { Bell } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { ScrollArea } from "@/components/ui/scroll-area";
import { openState } from "@/features/board/modal";
import { getNotifications, readNotifications } from "@/features/notifications/api";
import { time } from "@/lib/format";
import { useAction, useLoad } from "@/lib/hooks";

const REFRESH_MS = 15_000;

export function NotificationBell() {
  const { data, error, reload } = useLoad("notifications", getNotifications);
  const action = useAction();
  const location = useLocation();
  const unread = data?.unread ?? 0;

  useEffect(() => {
    const timer = setInterval(() => void reload(), REFRESH_MS);
    return () => clearInterval(timer);
  }, [reload]);

  const markRead = () =>
    void action.run(async () => {
      await readNotifications();
      await reload();
    });

  return (
    <DropdownMenu onOpenChange={(open) => open && void reload()}>
      <DropdownMenuTrigger asChild>
        <Button
          variant="ghost"
          size="icon"
          className="relative shrink-0"
          aria-label={unread ? `Notifications, ${unread} unread` : "Notifications"}
        >
          <Bell aria-hidden />
          {unread > 0 && (
            <Badge variant="destructive" className="absolute -right-1 -top-1 px-1 py-0" aria-hidden>
              {unread > 99 ? "99+" : unread}
            </Badge>
          )}
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-80">
        <DropdownMenuLabel>Notifications</DropdownMenuLabel>
        {(action.error ?? error) && (
          <p role="alert" className="px-2 py-1 text-xs text-destructive">
            {action.error ?? error}
          </p>
        )}
        <DropdownMenuSeparator />
        {data && data.items.length === 0 && (
          <p className="px-2 py-4 text-center text-sm text-muted-foreground">Nothing yet.</p>
        )}
        <ScrollArea className="max-h-96">
          {data?.items.map((n) => (
            <DropdownMenuItem key={n.id} asChild className="items-start">
              <Link
                to={n.link}
                {...(n.link.startsWith("/items/") ? { state: openState(location) } : {})}
              >
                <span
                  className={n.read ? "mt-1.5 size-2 shrink-0" : "mt-1.5 size-2 shrink-0 rounded-full bg-primary"}
                  aria-hidden
                />
                <span className="flex min-w-0 flex-col">
                  <span className={n.read ? "break-words" : "break-words font-medium"}>{n.title}</span>
                  {n.message && (
                    <span className="line-clamp-2 break-words text-xs text-muted-foreground">
                      {n.message}
                    </span>
                  )}
                  <span className="text-xs text-muted-foreground">{time(n.created_at)}</span>
                </span>
              </Link>
            </DropdownMenuItem>
          ))}
        </ScrollArea>
        {unread > 0 && (
          <>
            <DropdownMenuSeparator />
            <DropdownMenuItem disabled={action.busy} onSelect={markRead}>
              Mark all read
            </DropdownMenuItem>
          </>
        )}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
