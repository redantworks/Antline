# Technical Specification — Antline

Status: draft, 2026-12-31. Implements [PRD.md](PRD.md). No code written yet.

Items marked **(verify)** are assumptions to prove before relying on them.

## 1. Processes

One Go binary, five services, four Linux users.

```text
browser ──HTTPS──> api ──┐
                         ├── Postgres
                worker ──┘
                 │    │
     unix socket │    │ unix socket
                 v    v
         runner(agent)  runner(verify)
```

| Service | Command | Linux user | Holds |
|---|---|---|---|
| API | `antline api` | `antline` | session secret, master key, database |
| Worker | `antline worker` | `antline` | same, plus GitHub App key |
| Agent runner | `antline runner --role=agent` | `antline-agent` | CLI credentials |
| Verify runner | `antline runner --role=verify` | `antline-verify` | nothing |
| CLI installer | `antline runner --role=install` | `antline-installer` | nothing; alone owns `/opt/antline/cli` |

No service has sudo. Separate runner services give user isolation without privilege switching. Verification executes repository code, so it must not be able to read CLI credentials.

The runners serve HTTP over sockets in `/run/antline/`. In production systemd creates them (`antline-runner-*.socket`): socket and directory belong to `root:antline` (0660, 0750) and the runner receives the listening descriptor. Jobs run as the runner's user, so they can neither replace the socket nor connect to it. An activated runner also refuses peers with its own user ID, refuses a socket directory it can change, and marks itself undumpable so that jobs cannot ptrace it. A runner that creates its own socket (development) has isolation off and says so.

| Runner endpoint | Purpose |
|---|---|
| `GET /clis` | detection, version, login status, models |
| `POST /clis/{name}/login`, `/logout` | credentials passed in the body, then to CLI stdin |
| `POST /clis/{name}/oauth` | start the CLI's own OAuth login (section 6) |
| `GET`/`DELETE /clis/{name}/oauth/{id}`, `POST .../input` | poll it, cancel it, pass it the pasted code |
| `POST /jobs` | run a job; response streams NDJSON events |
| `DELETE /jobs/{id}` | kill the job |

The verify runner implements only `/jobs`.

The installer has no `/jobs`. It has its own root-owned socket, `/run/antline/install/installer.sock`, and two endpoints: `GET /installs` and `POST /installs/{name}`, which reads no body.

**Installer** (`runner/install.go`, `runner/recipes.go`). One recipe per CLI, fixed in code: version, artifact URL per architecture (linux amd64 and arm64), exact size and digest.

| CLI | Version | Artifact | Digest taken from |
|---|---|---|---|
| claude | 2.1.358 | binary from `downloads.claude.ai/claude-code-releases` | SHA-256 in the release manifest, GPG signature checked when pinning |
| codex | 0.177.3 | `codex-package-*-linux-musl.tar.gz` of GitHub release `rust-v0.177.3` | SHA-256 in `codex-package_SHA256SUMS` |
| opencode | 2.5.1 | npm tarball `@opencode/cli-linux-x64-baseline` or `-arm64` | SHA-512 `dist.integrity` |
| muse | 1.5.5-R11585.1 | binary from Meta's `lookaside.facebook.com` | SHA-256 in the release manifest (unsigned) |
| agy | 1.6.7 | `tar.gz` from `storage.googleapis.com/antigravity-public` | SHA-512 in the release manifest (unsigned) |

The download goes to a staging directory inside the CLI directory, over https only, with redirects limited to the recipe's hosts, three attempts with backoff for network errors, and 20 minutes in total. Archives may hold only regular files and directories with local paths. The new version is renamed into `<dir>/<name>/<version>+<random>` and `<dir>/bin/<name>` is switched with one rename; older versions are then removed. Any failure leaves the previous version. No program is executed. The agent runner appends `<dir>/bin` to its `PATH`; when activated it keeps it only if it cannot write it. Without socket activation the installer refuses to start unless `ANTLINE_ALLOW_INSECURE_INSTALL=1`, and the UI shows that isolation is off. The API audits the start (`cli.install`) and the outcome (`cli.install_done`, `cli.install_failed`), then rescans.

Raising a version means updating the URL, size and digest together from the vendor's release metadata.

## 2. Code layout

Follows the boilerplate (`domain → repository → usecase → delivery/http`).

