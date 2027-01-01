// Response shapes of /api/v1 (plan.md section 5).
import { arr, bool, nullable, num, obj, oneOf, str, unknown, type Infer } from "@/lib/schema";

export const STATUSES = ["todo", "in_progress", "review", "needs_human", "done"] as const;
export const ROLES = ["orchestrator", "bug_fixer", "feature_builder", "reviewer"] as const;

const status = oneOf(...STATUSES);
const role = oneOf(...ROLES);
// Not a closed list: the server decides which CLIs exist.
const cliName = str;
const runState = oneOf("running", "succeeded", "failed", "canceled");

export const connection = obj({
  connected: bool,
  login: nullable(str),
  revoked: bool,
});
export const account = obj({
  installation_id: num,
  login: str,
  organization: bool,
  suspended: bool,
});
export const githubApp = obj({ configured: bool, slug: str });
export const manifest = obj({ action_url: str, manifest: str });
export const repo = obj({
  id: num,
  full_name: str,
  default_branch: str,
  private: bool,
});
export const project = obj({
  id: num,
  repo_id: num,
  full_name: str,
  default_branch: str,
  installation_id: num,
  access_error: str,
  verify_commands: arr(str),
  auto_process_from: oneOf("collaborators", "everyone"),
  auto_approval: bool,
  auto_approval_external: bool,
  daily_task_limit: num,
  daily_budget_usd: num,
  paused: bool,
  skip_issues: bool,
  skip_features: bool,
  skip_pulls: bool,
  team_ready: bool,
});
export const column = obj({ id: num, name: str, position: num, statuses: arr(status) });
export const agent = obj({
  id: num,
  project_id: num,
  name: str,
  cli: cliName,
  model: str,
  roles: arr(role),
  instructions: str,
  concurrency: num,
  enabled: bool,
});

const itemShape = {
  id: num,
  project_id: num,
  kind: oneOf("issue", "pr"),
  number: num,
  type: oneOf("", "bug", "feature", "question", "unclear"),
  status,
  manual_column_id: nullable(num),
  title: str,
  author: str,
  url: str,
  pr_number: num,
  pr_url: str,
  agent: nullable(obj({ id: num, name: str })),
  cost_usd: nullable(num),
  reason: str,
  blocked: str,
  actions: arr(oneOf("process", "retry", "cancel", "approve", "send-back")),
  progress: nullable(obj({ done: num, total: num })),
  created_at: str,
  updated_at: str,
  hidden: bool,
};
export const item = obj(itemShape);

const run = obj({
  id: num,
  state: runState,
  exit_code: num,
  tokens_in: num,
  tokens_out: num,
  cost_usd: nullable(num),
  agent: obj({ name: str, cli: cliName, model: str }),
  plan: nullable(
    obj({
      classification: str,
      summary: str,
      reply_draft: str,
      tasks: arr(obj({ title: str, instructions: str })),
    }),
  ),
  verdict: nullable(
    obj({
      verdict: oneOf("pass", "changes_requested"),
      summary: str,
      findings: arr(
        obj({ file: str, line: num, severity: oneOf("blocker", "major", "minor"), note: str }),
      ),
    }),
  ),
  checks: arr(obj({ command: str, exit_code: num, output: str })),
  created_at: str,
});
const task = obj({
  id: num,
  kind: oneOf("plan", "implement", "review"),
  seq: num,
  title: str,
  agent_id: num,
  state: oneOf("queued", "running", "succeeded", "failed", "canceled"),
  attempt: num,
  runs: arr(run),
});
export const itemDetail = obj({
  ...itemShape,
  body: str,
  branch: str,
  head_sha: str,
  reply_draft: str,
  fork: bool,
  tasks: arr(task),
  diff: str,
  diff_complete: bool,
});

export const cli = obj({
  name: cliName,
  status: oneOf("ready", "not_logged_in", "error", "not_installed"),
  path: str,
  manual_path: str,
  version: str,
  detail: str,
  models: arr(str),
  isolated: bool,
  checked_at: nullable(str),
});
export const cliInstall = obj({
  name: cliName,
  version: str,
  source: str,
  download: str,
  verification: str,
  manual: str,
  supported: bool,
  installed: str,
  state: oneOf("idle", "running", "done", "failed"),
  log: arr(str),
  error: str,
});
export const cliInstalls = obj({ available: bool, isolated: bool, clis: arr(cliInstall) });
export const loginSession = obj({
  id: str,
  state: oneOf("starting", "waiting", "done", "failed", "canceled", "expired"),
  url: str,
  code: str,
  needs_input: bool,
  message: str,
  expires_at: str,
});
export const cliTest = obj({ ok: bool, output: str, duration_ms: num });
export const settings = obj({ paused: bool, daily_task_limit: num, daily_budget_usd: num });
const notifyEvent = oneOf("needs_human", "ready", "done", "cli_update");
export const notificationList = obj({
  items: arr(
    obj({
      id: num,
      event: notifyEvent,
      title: str,
      message: str,
      link: str,
      read: bool,
      created_at: str,
    }),
  ),
  unread: num,
});
export const notifyView = obj({
  telegram: obj({
    enabled: bool,
    token_set: bool,
    chat_id: str,
    events: arr(notifyEvent),
    last_error: str,
  }),
  webhook: obj({
    enabled: bool,
    url_host: str,
    headers: arr(obj({ name: str })),
    body: str,
    events: arr(notifyEvent),
    last_error: str,
  }),
});
export const activityPage = obj({
  entries: arr(
    obj({
      id: num,
      action: str,
      target: str,
      detail: str,
      project_id: num,
      user_id: num,
      cost_usd: nullable(num),
      created_at: str,
    }),
  ),
  cost_today_usd: num,
  next_before: nullable(num),
});
export const logEvent = obj({
  seq: num,
  type: oneOf("message", "tool_call", "file_change", "usage", "error", "result", "raw"),
  at: str,
  data: unknown,
});
export const endEvent = obj({ state: str });

export type Status = (typeof STATUSES)[number];
export type Role = (typeof ROLES)[number];
export type CLIName = string;
export type Connection = Infer<typeof connection>;
export type Repo = Infer<typeof repo>;
export type Account = Infer<typeof account>;
export type Project = Infer<typeof project>;
export type Column = Infer<typeof column>;
export type Agent = Infer<typeof agent>;
export type AgentInput = Omit<Agent, "id" | "project_id">;
export type Item = Infer<typeof item>;
export type ItemDetail = Infer<typeof itemDetail>;
export type Task = Infer<typeof task>;
export type Run = Infer<typeof run>;
export type CLI = Infer<typeof cli>;
export type CLIInstall = Infer<typeof cliInstall>;
export type Settings = Infer<typeof settings>;
export type NotifyEvent = Infer<typeof notifyEvent>;
export type NotifyView = Infer<typeof notifyView>;
export type Notice = Infer<typeof notificationList>["items"][number];
export type Activity = Infer<typeof activityPage>["entries"][number];
export type LogEvent = Infer<typeof logEvent>;
