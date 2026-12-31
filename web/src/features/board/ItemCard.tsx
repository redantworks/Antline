import { Link } from "react-router-dom";
import { ExternalLink } from "lucide-react";
import { Avatar, AvatarFallback, initials } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { ItemActions } from "@/features/board/ItemActions";
import { STATUS_TONE, cardNote, statusBadge } from "@/features/board/columns";
import { label, money } from "@/lib/format";
import type { Item } from "@/lib/types";

export function ItemBadges({ item }: { item: Item }) {
  const status = statusBadge(item);
  return (
    <div className="flex flex-wrap items-center gap-1">
      <Badge variant={status.waiting ? "needs" : STATUS_TONE[item.status]}>{status.text}</Badge>
      <Badge variant="secondary">{item.kind === "pr" ? "PR" : "Issue"}</Badge>
      {item.type && <Badge variant="outline">{label(item.type)}</Badge>}
    </div>
  );
}

export function GitHubLinks({ item }: { item: Item }) {
  const links = [{ url: item.url, text: `#${item.number}` }];
  if (item.pr_number > 0 && item.kind === "issue") {
    links.push({ url: item.pr_url, text: `PR #${item.pr_number}` });
  }
  return (
    <span className="flex gap-3">
      {/* URLs come from outside: only real web links become anchors. */}
      {links.map((l) =>
        l.url.startsWith("https://") ? (
          <a key={l.text} href={l.url} target="_blank" rel="noreferrer"
            className="flex items-center gap-1 text-primary underline-offset-4 hover:underline">
            {l.text}
            <ExternalLink className="size-3" aria-hidden />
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
  project?: string | undefined;
  draggable: boolean;
  onChange: (i: Item) => void;
}) {
  const { item } = props;
  return (
    <Card
      draggable={props.draggable}
      onDragStart={(e) => {
        e.dataTransfer.setData("text/plain", String(item.id));
        e.dataTransfer.effectAllowed = "move";
      }}
      className={props.draggable ? "cursor-grab" : undefined}
    >
      <CardHeader className="gap-2 p-4">
        <CardTitle className="text-sm font-semibold leading-snug">
          <Link to={`/items/${item.id}`} className="break-words hover:underline">
            {item.title || "(no title)"}
          </Link>
        </CardTitle>
        <ItemBadges item={item} />
      </CardHeader>
      <CardContent className="flex flex-col gap-2 p-4 pt-0 text-xs">
        {props.project && <p className="text-muted-foreground">{props.project}</p>}
        <div className="flex flex-wrap items-center justify-between gap-2">
          <GitHubLinks item={item} />
          <span className="flex items-center gap-2 text-muted-foreground">
            {item.cost_usd !== null && <span>{money(item.cost_usd)}</span>}
            {item.agent ? (
              <span className="flex items-center gap-1.5">
                <Avatar className="size-6" aria-hidden>
                  <AvatarFallback className="bg-agent-soft text-xs text-agent-ink">
                    {initials(item.agent.name)}
                  </AvatarFallback>
                </Avatar>
                {item.agent.name}
              </span>
            ) : (
              "No agent"
            )}
          </span>
        </div>
        {item.reason && item.status === "needs_human" && (
          <p className="break-words text-destructive">{item.reason}</p>
        )}
        {cardNote(item) && <p className="break-words text-muted-foreground">{cardNote(item)}</p>}
        <ItemActions item={item} onChange={props.onChange} />
      </CardContent>
    </Card>
  );
}
