# PRD — Antline

Status: draft v4, 2026-12-31. No code written yet.

Technical design: [TECH_SPEC.md](TECH_SPEC.md).

## 1. Problem

Repositories in the `redantworks` org are not maintained. Issues and PRs pile up because nobody has time to work on them.

## 2. Goal

A self-hosted web app on a Linux server that orchestrates agent CLIs to work on bugs, feature requests, and PR reviews from GitHub repositories, tracked on a kanban board.

```text
Browser (React) → API (Go) → Worker → claude | codex | opencode | muse | agy
                     ↓          ↓
                 Postgres    git clone ↔ GitHub
```

Decisions already made:
- CLIs run non-interactively and are monitored from the web.
- Everything is managed from the web UI. Daily operation needs no SSH.
- Sign in with Google OAuth, then connect GitHub.
- A single user role. No admin/user split.
- Users decide how many agents they run and what each one does.
- Code base: `redantworks/boilerplate`.
- The project is for a global audience: UI, messages, documentation, code comments, and text posted to GitHub are in English. v1 has no other languages.

Non-goals (v1): multiple servers, forges other than GitHub, sync with GitHub Projects, editing code in the browser.

Success measures (first 4 weeks):
- At least 30% of code tasks produce a PR that gets merged.
- No task exceeds its time limit or budget without being stopped.
- No secret appears in logs, comments, PRs, or API responses.

## 3. Accounts

- Google OAuth sign-in. Only emails or domains in `ALLOWED_EMAILS` can get in; empty means everyone is rejected.
- Each account is bound to **one** GitHub account, and each GitHub account to only one account.
- All accounts are equal. Projects, agent teams, and tasks are visible only to their owner.
- CLI logins apply to the **whole server**, so all accounts share the same quota. Only allow people you trust.
- GitHub is connected through a **GitHub App**: access is limited to selected repositories and tokens are short-lived.
- **Multiple organizations:** one GitHub login; the App can be installed on the personal account and on any number of organizations (the App is public). Only accounts and repositories the connected GitHub user can access are ever listed, and only repositories with write permission or higher can be added. A stranger who installs the App gets nothing.
- Each project belongs to one installation. If that installation is removed or suspended, or the user loses write access, only that project stops; it resumes when access returns (after a reinstall, when the user selects that organization again).

## 4. Onboarding

1. Sign in with Google.
2. Connect GitHub.
3. Select an organization (or **Add organization** to install the App on another account), then select a project (repository). Adding a project later uses the same two steps. Installing on an organization you do not own may only send a request that an owner must approve.
4. Build the agent team: pick CLI, model, and roles (§6). Presets are available.
5. Enter the project's verification commands (test, lint, typecheck, aislop).

## 5. Agent CLIs

| CLI | Version* | Run | Output | Model list | Login |
|---|---|---|---|---|---|
| Claude Code | 2.1.358 | `claude -p` | `--output-format stream-json --verbose` | aliases + free text | `claude auth login` (subscription); setup token or API key |
| Codex CLI | 0.177.3 | `codex exec -s workspace-write` | `--json` | `codex debug models` | `codex login --device-auth` (ChatGPT); API key |
| OpenCode | 2.5.1 | `opencode run --standalone --auto` | `--format json` | `opencode models` | `opencode auth login` device flow; `import` |
| Muse Code | 1.5.5 | `muse exec --approval-mode never` | `--json` | `muse exec --list-models` | `muse login` (device code); API key |
| Antigravity CLI | **unverified** (not installed) | `agy --input-format stream-json --mode accept-edits --sandbox` | `--output-format stream-json` | `agy models` | Gemini API key only |

\* Installed on the development machine. Commands come from `--help`; **none has been tested end to end**. Antigravity CLI is taken from its documentation only and was never run. It is **write jobs only** (no read-only mode, so it cannot plan or review: the orchestrator and reviewer roles are rejected for it, and it cannot be tested from the web) and **not isolated** from repository configuration (collaborator items only).

**Login.** On the CLIs page, **Sign in** drives the CLI's own OAuth or subscription login from the browser of a user whose server has none: the page shows the CLI's link and device code, or takes the code the browser shows back to the CLI. API key or token stays as the alternative. A CLI without a headless flow (agy) offers only the key, and the page says why. Flows that wait for a `localhost` callback are not offered.

**Detection.** The runner detects each binary (in `PATH`, `~/.local/bin`, `~/.opencode/bin`, or a manual path), its version, login status, and model list: on startup, every 5 minutes, and through a **Rescan** button. Status: `ready`, `not_logged_in`, `error`, `not_installed`. Only `ready` CLIs can be used. OpenCode needs no login for its free models, so once installed it is `ready`; signing in is optional.