```text
cmd/antline                 subcommands: api, worker, runner
internal/config
internal/domain             entities, statuses, errors
internal/repository         GORM + interfaces
internal/usecase
internal/delivery/http      handlers, middleware, SSE
internal/agentcli           claude.go, codex.go, opencode.go, muse.go, agy.go
internal/runner             job execution and socket server
internal/orchestrator       state machine, delegation, merge policy
internal/github             app auth, REST client, poller
internal/workspace          bundles, clones, patches
web/src/features/{auth,onboarding,board,agents,clis,projects,settings,activity}
```

No new Go or npm dependencies are planned: `net/http`, `os/exec`, `crypto/*`, the existing `golang-jwt`, and native drag and drop. shadcn components add their own Radix packages.

## 3. Workspaces and Git

The harness never runs `git` inside a directory an agent has written to, because `.git/config` and hooks there could execute code as the harness user. Linked worktrees share a Git directory, so they are not used.

1. The worker keeps a bare mirror per project (`/var/lib/antline/repos`) and writes a `git bundle` of the base commit to the spool directory.
2. The runner clones the bundle into a fresh job directory in its own home. Every job, and every CLI status check, login and logout, also gets an empty `HOME` and `TMPDIR` holding only that CLI's credential files (`agentcli.CredentialFiles`). The runner's home is just the store they are copied from. A login or logout writes its changes back; a job may only refresh an existing JSON credential that did not change meanwhile, never Antline's own `*_credential.json` and never OpenCode's database (a token rotated there is lost, see README). Nothing else a job writes to `HOME` (hooks, settings, programs, caches) reaches a later job. Verification therefore downloads its dependencies every time.
3. The agent edits files. The runner returns `git diff --binary <base>` (including new files) as the result.
4. The worker validates the patch: size limit (default 5 MB), no paths under `.git/`, no symlinks leaving the tree, no `.github/workflows/` or `.github/actions/` (otherwise `needs_human`). Secrets are looked for in the resulting file contents and names, not only in the patch text, which compresses binary files (`workspace.PatchLeaks`).
5. The verify runner clones the same bundle, applies the patch, and runs the verification commands.
6. The worker applies the patch to its own clean clone, commits with hooks disabled, and pushes to `antline/issue-<n>`.

**Pushing a branch runs CI.** Workflows triggered by `push` or `pull_request` run the pushed code with the repository's Actions secrets before anyone has reviewed it. Blocking `.github/workflows/` and `.github/actions/` stops a patch from redefining the workflow, not from changing the scripts, build files or local actions elsewhere that it runs. Keep valuable secrets in protected environments, or restrict `antline/*` branches.

Later tasks on the same item start from the pushed branch. Job directories are deleted when the job ends.

## 4. Data model

GORM AutoMigrate, as in the boilerplate. All timestamps UTC.

| Table | Key columns |
|---|---|
| `users` | `google_sub` (unique), `email`, `name`, `avatar_url` |
| `github_connections` | `user_id` (unique), `github_user_id` (unique), `login`, user token (encrypted), `revoked` |
| `projects` | `user_id`, `repo_id` (unique), `full_name`, `default_branch`, `verify_commands`, `auto_process_from`, `auto_approval`, `auto_approval_external`, `daily_task_limit`, `daily_budget_usd`, `paused` |
| `board_columns` | `project_id`, `name`, `position`, `statuses[]` |
| `clis` | `name` (unique), `path`, `version`, `status`, `models` (json), `checked_at` |
| `agents` | `project_id`, `name`, `cli`, `model`, `roles[]`, `instructions`, `concurrency`, `enabled` |
| `items` | `project_id`, `kind` (issue/pr), `number`, `type`, `status`, `manual_column_id`, `snapshot` (json), `branch`, `pr_number`, `head_sha` |
| `tasks` | `item_id`, `kind` (plan/implement/review), `seq`, `agent_id`, `state`, `head_sha`, `lease_until`, `attempt` |
| `runs` | `task_id`, `agent_snapshot` (json), `state`, `exit_code`, `tokens_in`, `tokens_out`, `cost_usd` (nullable), `patch`, `result` (json) |
| `run_events` | `run_id`, `seq`, `type`, `payload` |
| `secrets` | `name`, `ciphertext`, `nonce` |
| `audit_logs` | `user_id`, `action`, `target`, `detail` |

