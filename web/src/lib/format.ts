export function money(v: number | null): string {
  return v === null ? "—" : `$${v.toFixed(2)}`;
}

export function time(v: string | null): string {
  return v ? new Date(v).toLocaleString() : "never";
}

export function label(v: string): string {
  const s = v.replaceAll("_", " ");
  return s.charAt(0).toUpperCase() + s.slice(1);
}

export function lines(text: string): string[] {
  return text
    .split("\n")
    .map((l) => l.trim())
    .filter(Boolean);
}

/** An empty model means the CLI picks its own. */
export function cliModel(cli: string, model: string): string {
  return `${cli} / ${model || "default model"}`;
}

/** Who made a run. Antline's own runs, such as a clean merge, have no CLI. */
export function runBy(agent: { name: string; cli: string; model: string }): string {
  return agent.cli ? `${agent.name} (${cliModel(agent.cli, agent.model)})` : agent.name;
}