**Install.** A CLI that is not detected can be installed with **Install** on the CLIs page, after a confirmation that names the source. A separate installer service, running as its own unprivileged user that alone owns `/opt/antline/cli`, downloads one pinned official release per CLI, checks its size and checksum, and switches to it only if everything succeeds. It runs no script and no downloaded program, and takes only a CLI name. Agent and verification jobs cannot write what it installs. There is no version choice and no upgrade or uninstall from the web.

**Model** is optional; empty means the CLI default. It is picked from a dropdown of the detected models (aliases for Claude); **Custom…** takes any other name, also when the list is empty.

**Adapter**, one per CLI:

```go
type CLI interface {
    Check(ctx context.Context) (Status, error)
    Models(ctx context.Context) ([]string, error)
    Command(task Task) *exec.Cmd
    Parse(line []byte) (Event, error)
}
```

To be proven in M1: no hanging when permission is needed, event and cost format, exit codes, login without a terminal, read-only mode, sandbox on the target server.

## 6. Agent team

An agent is a profile that can be created, edited, duplicated, disabled, and deleted at any time.

| Field | Content |
|---|---|
| Name | free text |
| CLI + model | from §5 |
| Roles | one or more: `orchestrator`, `bug_fixer`, `feature_builder`, `reviewer` |
| Instructions | additional prompt |
| Concurrency | number of simultaneous tasks |

Rules:
- No limit on the number of agents. One agent may hold several roles.
- A team needs at least one `orchestrator` and one implementer. Without an eligible `reviewer`, a human reviews.
- An agent never reviews its own work, including after a task moved to another agent. The UI suggests a reviewer with a different CLI or model.
- Teams are set per project and can be copied from another project.
- When several agents share a role, the task goes to the least busy one (queued and running tasks).
- Editing an agent affects only later runs; each run stores a copy of its configuration.

Presets:

| Preset | Agents |
|---|---|
| Duo | A: orchestrator + reviewer. B: bug_fixer + feature_builder |
| Trio | orchestrator, implementer, reviewer |
| Full | orchestrator, bug_fixer, feature_builder, reviewer |

v1 has exactly these four role types. Variations (e.g. "frontend fixer") are made with names and instructions.

## 7. Orchestration

The orchestrator **proposes**; harness code **decides**. The LLM does not move cards, push, or call GitHub.

### 7.1 Issues (bug or feature)

1. A new issue is detected and appears in **Todo**.
2. The orchestrator (read-only) classifies it as `bug` / `feature` / `question` / `unclear` and splits it into ordered tasks, as validated JSON.
3. Tasks are delegated: bugs to `bug_fixer`, features to `feature_builder`. The card moves to **In Progress**.
4. The implementer works on one branch per issue.
5. The harness runs verification. On failure the work goes back to the implementer, at most 2 times.
6. The harness commits, pushes, and opens a draft PR. The card moves to **Review**.
7. The reviewer judges the diff. Changes needed: back to the implementer, at most 2 rounds. Passed: the PR is marked ready.
8. Approval per §7.4: manual (you click **Approve & merge**, or merge on GitHub) or automatic.
9. The card moves to **Done**; the issue gets a summary comment and is closed.

`question` and `unclear` are not worked on: the card goes to **Needs You** with a draft reply.

Limits: at most 5 tasks per issue; a task cannot create new tasks. The harness always validates the output (including from CLIs without JSON schema support); invalid output is retried once.

### 7.2 Pull requests

- A new PR, or a new commit on a PR, creates a review task for a `reviewer`.
- PRs created by the harness are already reviewed in §7.1 and get no duplicate task.
- The review is posted as a comment. The reviewer does not change code or call GitHub; the harness approves and merges per §7.4.
- PRs from forks: **diff reading only**, no code or tests are run.

### 7.3 Automatic processing

Per-project setting, "auto-process from":
- **Collaborators** (default): issues and PRs from others appear in Todo and wait for you to click **Process**.
- **Everyone**: everything is processed immediately. On a public repo, anyone can spend your quota and try to inject instructions.

Per-project daily task and budget limits always apply. Some CLIs report no cost: the budget counts reported cost only, and running work reserves the average cost of earlier runs.

Until the team has a usable orchestrator and implementer, cards wait in Todo and start once it does. PRs in Review get their review as soon as an eligible reviewer exists.

### 7.4 Approval: manual or automatic

Per-project settings:

| Setting | Default | When on |
|---|---|---|
| `auto_approval` | off | Harness PRs that pass review are approved and merged without waiting for you |
| `auto_approval_external` | off | Also applies to PRs not created by the harness, including forks. Requires `auto_approval` |