`projects` also holds `installation_id` and `access_error` (why GitHub cannot be used; empty when usable).

`items` also holds `reviewed_sha` with `reviewed_base_ref` and `reviewed_base_sha` (the head and base the passing verdict judged), `noted_sha` (the head whose approval note was posted), `merge_attempts` (failed automatic merges, at most 3), and `github_closed` (the issue or PR is closed on GitHub). `runs.agent_snapshot` includes `agent_id`, so reviewer selection still excludes an implementer after a task is reassigned.

Constraints: unique `items(project_id, kind, number)` and unique review task per `(item_id, head_sha)`. These make GitHub events idempotent. `run_events` older than 30 days are deleted.

## 5. State and queue

### 5.1 Item status

| From | Event | To |
|---|---|---|
| — | issue or PR detected | `todo` |
| `todo` | auto processing allowed, or **Process** | `in_progress` (PR: `review`) |
| `in_progress` | patch verified, PR opened | `review` |
| `review` | changes requested, rounds left | `in_progress` |
| `review` | merged on GitHub or by the harness | `done` |
| any | retries or rounds exhausted, unclear, merge refused | `needs_human` |
| `needs_human` | **Retry** | `in_progress` (PR: `review`) |
| any | closed on GitHub | `done` |

Only `internal/orchestrator` changes status, in the same transaction that creates the next task.

### 5.2 Task queue

```sql
SELECT id FROM tasks
WHERE state = 'queued'
ORDER BY created_at
FOR UPDATE SKIP LOCKED
LIMIT 1;
```

The claim also checks pause flags, daily limits, agent concurrency, and CLI status. The worker renews `lease_until` while the job runs. An expired lease marks the run `failed` and the item `needs_human`; agent runs are never replayed automatically.

Defaults: 30 minutes per agent run, 15 minutes per verification, 2 verification retries, 2 review rounds, 5 tasks per issue.

**Cost limits.** `cost_usd` is stored only when the CLI reports it, and the budget applies only to those runs. Runs without cost data are bounded by time, step limits, and the daily task count. The UI says so.

## 6. CLI adapters

The contract is `internal/agentcli/contract.go`; `Parse` returns `[]Event`, because one output line can carry several. Flags follow the M1 spike (`internal/agentcli/testdata/SPIKE.md`; development machine, claude 2.1.358, codex-cli 0.177.3, opencode 2.5.1, Muse Code 1.5.5). Adapter tests assert the exact argv and environment. The caller runs argv in `Job.Dir` with exactly the returned environment.

| CLI | Every run | Write mode adds | Read-only mode adds | Prompt | Schema | Step limit |
|---|---|---|---|---|---|---|
| Claude | `claude -p --output-format stream-json --verbose --no-session-persistence --setting-sources user --strict-mcp-config --permission-mode dontAsk` | `--tools` and `--allowedTools` `Read,Grep,Glob,Edit,Write,Bash` | `--tools Read,Grep,Glob` | stdin | `--json-schema <json>` | `--max-turns` |
| Codex | `codex exec --json --ephemeral --ignore-user-config --ignore-rules --skip-git-repo-check -C <dir> -` | `-s workspace-write` | `-s read-only --disable shell_tool --disable unified_exec` | stdin | `--output-schema <file>` | none |
| OpenCode | `opencode run --standalone --format json --auto` | - | env `OPENCODE_CONFIG_CONTENT` denying all but `read`, `glob`, `grep` | stdin | in the prompt, validated by the harness | none |
| Muse | `muse exec --json --approval-mode never --contributor-mode off --workspace <dir> --prompt-file <f>` | - | `--disable-write --disable-shell --disable-web-tools` | file | `--output-schema <file>` | `--max-model-steps` |
| agy (**unverified**) | `agy --no-server --input-format stream-json --output-format stream-json --disable-slash-commands` | `--mode accept-edits --sandbox --settings <json>` | **refused** | stdin, one `user` message | `--json-schema <json>` | none |

