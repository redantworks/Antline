import { useLocation, useNavigate } from "react-router-dom";
import { ExternalLink } from "lucide-react";
import { Avatar, AvatarFallback, initials } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { CardLink } from "@/features/board/CardLink";
import { CardActions } from "@/features/board/ItemActions";
import { STATUS_TONE, cardBadge, cardNote, statusBadge } from "@/features/board/columns";
import { openState } from "@/features/board/modal";
import { progressText } from "@/features/board/progress";
import { label, money } from "@/lib/format";
import type { Column, Item } from "@/lib/types";
import { cn } from "@/lib/utils";

export function ItemBadges({ item }: { item: Item }) {
  const status = statusBadge(item);
  return (
    <div className="flex flex-wrap items-center gap-1">
      <Badge variant={status.waiting ? "needs" : STATUS_TONE[item.status]}>{status.text}</Badge>
      <Badge variant="secondary">{item.kind === "pr" ? "PR" : "Issue"}</Badge>
      {item.type && <Badge variant="outline">{label(item.type)}</Badge>}
      {item.progress && <Badge variant="secondary">{progressText(item.progress)}</Badge>}
    </div>
  );
}

export function GitHubLinks({ item, compact }: { item: Item; compact?: boolean }) {
  const links = [{ url: item.url, text: `${compact && item.kind === "pr" ? "PR " : ""}#${item.number}` }];
  if (item.pr_number > 0 && item.kind === "issue") {
    links.push({ url: item.pr_url, text: `PR #${item.pr_number}` });
  }
  return (
    <span className={compact ? "flex shrink-0 gap-2" : "flex gap-3"}>
      {/* URLs come from outside: only real web links become anchors. */}
      {links.map((l) =>
        l.url.startsWith("https://") ? (
          <a key={l.text} href={l.url} target="_blank" rel="noreferrer"
            className="flex items-center gap-1 text-primary underline-offset-4 hover:underline">
            {l.text}
            {!compact && <ExternalLink className="size-3" aria-hidden />}
          </a>
        ) : (
          <span key={l.text}>{l.text}</span>
        ),
      )}
    </span>
  );
}

export function ItemCard(props: {
  item: Item;
  column: Column;
  project?: string | undefined;
  draggable: boolean;
  onChange: (i: Item) => void;
}) {
  const { item } = props;
  const status = cardBadge(item, props.column);
  const failure = item.status === "needs_human" ? item.reason : "";
  const note = cardNote(item);
  const navigate = useNavigate();
  const location = useLocation();
  return (
    <Card
      draggable={props.draggable}
      onDragStart={(e) => {
        e.dataTransfer.setData("text/plain", String(item.id));
        e.dataTransfer.effectAllowed = "move";
        // The browser snapshots the drag image now: tilt the card for that one frame.
        const card = e.currentTarget;
        card.style.transition = "none";
        card.style.rotate = "3deg";
        requestAnimationFrame(() => {
          card.style.rotate = "";
          card.style.transition = "";
        });
      }}
      onClick={(e) => {
        const target = e.target as Element;
        // Menus and dialogs are portals: their clicks bubble here through React only.
        if (!e.currentTarget.contains(target) || target.closest("a, button")) return;
        if (window.getSelection()?.toString()) return;
        navigate(`/items/${item.id}`, { state: openState(location) });
      }}
      className={cn("cursor-pointer shadow-lift transition-[box-shadow,transform] duration-200 ease-out hover:shadow-lift-hover motion-safe:hover:-translate-y-0.5", props.draggable && "cursor-grab")}
    >
      <CardHeader className="gap-1 p-3 pb-2">
        <CardTitle className="text-sm font-semibold leading-snug">
          <CardLink itemId={item.id} title={item.title} className="line-clamp-2 break-words hover:underline">
            {item.title || "(no title)"}
          </CardLink>
        </CardTitle>
      </CardHeader>
      <CardContent className="flex flex-col gap-2 p-3 pt-0 text-xs">
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-muted-foreground">
          {props.project && (
            <span className="min-w-14 max-w-fit flex-1 truncate" title={props.project}>
              {props.project.split("/").pop()}
            </span>
          )}
          <GitHubLinks item={item} compact />
          <span className="ml-auto flex shrink-0 items-center gap-2">
            {item.cost_usd !== null && <span>{money(item.cost_usd)}</span>}
            {item.agent && (
              <span className="flex" title={item.agent.name}>
                <Avatar className="size-5" aria-hidden>
                  <AvatarFallback className="bg-agent-soft text-xs text-agent-ink">
                    {initials(item.agent.name)}
                  </AvatarFallback>
                </Avatar>
                <span className="sr-only">Agent: {item.agent.name}</span>
              </span>
            )}
          </span>
        </div>
        {failure && (
          <p className="line-clamp-2 break-words text-destructive" title={failure}>{failure}</p>
        )}
        {note && <p className="line-clamp-2 break-words text-muted-foreground" title={note}>{note}</p>}
        <CardActions item={item} onChange={props.onChange}>
          {item.type && <Badge variant="outline">{label(item.type)}</Badge>}
          {item.progress && <Badge variant="secondary">{progressText(item.progress)}</Badge>}
          {status && (
            <Badge variant={status.waiting ? "needs" : STATUS_TONE[item.status]}>{status.text}</Badge>
          )}
        </CardActions>
      </CardContent>
    </Card>
  );
}
