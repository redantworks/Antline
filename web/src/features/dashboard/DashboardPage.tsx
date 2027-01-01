import type { ReactNode } from "react";
import { Link } from "react-router-dom";
import { ArrowRight, Bot, CircleCheck, FolderGit2, Hand, type LucideIcon } from "lucide-react";
import { Avatar, AvatarFallback, initials } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyTitle,
} from "@/components/ui/empty";
import { Skeleton } from "@/components/ui/skeleton";
import { ErrorAlert, PageHeader } from "@/components/common";
import { getActivity } from "@/features/activity/api";
import { listAgents } from "@/features/agents/api";
import { CardLink } from "@/features/board/CardLink";
import { STATUS_NAMES, STATUS_TONE, TONE_CLASSES, statusBadge } from "@/features/board/columns";
import { useItems } from "@/features/board/useItems";
import { AddedChart, StatusChart } from "@/features/dashboard/Charts";
import { cardsPerDay, statusCounts } from "@/features/dashboard/stats";
import { listProjects } from "@/features/projects/api";
import { cliModel, label, time } from "@/lib/format";
import { useLoad } from "@/lib/hooks";
import { STATUSES, type Agent, type Item, type Project } from "@/lib/types";
import { cn } from "@/lib/utils";

const DAYS = 30;
const LIST = 5;
const PREVIEW = 3;

export function DashboardPage() {
  const projects = useLoad("projects", listProjects);
  const { items, error } = useItems(null);
  const agents = useLoad(projects.data ? "dashboard-agents" : null, async () =>
    (await Promise.all((projects.data ?? []).map((p) => listAgents(p.id)))).flat(),
  );

  if (projects.data?.length === 0) {
    return (
      <div className="flex flex-col gap-6">
        <PageHeader title="Dashboard" />
        <Card>
          <Empty>
            <EmptyHeader>
              <EmptyTitle>No projects yet</EmptyTitle>
              <EmptyDescription>Connect GitHub and add a repository to start.</EmptyDescription>
            </EmptyHeader>
            <EmptyContent>
              <Button asChild>
                <Link to="/onboarding">Get started</Link>
              </Button>
            </EmptyContent>
          </Empty>
        </Card>
      </div>
    );
  }

  const waiting = items?.filter((i) => statusBadge(i).waiting);
  const names = new Map((projects.data ?? []).map((p) => [p.id, p.full_name]));
  const noAgents = !!(projects.error ?? agents.error);

  return (
    <div className="flex flex-col gap-4">
      <PageHeader title="Dashboard" description="Your projects, cards and agents." />
      <ErrorAlert error={projects.error ?? error} />

      <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <Stat
          icon={FolderGit2}
          tone="bg-brand"
          title="Projects"
          value={projects.data?.length}
          failed={!!projects.error}
        />
        <Stat
          icon={CircleCheck}
          tone="bg-done"
          title="Done cards"
          value={items?.filter((i) => i.status === "done").length}
          failed={!!error}
        />
        <Stat
          icon={Hand}
          tone="bg-needs"
          title="Cards that need you"
          value={waiting?.length}
          failed={!!error}
        />
        <Stat
          icon={Bot}
          tone="bg-agent"
          title="Agents"
          value={agents.data?.length}
          failed={noAgents}
        />
      </div>

      <div className="grid gap-4 xl:grid-cols-3">
        <Panel
          className="xl:col-span-2"
          title="Cards added"
          description={`Last ${DAYS} days, split by their status now.`}
        >
          {!items ? (
            <Pending failed={!!error} />
          ) : items.length === 0 ? (
            <Nothing>No cards yet. They appear when issues and pull requests are synced.</Nothing>
          ) : (
            <AddedChart days={cardsPerDay(items, new Date(), DAYS)} />
          )}
        </Panel>
        <Panel title="Needs you" link={{ to: "/board", text: "View board" }}>
          {!waiting ? (
            <Pending failed={!!error} />
          ) : waiting.length === 0 ? (
            <Nothing>Nothing is waiting for you.</Nothing>
          ) : (
            <NeedsYou items={waiting} names={names} />
          )}
        </Panel>
      </div>

      <div className="grid gap-4 md:grid-cols-2 xl:grid-cols-3">
        <Panel title="Agents" link={{ to: "/agents", text: "Manage" }}>
          <ErrorAlert error={agents.error} />
          {!agents.data || !items ? (
            <Pending failed={noAgents || !!error} />
          ) : agents.data.length === 0 ? (
            <Nothing>No agents yet.</Nothing>
          ) : (
            <AgentList agents={agents.data} items={items} />
          )}
        </Panel>
        <Panel title="Card status">
          {!items ? (
            <Pending failed={!!error} />
          ) : items.length === 0 ? (
            <Nothing>No cards yet.</Nothing>
          ) : (
            <StatusChart counts={statusCounts(items)} />
          )}
        </Panel>
        <RecentActivity projects={projects.data ?? []} />
      </div>

      <Panel title="Board preview" link={{ to: "/board", text: "View board" }}>
        {!items ? <Pending failed={!!error} /> : <Preview items={items} />}
      </Panel>
    </div>
  );
}