Notes:
- **agy is unverified**: built from antigravity.google/docs/cli (headless, reference, permissions, hooks, workspace trust, install) and never run; its fixture is synthetic. It has no documented read-only mode (`--mode plan` only prefixes the prompt), so read-only jobs are refused. Deny rules passed through `--settings` might give one; that is untested. The write settings are `toolPermission: proceed-in-sandbox`, `enableTerminalSandbox: true`, `allowNonWorkspaceAccess: false`: commands needing approval are denied, and without a working sandbox that is every command. `--dangerously-skip-permissions` is never passed.
- Claude `plan` mode is not read-only (it wrote a file) and is not used.
- **Codex read-only still allows command execution** (spike). Decision: read-only jobs stay allowed, limited by the sandbox, which blocks writes and network access (both observed with `codex sandbox -P :read-only`). Files readable by the agent user, including CLI credentials, stay readable; known secrets are redacted from output. The two `--disable` flags remove the shell tools as a second layer.
- Muse `--approval-mode never` **allows** every tool; read-only rests on the disable flags alone.
- Muse contributor mode is a per-run flag, not a model: `--list-models` gives base ids only. The adapter lists each also as `<id>:contributor`; that suffix is stripped and passes `--contributor-mode on`. Every other run, the CLI default included, passes `off`. Meta may use what a contributor run sends for training, and turning it off later may not withdraw it (third-party sources; no Meta primary document found). The flag is accepted by 1.5.5 (checked with the echo provider); no contributor run was made, and whether every model supports it is unverified.
- **OpenCode needs no login.** Without one only free models are listed and the CLI default was `opencode/big-pickle` (2.5.1, proven with a read-only run), so it is `ready`. An expired OpenCode Console login fails even a free model (`Reconnect OpenCode Console`, proven) and lists the paid ones. For free models, and for the CLI default when no login works, such a run gets an empty `XDG_DATA_HOME`, which hides the stored logins without changing them (proven for `auth list` and `models`, not for a run). A paid model keeps the login and reports the expiry. A bad API key is not detected.

Rules:
- argv only, never a shell. The prompt goes through stdin or a file.
- The environment is built from an allowlist: `HOME`, `PATH`, `LANG`, plus the per-CLI variables below.
- Unknown output lines are stored raw as `raw` events. Each run yields at most one `usage` event, holding the run's totals.
- **Repository-supplied CLI configuration (hooks, MCP servers, permission files) must not take effect:**

| CLI | How | Condition |
|---|---|---|
| Claude | `--setting-sources user --strict-mcp-config` | proven |
| Codex | never `--trust`; own `CODEX_HOME=<home>/.antline/codex` | proven with a fresh home. `Isolated()` is false if a project trust is saved there |
| OpenCode | `OPENCODE_DISABLE_PROJECT_CONFIG=1` | proven; undocumented variable, so pin the version and repeat the check after upgrades |
| Muse | never `--trust-workspace` or `--yolo` | proven. `MUSE_NO_AUTO_UPDATE=1` is also set |
| agy | no documented way | **not isolated** (`Isolated()` is false). Repository `.agents/hooks.json` and `.agents/mcp_config.json` may run; headless trust behaviour is undocumented |

User-level configuration still applies: the agent user should have no MCP servers, hooks or plugins of its own.

Unified event:

```json
{"type":"message|tool_call|file_change|usage|error|result|raw","at":"…","data":{}}
```