All of these are required for an automatic merge:
- A passing `reviewer` verdict for the exact commit being merged. A new commit means a new review.
- The PR targets the default branch, and its base (branch and commit) is the one that was reviewed. A changed base means a new review.
- Harness verification passes (fork PRs are not verified by the harness, so they rely on GitHub CI only).
- All GitHub CI checks are green; running checks are waited for up to the time limit.
- No conflicts, and `.github/workflows/` and `.github/actions/` are unchanged.
- Neither the project nor the harness is paused.

If a condition fails, or branch protection refuses, the card goes to **Needs You** with the reason. The harness never bypasses branch protection or force-merges.

A failing merge call is retried; after 3 failures the card goes to **Needs You**. The approval comment is posted once per commit.

Approval is not offered while a review is queued or running, or when the diff cannot be shown in full (approve on GitHub then).

Notes:
- `auto_approval` cannot be turned on if the team has no `reviewer`.
- GitHub does not let a PR author approve their own PR. For harness PRs, the approval is recorded in the harness and as a comment, then merged. Repos that require an approval will refuse it.
- Every automatic merge is logged: commit, reviewer, verdict, and check results.

## 8. Kanban

### 8.1 Statuses and columns

Card statuses are used by the harness and are **fixed**. Columns are only the view and are **configurable** per project: each status maps to exactly one column. Elsewhere in this document, Todo, In Progress, Review, Done, and Needs You refer to the **status**.

| Status | Meaning | Default | Simple preset |
|---|---|---|---|
| `todo` | Not processed yet | Todo | Tasks |
| `in_progress` | Being planned or implemented | In Progress | Progress |
| `review` | Under agent review, waiting for your approval, or waiting for checks before auto merge | Review | Progress |
| `needs_human` | Failed, unclear, out of retries, or needs a decision | Needs You | Progress |
| `done` | PR merged or closed | Done | Done |

- Users can add, remove, rename, and reorder columns, and remap statuses.
- Presets: **Simple** (Tasks, Progress, Done) and **Full** (default). Can be copied from another project.
- At least one column. A column cannot be deleted before its statuses are moved, so no card disappears.
- Columns without a status are allowed, for placing cards by hand (e.g. "Later"). Only `todo` cards can be put there, and they are not processed automatically. Dragging them out resumes processing.
- Deleting a manual column returns its cards to the `todo` column.
- Changing columns does not change the flow: agent review and approval rules (§7.4) still apply without a column of their own. The status shows as a badge on the card, and cards waiting for you are clearly marked.

### 8.2 Cards

- One card per issue or PR; its tasks are shown inside the card.
- A card shows type, agent, status, cost, and a GitHub link.
- Cards move automatically with their status. Manual actions: **Process**, **Retry**, **Cancel**, **Change agent**, **Approve & merge**, **Send back with a note**.
- An issue or PR closed on GitHub cancels the run and sets the status to `done` (closed).

## 9. Pages

| Page | Content |
|---|---|
| Onboarding | §4 |
| Dashboard | Home page: counts, cards added per day, status, cards that need you, agents, recent activity, board preview |
| Board | Filter by project; search by title or number |
| Card detail | Orchestrator plan, tasks, live log, diff, verification, review |
| Agents | Manage team and presets |
| CLIs | Status, version, sign-in (OAuth) or API key, logout, scan, **Install** (when not detected), **Test** button |
| Project | Manual/auto approval, kanban columns, verification, auto processing, limits, pause |
| Settings | GitHub connection, global limits, **pause all** |
| Activity | Action and cost history |

UI components come from shadcn, per the boilerplate `CLAUDE.md`.

## 10. Architecture

Boilerplate structure (`domain → repository → usecase → delivery/http`), plus:

```text
cmd/antline             api, worker, runner (agent, verify, install)
internal/agentcli       one adapter per CLI
internal/orchestrator   state machine and delegation
internal/github         GitHub App and REST
internal/workspace      clones, patches, cleanup
web/src/features/{board,agents,clis,projects,settings,activity}
```

- **Queue:** Postgres, `FOR UPDATE SKIP LOCKED`.
- **Live updates:** Server-Sent Events for the board and logs.
- **GitHub:** polling (default 60 seconds); webhooks later.
- **Deploy:** systemd services for API, worker, and runners; Postgres may run in Docker.
- **New dependencies:** none planned. Ask before adding one.

Tables: `users`, `github_connections`, `projects`, `board_columns`, `clis`, `agents`, `items` (cards), `tasks`, `runs`, `run_events`, `secrets`, `audit_logs`.