function Stat(props: {
  icon: LucideIcon;
  tone: string;
  title: string;
  value: number | undefined;
  failed: boolean;
}) {
  return (
    <Card>
      <CardContent className="flex items-center gap-4 p-5">
        <span
          className={cn(
            "flex size-12 shrink-0 items-center justify-center rounded-full text-on-tone",
            props.tone,
          )}
        >
          <props.icon className="size-6" aria-hidden />
        </span>
        <div className="flex flex-col">
          <span className="text-sm text-muted-foreground">{props.title}</span>
          {props.value !== undefined ? (
            <span className="text-2xl font-bold tabular-nums">{props.value}</span>
          ) : props.failed ? (
            <span className="text-sm text-muted-foreground">Not available</span>
          ) : (
            <Skeleton className="h-8 w-12" />
          )}
        </div>
      </CardContent>
    </Card>
  );
}

function Panel(props: {
  title: string;
  description?: string;
  link?: { to: string; text: string };
  className?: string;
  children: ReactNode;
}) {
  return (
    <Card className={cn("min-w-0", props.className)}>
      <CardHeader className="flex-row items-start justify-between gap-3 p-5">
        <div className="flex flex-col gap-1">
          <CardTitle className="text-base">{props.title}</CardTitle>
          {props.description && <CardDescription>{props.description}</CardDescription>}
        </div>
        {props.link && (
          <Button asChild variant="link" size="sm" className="h-auto px-0">
            <Link to={props.link.to}>
              {props.link.text}
              <ArrowRight aria-hidden />
            </Link>
          </Button>
        )}
      </CardHeader>
      <CardContent className="flex flex-col gap-3 p-5 pt-0">{props.children}</CardContent>
    </Card>
  );
}

function Pending({ failed }: { failed: boolean }) {
  if (failed) return <Nothing>Not available.</Nothing>;
  return (
    <div role="status" className="flex flex-col gap-3">
      <span className="sr-only">Loading…</span>
      <Skeleton className="h-10 w-full" />
      <Skeleton className="h-10 w-full" />
      <Skeleton className="h-10 w-2/3" />
    </div>
  );
}

function Nothing({ children }: { children: ReactNode }) {
  return <p className="py-6 text-center text-sm text-muted-foreground">{children}</p>;
}

function NeedsYou({ items, names }: { items: Item[]; names: Map<number, string> }) {
  // Newest first: the list from the server is oldest change first.
  const newest = [...items].sort((a, b) => b.updated_at.localeCompare(a.updated_at));
  return (
    <>
      <ul className="flex flex-col gap-3">
        {newest.slice(0, LIST).map((i) => (
          <li key={i.id} className="-mx-2 rounded-lg px-2 py-1 transition-colors hover:bg-muted/50 flex items-center gap-3">
            <span className="flex size-9 shrink-0 items-center justify-center rounded-full bg-needs-soft text-needs-ink">
              <Hand className="size-4" aria-hidden />
            </span>
            <div className="flex min-w-0 flex-col">
              <CardLink itemId={i.id} className="truncate text-sm font-medium hover:underline">
                {i.title || "(no title)"}
              </CardLink>
              <span className="truncate text-xs text-muted-foreground">
                {names.get(i.project_id)} #{i.number}
              </span>
            </div>
            <Badge variant="needs" className="ml-auto shrink-0">
              {i.actions.includes("approve") ? "Approve" : "Check"}
            </Badge>
          </li>
        ))}
      </ul>
      {newest.length > LIST && (
        <p className="text-xs text-muted-foreground">{newest.length - LIST} more on the board.</p>
      )}
    </>
  );
}