Login: Codex (`login --with-api-key` or `--with-access-token`, in Antline's `CODEX_HOME`; a manual login must set it too) and Muse (`auth set --api-key-stdin`) read the secret from stdin. A Claude setup token or API key is kept in a `0600` file and passed as `CLAUDE_CODE_OAUTH_TOKEN` or `ANTHROPIC_API_KEY`. OpenCode accepts only `auth import` on stdin, so no key appears in argv.

agy stores a Gemini API key in a `0600` file, passes it as `GEMINI_API_KEY` and sets `modelProvider: gemini` in the agent user's `~/.gemini/antigravity-cli/settings.json`. A Google sign-in is manual (`agy login`, development only: a job gets no keyring), is checked with `agy login --status`, and needs `DBUS_SESSION_BUS_ADDRESS`, which is passed only when no key is stored. `AGY_CLI_DISABLE_AUTO_UPDATE=true` is always set.

**OAuth login** (`agentcli.OAuther`, `runner/oauth.go`). Plain pipes; no flow needs a PTY.

A job runs as the login's user and could write a fake link or code into the login CLI's output through `/proc`, so the agent runner never runs both: a login is refused while a job runs, a job is refused (`423`, the worker waits and retries) while a login is in progress, and what jobs left in the cgroup is killed before a login starts. Output with two different links or codes fails the login. The login process cannot be made undumpable: `execve` resets that.

| CLI | Command | Link hosts | Back to the CLI | Success changes |
|---|---|---|---|---|
| claude | `auth login --claudeai` (`BROWSER=false`, no token variable) | `claude.ai`, `claude.com` | pasted code on stdin, after `Paste code here` | `.claude/.credentials.json`; the token file is removed |
| codex | `login --device-auth` | `auth.openai.com` | nothing | `auth.json` in Antline's `CODEX_HOME` |
| muse | `login` | `auth.meta.com` | nothing | `.config/muse/auth.json` |
| opencode | `auth login <provider> --method <m> --standalone`: `openai` `chatgpt-headless`; `github-copilot`, `xai`, `opencode` `device` (Copilot adds `--answer deploymentType=github.com`) | the provider's | nothing | `opencode.db` |
| agy | none: `agy login --no-browser` exists, but keeps the sign-in in the OS keyring | | | |

- One session per CLI, in a fresh `HOME` seeded like any other call. API key login and logout of that CLI answer 409 meanwhile.
- The session ends on success, failure, cancel, 15 minutes, 5 minutes without a poll, or runner shutdown; its process group and cgroup are killed, and it holds off the idle sweep until then.
- The credential reaches the store only if the CLI exits 0 and a credential file changed.
- The API never streams CLI output. It returns the state, the first https link on an allowed host (no user, port or backslash), the device code, and, after a failure or a rejected code, the CLI's last line with links and secrets removed. Output and the pasted code are not logged.
- The browser polls every 1.5 s, with the random session ID that only the starter received.

Model lists: `agy models`, `codex debug models`, `opencode models`, `muse exec --list-models`; Claude has none. OpenCode's login check is `auth list`: no connection still counts as `ready` (free models). Muse has no status command, so listing models is also its login check.

**Unverified:** Codex success output (no recording: record after `codex login`); the effect of Codex `--disable` and `--ignore-user-config` on a model run; `--output-schema` with Codex; Claude write mode with `--allowedTools`, `--json-schema` combined with `--tools`, and token login; OpenCode prompt on stdin (seen only in the binary) and `auth import`; all logout commands, the key logins, and every OAuth login past the authorization step; MCP tools under Muse read-only; everything about agy; every CLI as `antline-agent` on the target server.

## 7. Orchestration contracts

Both outputs are validated in Go. Invalid output is retried once, then `needs_human`.

Plan (orchestrator, read-only):

```json
{
  "classification": "bug|feature|question|unclear",
  "summary": "string",
  "reply_draft": "string, required for question and unclear",
  "tasks": [{"title": "string", "instructions": "string"}]
}
```

`tasks` has 1–5 entries for `bug` and `feature`, and is empty otherwise. The harness, not the model, chooses role and agent.

Verdict (reviewer, read-only):

```json
{
  "verdict": "pass|changes_requested",
  "summary": "string",
  "findings": [{"file": "string", "line": 1, "severity": "blocker|major|minor", "note": "string"}]
}
```

A `pass` with a `blocker` finding is treated as `changes_requested`.

Prompts keep harness instructions separate from GitHub text, which is wrapped in delimiters and labeled as data. This lowers injection risk but does not remove it; the limits in §3 and §9 are the real controls.

Agent selection: enabled agents of the project with the role and a `ready` CLI, fewest running tasks first. Reviewers exclude every agent that implemented the item.

## 8. GitHub

**App setup.** The first user creates the GitHub App from Settings through the app manifest flow; its private key is stored in `secrets`.

**Permissions:** Contents, Issues, Pull requests (read and write); Checks, Commit statuses, Metadata (read). No Workflows permission.

**Connecting.** The user authorizes the App once (identity). The user access token and its refresh token are stored encrypted; an expiring token (8 h, refresh token 6 months, rotated on use) is refreshed under a lock. A rejected token marks the connection revoked.

**Installations.** The manifest sets `public: true`, because a private App can only be installed on the account that owns it. A public App can be installed by strangers, so the harness never lists installations with the App JWT. It uses the user's token: `GET /user/installations` and `GET /user/installations/{id}/repositories`, where GitHub itself limits the result to what the user can access; repositories without `push`, `maintain`, or `admin` are dropped. An installation that is not in the user's list is 404. The alternative, listing with the App JWT and filtering by membership, was rejected: it enumerates strangers' accounts, needs the organization Members permission, and costs calls per stranger.

**Setup redirect.** `setup_url` is `GET /github/setup`, which needs no session and only redirects to onboarding. GitHub documents that `installation_id` there can be forged, so it is ignored. **(verify)** An install request by a non-owner is reported by third parties to arrive as `setup_action=request` without `installation_id` or `state`; the page then says that approval is pending.

**Per project access.** `projects.installation_id` selects the installation token. Before each poll the worker checks that the owner still has write permission; a removed or suspended installation, or lost permission, sets `access_error` on that project only. Working cards go to `needs_human`, and the mark is cleared by the next successful check. A reinstall gives a new installation ID: listing that account's repositories moves the user's matching projects to it.

**Polling.** Every 60 seconds per project: issues and pull requests updated since the last cursor, with ETags. Back off on rate limit headers.

**Collaborator** means the author has write permission or higher on the repository.

**Pull requests.** Open as draft; if the repository plan does not allow drafts, open a normal PR **(verify for private repos on the free plan)**. Harness PRs are recognized by the stored `pr_number`, not by branch name.

**Review diff.** An external PR is judged on the compare API (`GET /repos/{o}/{r}/compare/{base_sha}...{head_sha}`), a diff of two explicit commits, so a head that moves and moves back cannot swap the content. Its head is never checked out. A harness PR is diffed in the mirror.

**Merge policy** (auto approval), evaluated right before merging:

1. Passing verdict for the current head SHA, on the same base ref and base SHA (otherwise review again); the base must be the default branch.
2. Harness verification passed (not applicable to PRs the harness did not create).
3. All check runs and commit statuses succeeded. Wait 2 minutes for checks to appear. With no checks at all, a harness PR may merge; any other PR goes to `needs_human`.
4. Mergeable, `.github/workflows/` and `.github/actions/` untouched, not paused.
5. `PUT /repos/{o}/{r}/pulls/{n}/merge` with `sha` set, so a late push makes the merge fail.

## 9. Security

- Sign-in requires `email_verified = true` and a match in `ALLOWED_EMAILS`; users are keyed by `google_sub`.
- Every query is scoped by `user_id`. Another user's resource returns 404.
- CSRF double-submit and CSP from the boilerplate stay.
- Secrets use AES-256-GCM with `ANTLINE_MASTER_KEY`; they are never returned by the API.
- Events and comments are redacted for known secret values and token patterns before storage.
- CLI names from the client are checked against a fixed list; a model name only against a pattern that cannot read as an option, so that unlisted models work. Binary paths must be absolute. Extra CLI arguments are not configurable.
- Runner units set `NoNewPrivileges`, `ProtectSystem=strict`, `PrivateTmp`, `MemoryMax`, `CPUQuota`, `TasksMax`.
- Runner socket and fresh job `HOME`: sections 1 and 3. Agent CLIs and toolchains are installed root-owned (`/usr/local` or `/opt/antline`); an activated runner drops `PATH` entries, and refuses manual CLI paths, that it could write. Both runner homes are root-owned except the credential and job directories.
- Each job gets a child cgroup (`Delegate=yes`, so `ProtectControlGroups=no`) that is killed with it, which also ends processes that left the process group. A process that moves itself elsewhere in the service is killed the next time the runner is idle.
- Secrets of every CLI are redacted from every job's events and result, and a patch bringing one into a file is dropped.

Known limits of v1: jobs of all projects share one agent user (and one verify user). A job can therefore read and change the files of a job running at the same time, including a verification in progress; read every CLI credential in the store, send it over the network, or overwrite it (for example with an attacker's account); signal the runner (denial of service); and, if it deliberately leaves its cgroup, keep running while other jobs keep the runner busy. Redaction and patch scanning do not catch re-encoded secrets. All of this needs per-job containers or users (v2). Do not host mutually untrusting users on one server.

## 10. HTTP API

Under `/api/v1`, JSON, cookie auth. Existing auth routes are unchanged.

| Method and path | Purpose |
|---|---|
| `GET /github/connect`, `GET /github/callback`, `DELETE /github/connection` | GitHub connection |
| `GET /github/install` | redirect to install the App on another account |
| `GET /github/setup` | GitHub's return after install or request; no session, no effect |
| `GET /github/installations` | accounts with the App that the user can access |
| `GET /github/installations/{id}/repos` | that account's repositories with write permission |
| `GET/POST /projects`, `GET/PATCH/DELETE /projects/{id}` | projects and settings |
| `GET/PUT /projects/{id}/columns` | board layout, replaced as a whole |
| `GET/POST /projects/{id}/agents`, `PATCH/DELETE /agents/{id}` | agent team |
| `GET /items?project_id=`, `GET /items/{id}`, `PATCH /items/{id}` | cards; PATCH sets the manual column |
| `POST /items/{id}/{process,retry,cancel,approve,send-back}` | card actions |
| `GET /runs/{id}`, `GET /runs/{id}/events` | run detail and log (SSE) |
| `GET /events` | board updates (SSE) |
| `GET /clis`, `POST /clis/scan`, `POST /clis/{name}/{login,logout,test}` | CLI management |
| `POST /clis/{name}/oauth`, `GET`/`DELETE /clis/{name}/oauth/{id}`, `POST .../input` | OAuth sign-in; same auth and CSRF rules |
| `GET /clis/installs`, `POST /clis/{name}/install` | installer status with progress log (polled); start an install. The body must be empty (`{}`) |
| `GET/PATCH /settings`, `POST /settings/pause` | global limits and pause |
| `GET /activity` | audit and cost history |

`GET /items/{id}` returns `diff_complete`, false when the diff is cut or is not the pull request's, and `blocked`, why queued work does not start (empty when nothing blocks it).

Errors keep the boilerplate response shape. SSE resumes with `Last-Event-ID`. The server sets read timeouts globally and write timeouts per request, so SSE streams are not cut.

## 11. Configuration

Boilerplate variables stay, except `ADMIN_EMAILS`, which is removed.

| Variable | Purpose |
|---|---|
| `ALLOWED_EMAILS` | emails or `@domain` entries; required |
| `JWT_SECRET` | required, no default |
| `ANTLINE_MASTER_KEY` | 32 bytes, base64; required by api and worker |
| `ANTLINE_DATA_DIR` | default `/var/lib/antline` |
| `ANTLINE_RUN_DIR` | default `/run/antline` |

Runners and the installer get their own environment files without database or key values.

| Variable (runners and installer) | Purpose |
|---|---|
| `ANTLINE_CLI_DIR` | default `/opt/antline/cli`; where the installer puts CLIs and the agent runner looks |
| `ANTLINE_ALLOW_INSECURE_INSTALL` | `1` lets the installer run without isolation; development only |

## 12. Deployment

`install.sh` creates the four users, directories, systemd service and socket units, and environment files. CLIs are installed from the CLIs page, or root-owned for `antline-agent`; the script checks and prints what is missing. Project toolchains (Go, Node, bun) must be installed for `antline-verify`. Postgres runs locally or in Docker.

For development, both runners may run as the current user. Isolation is then off: the API warns at startup for each runner socket whose directory is not root-owned, and each runner warns when it creates its own socket.

## 13. Testing

- State machine and merge policy: table tests covering every row and condition.
- Adapters: golden files from real CLI output, captured in M1.
- Runner: a fake CLI script for timeout, cancel, huge output, and broken JSON.
- GitHub: `httptest` fake, including duplicate events, rate limits, and a moved head SHA.
- Workspace: malicious patches (`.git/`, symlinks, workflow files).
- Queue and constraints: real Postgres, two concurrent workers.
- Gate per PR: `go vet ./... && go test ./...`, `bun run build`, `aislop scan`. Coverage at least 85%.

## 14. M1 spike checklist

For each of the four CLIs, on the target server:

1. Runs headless as `antline-agent` and never waits for input.
2. Login works without a terminal.
3. Read-only mode cannot write or run commands.
4. A repository containing hooks and MCP config does not execute them.
5. Output format, usage and cost fields, and exit codes are recorded.
6. The sandbox works on that kernel.