Every external call needs a timeout, retry with backoff where safe to repeat, and explicit errors. Agent runs are not repeated automatically after a worker restart. GitHub events must be idempotent: one issue or PR commit is never processed twice.

## 11. Security

This application runs code based on text from the internet.

- Issue, PR, comment, and diff contents are **untrusted data**, including for the orchestrator. Orchestrator output is validated before use.
- No service has sudo. Agent and verification processes run as two separate Linux users; neither can read the harness configuration, encryption key, or database, and verification cannot read CLI credentials.
- Agents receive only their CLI credentials. The GitHub token is never given to them; the harness performs all GitHub operations.
- The harness never runs Git in a directory an agent has written to; changes are passed back as a patch.
- Changes to `.github/workflows/` or `.github/actions/` go to **Needs You**.
- Secrets are encrypted (AES-GCM), write-only in the UI, and redacted from logs.
- CLIs installed from the web are owned by the installer user; jobs cannot change them. Recipes are pinned in code, the client sends only a CLI name, and every install is audited.
- A CLI sign-in shows only https links on that CLI's own hosts; its output is never logged.
- CPU, memory, and time limits; the whole process group is killed on completion.

With `auto_approval` on, agent code reaches the main branch without a human reading it. Instructions injected through an issue or PR can get through if the reviewer is also fooled. The risk is highest on public repos, especially with `auto_approval_external`.

Risk accepted in v1: CLIs need network access, so a prompt-injected agent could leak its CLI credentials. Use keys with spending limits. Container isolation is planned for v2.

## 12. Boilerplate changes (M0)

1. Google sign-in currently accepts any account: add `ALLOWED_EMAILS`.
2. Remove the `admin`/`user` roles, `ADMIN_EMAILS`, and the Users page.
3. `JWT_SECRET` has a default in `internal/config/config.go`: remove it.
4. `Dockerfile` uses Go 1.23 while `go.mod` requires 1.26.
5. Add server timeouts and graceful shutdown.
6. Enable `noUncheckedIndexedAccess` and `exactOptionalPropertyTypes`.
7. Fix the UI debt listed in the boilerplate `CLAUDE.md`.
8. Translate Indonesian UI strings, error messages, comments, and documentation to English.

## 13. Milestones

Each milestone is split into PRs under 200 lines.

| | Scope | Done when |
|---|---|---|
| M0 | Copy boilerplate, §12 | Tests, vet, and build are green |
| M1 | Spike and adapters for 4 CLIs, CLIs page | All four pass **Test** from the web |
| M2 | Connect GitHub, projects, agent team | Onboarding completes from the web |
| M3 | Board, worker, one implementer, verification, draft PR | One `vaultix` issue becomes a PR |
| M4 | Orchestrator, delegation, review, approve & merge | One bug and one feature reach Done |
| M5 | Automatic PR review, auto approval, cost limits, pause | Runs for a week without SSH |

## 14. Testing

Scenarios are written from this PRD before implementation. Minimum 85% coverage. Adapters are tested with recordings of real output.

- **Given** an issue from a non-collaborator with default settings, **then** the card stays in Todo and no agent runs.
- **Given** a Duo team, **when** a bug issue arrives, **then** B implements and A reviews.
- **Given** a team without a reviewer, **then** the card in Review waits for a human.
- **Given** invalid orchestrator output twice, **then** Needs You.
- **Given** a board with the Simple preset, **when** a card enters `review`, **then** it shows in Progress with a "waiting for review" badge.
- **Given** a column that still has a status mapped, **when** the user deletes it, **then** they are asked for a target column.
- **Given** `auto_approval` on and review and all checks pass, **then** the PR is merged and the card is `done`.
- **Given** `auto_approval` on but CI is red, **then** no merge and the card is `needs_human`.
- **Given** a new commit after a passing verdict, **then** no merge until it is reviewed again.
- **Given** `auto_approval_external` off, **when** an external PR passes review, **then** it waits for human approval.
- **Given** a PR from a fork, **then** no command from the repo is executed.
- **Given** the same GitHub event is read twice, **then** there is only one card.

Other required cases: empty issue, very large output, broken JSON, two workers taking the same task, cancel while running, worker restart, GitHub connection revoked.

## 15. Open questions

1. Is the `redantworks/antline` repo public or private? The license is decided: MIT (see `LICENSE`).
2. Target server: distro, specs, public or LAN?
3. Do CLI logins use subscriptions or API keys? Check each vendor's terms for automation.
4. Is it for your own use, or for others to self-host or use as a hosted service? The latter changes §3.