function AgentList({ agents, items }: { agents: Agent[]; items: Item[] }) {
  return (
    <>
      <ul className="flex flex-col gap-3">
        {agents.slice(0, LIST).map((a) => {
          const open = items.filter((i) => i.agent?.id === a.id && i.status !== "done").length;
          return (
            <li key={a.id} className="-mx-2 rounded-lg px-2 py-1 transition-colors hover:bg-muted/50 flex items-center gap-3">
              <Avatar className="size-9" aria-hidden>
                <AvatarFallback className="bg-agent-soft text-agent-ink">
                  {initials(a.name)}
                </AvatarFallback>
              </Avatar>
              <div className="flex min-w-0 flex-col">
                <span className="truncate text-sm font-medium">{a.name}</span>
                <span className="truncate text-xs text-muted-foreground">
                  {open} open {open === 1 ? "card" : "cards"} · {cliModel(a.cli, a.model)}
                </span>
              </div>
              <Badge variant={a.enabled ? "done" : "secondary"} className="ml-auto shrink-0">
                {a.enabled ? "Enabled" : "Disabled"}
              </Badge>
            </li>
          );
        })}
      </ul>
      {agents.length > LIST && (
        <p className="text-xs text-muted-foreground">{agents.length - LIST} more.</p>
      )}
    </>
  );
}

function RecentActivity({ projects }: { projects: Project[] }) {
  const activity = useLoad("dashboard-activity", () => getActivity(null, null, LIST));
  const names = new Map(projects.map((p) => [p.id, p.full_name]));
  return (
    <Panel title="Recent activity" link={{ to: "/activity", text: "View all" }}>
      <ErrorAlert error={activity.error} />
      {!activity.data ? (
        <Pending failed={!!activity.error} />
      ) : activity.data.entries.length === 0 ? (
        <Nothing>No activity yet.</Nothing>
      ) : (
        <ul className="flex flex-col gap-3">
          {activity.data.entries.map((e) => (
            <li key={e.id} className="-mx-2 rounded-lg px-2 py-1 transition-colors hover:bg-muted/50 flex flex-col">
              <span className="text-sm font-medium">{label(e.action.replaceAll(".", " "))}</span>
              <span className="break-words text-xs text-muted-foreground">
                {[names.get(e.project_id), e.target, time(e.created_at)].filter(Boolean).join(" · ")}
              </span>
            </li>
          ))}
        </ul>
      )}
    </Panel>
  );
}

function Preview({ items }: { items: Item[] }) {
  // Phones get the counts and only the latest open cards.
  const latest = items
    .filter((i) => i.status !== "done")
    .sort((a, b) => b.updated_at.localeCompare(a.updated_at))
    .slice(0, PREVIEW);
  return (
    <div className="grid grid-cols-2 gap-3 xl:grid-cols-5">
      {STATUSES.map((status) => {
        const tone = TONE_CLASSES[STATUS_TONE[status]];
        const cards = items.filter((i) => i.status === status);
        return (
          <section
            key={status}
            aria-label={STATUS_NAMES[status]}
            className={cn(
              "flex min-w-0 flex-col gap-2 rounded-xl p-3 max-sm:last:col-span-2",
              tone.soft,
            )}
          >
            <h3 className="flex items-center gap-2 px-1 text-sm font-semibold">
              <span className={cn("size-2 shrink-0 rounded-full", tone.dot)} aria-hidden />
              {STATUS_NAMES[status]}
              <Badge variant="outline" className="bg-card">
                {cards.length}
              </Badge>
            </h3>
            <div className="contents max-sm:hidden">
              {cards
                .slice(-PREVIEW)
                .reverse()
                .map((i) => (
                  <PreviewCard key={i.id} item={i} />
                ))}
            </div>
          </section>
        );
      })}
      <div className="col-span-2 flex flex-col gap-2 sm:hidden">
        {latest.map((i) => (
          <PreviewCard key={i.id} item={i} />
        ))}
      </div>
    </div>
  );
}

function PreviewCard({ item }: { item: Item }) {
  return (
    <Card className="relative rounded-lg shadow-lift transition-[box-shadow,transform] duration-150 ease-out hover:shadow-lift-hover motion-safe:hover:-translate-y-0.5">
      <CardContent className="flex flex-col items-start gap-2 p-3">
        <CardLink
          itemId={item.id}
          className="line-clamp-2 break-words text-sm font-medium after:absolute after:inset-0 hover:underline"
        >
          {item.title || "(no title)"}
        </CardLink>
        <Badge variant="secondary">
          {item.kind === "pr" ? "PR" : "Issue"} #{item.number}
        </Badge>
      </CardContent>
    </Card>
  );
}
