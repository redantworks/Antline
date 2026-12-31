import { Area, AreaChart, CartesianGrid, Cell, Label, Pie, PieChart, XAxis, YAxis } from "recharts";
import {
  ChartContainer,
  ChartLegend,
  ChartLegendContent,
  ChartTooltip,
  ChartTooltipContent,
  type ChartConfig,
} from "@/components/ui/chart";
import { STATUS_NAMES, STATUS_TONE, TONE_CLASSES } from "@/features/board/columns";
import type { Day } from "@/features/dashboard/stats";
import type { Status } from "@/lib/types";
import { cn } from "@/lib/utils";

const ADDED: ChartConfig = {
  open: { label: "Still open", color: "hsl(var(--brand))" },
  done: { label: "Done", color: "hsl(var(--done))" },
};

export function AddedChart({ days }: { days: Day[] }) {
  const added = days.reduce((n, d) => n + d.open + d.done, 0);
  return (
    <ChartContainer
      config={ADDED}
      className="aspect-auto h-64 w-full"
      role="img"
      aria-label={`${added} cards added in the last ${days.length} days`}
    >
      <AreaChart data={days} margin={{ left: 0, right: 8, top: 8 }}>
        <CartesianGrid vertical={false} />
        <XAxis dataKey="day" tickLine={false} axisLine={false} tickMargin={8} minTickGap={32} />
        <YAxis allowDecimals={false} tickLine={false} axisLine={false} width={28} />
        <ChartTooltip content={<ChartTooltipContent />} />
        <ChartLegend verticalAlign="top" content={<ChartLegendContent />} />
        {(["done", "open"] as const).map((key) => (
          <Area
            key={key}
            dataKey={key}
            type="monotone"
            stackId="cards"
            stroke={`var(--color-${key})`}
            fill={`var(--color-${key})`}
            fillOpacity={0.18}
            strokeWidth={2}
            isAnimationActive={false}
          />
        ))}
      </AreaChart>
    </ChartContainer>
  );
}

export function StatusChart({ counts }: { counts: { status: Status; count: number }[] }) {
  const config: ChartConfig = Object.fromEntries(
    counts.map(({ status }) => [
      status,
      { label: STATUS_NAMES[status], color: `hsl(var(--${STATUS_TONE[status]}))` },
    ]),
  );
  const total = counts.reduce((n, c) => n + c.count, 0);
  return (
    <div className="flex flex-col gap-4">
      <ChartContainer config={config} className="mx-auto aspect-square h-44" role="img" aria-label={`${total} cards by status`}>
        <PieChart>
          <ChartTooltip content={<ChartTooltipContent nameKey="status" hideLabel />} />
          <Pie data={counts} dataKey="count" nameKey="status" innerRadius={56} outerRadius={80} isAnimationActive={false}>
            {counts.map(({ status }) => (
              <Cell key={status} fill={`var(--color-${status})`} />
            ))}
            <Label position="center" className="fill-foreground text-2xl font-bold" value={total} />
          </Pie>
        </PieChart>
      </ChartContainer>
      <ul className="flex flex-col gap-2 text-sm">
        {counts.map(({ status, count }) => (
          <li key={status} className="flex items-center gap-2">
            <span className={cn("size-2.5 rounded-full", TONE_CLASSES[STATUS_TONE[status]].dot)} aria-hidden />
            {STATUS_NAMES[status]}
            <span className="ml-auto font-medium tabular-nums">{count}</span>
          </li>
        ))}
      </ul>
    </div>
  );
}
