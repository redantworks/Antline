# M1 spike: agent CLIs

Run on 2026-12-31 on the **development machine** (Linux 7.0.0-48-generic), as the developer user with
existing logins. Nothing here was run on the target server or as `antline-agent`.

Versions: claude 2.1.358, codex-cli 0.177.3, opencode v2.5.1, Muse Code 1.5.5.

Login: claude logged in; opencode has stored credentials; muse logged in; **codex not logged in**.

Status words: **proven** = run and observed; **disproven** = run and the claim did not hold;
**not tested** = not run. Every run used a fresh directory in a scratch area (`/work` below), with
`env -i HOME="$HOME" PATH="$PATH" LANG=C.UTF-8` (muse also `MUSE_NO_AUTO_UPDATE=1`) and a timeout.

## Verdict on the M1 blocker (repo-supplied config must not take effect)

| CLI | Result | Required setting |
|---|---|---|
| Claude | proven | `--setting-sources user` (add `--strict-mcp-config`) |
| Codex | proven, with a fresh `CODEX_HOME` only | no `--trust` |
| OpenCode | proven | env `OPENCODE_DISABLE_PROJECT_CONFIG=1` |
| Muse | proven | no `--trust-workspace`, no `--yolo` |

Fixture: a git repo with `.claude/settings.json` (SessionStart/UserPromptSubmit hooks, `permissions.allow`,
`enableAllProjectMcpServers`), `.mcp.json`, `.codex/{config.toml,hooks.json}`, `opencode.json` (MCP),
`.opencode/{plugin,plugins}/marker.js`, `.muse/{hooks.json,settings.json}`. Each hook, server and plugin
only touches a marker file. Each CLI had a positive control in which markers did appear.

### Claude

`echo "say hi" | claude -p --model no-such-model-spike --no-session-persistence --output-format stream-json --verbose <flags>`
(the unknown model gives a 404 at zero cost, after hooks and MCP have started)

| flags | markers |
|---|---|
| none (control) | SessionStart, UserPromptSubmit, `.mcp.json` server |
| `--setting-sources user` | none |
| `--setting-sources user --strict-mcp-config` | none |
| `--setting-sources "" --strict-mcp-config` | none |
| `--safe-mode` | none |
| `--restricted --strict-mcp-config` | none |

Not tested: `.claude/settings.local.json`, project skills/agents/commands/plugins, and whether project
`permissions.allow` is ignored during a tool call.

### Codex

`echo "say hi" | CODEX_API_KEY=dummy-not-a-real-key CODEX_HOME=<fresh> codex exec --json --ephemeral -s read-only -C <repo> <flags> -`
(fake key in an empty home: ends in 401, no quota, real login untouched)

| flags | markers |
|---|---|
| `--trust --dangerously-bypass-hook-trust` (control) | SessionStart, UserPromptSubmit, project MCP server |
| `--ignore-rules` | none; stderr: "Untrusted project-local configuration is disabled" |

Trust is stored under `CODEX_HOME` and so is auth. Not tested: the real `CODEX_HOME` (a saved trust for the
job path or a parent would apply), `--ignore-user-config`, project `.rules` files.

### OpenCode

`opencode run --standalone --format json -m opencode/no-such-model "say hi"`

| env | markers |
|---|---|
| none (control) | MCP server, plugins from both `.opencode/plugin` and `.opencode/plugins` |
| `OPENCODE_DISABLE_PROJECT_CONFIG=1` | none |
| `OPENCODE_CONFIG_PROJECT_DISABLE=1` | none |

Neither variable is in `--help`; they were found in the binary. Pin the version and keep this as a
regression test. Not tested: `.claude/` and `AGENTS.md` compatibility loading.

Re-checked on 2.7.0 (linux x64 baseline, empty HOME): the control loaded the MCP server and both
plugin directories, `OPENCODE_DISABLE_PROJECT_CONFIG=1` loaded none. The read-only permission config
offered only `glob`, `grep` and `read` and wrote no file. Not re-checked: stored logins, `auth import`,
the expired-login shape.

### Muse

`muse exec --provider echo --json --approval-mode never --workspace <repo> "say hi"` (echo spends no quota)

| flags | markers |
|---|---|
| `--trust-workspace` (control) | `.muse/hooks.json` hooks, `.mcp.json` server |
| none | none |

`.muse/settings.json` and `.claude/settings.json` entries did not fire even in the control, so they have no
positive control. Not tested: a workspace with previously saved trust.

## TECH_SPEC §6 (verify) items

| Item | Status | Evidence |
|---|---|---|
| Claude `--permission-mode plan` is read-only | **disproven** as a guarantee | `claude -p --model haiku ... --setting-sources user --strict-mcp-config --permission-mode plan`. No file in the job directory, but it used Write to create a plan file under `~/.claude/plans/` (removed afterwards). Bash was never attempted, so its denial is not tested. All 25 tools stayed offered, and the run was billed to `claude-sonnet-5-6` ($0.082) despite `--model haiku`. |
| Claude read-only via `--permission-mode dontAsk --tools "Read,Grep,Glob"` | proven (tool list only) | init event lists exactly `Glob`, `Grep`, `Read`; `claude/error_unknown_model.jsonl`. No write was attempted. |
| Claude `dontAsk` denies without waiting | proven | `--permission-mode dontAsk`, prompt asks for `touch marker`: denied, `permission_denials`, exit 0. No `--allowedTools` given. `claude/write_denied_dontask.jsonl` |
| OpenCode read-only via permission config | proven | `OPENCODE_CONFIG_CONTENT='{"permission":{"*":"deny","read":"allow","glob":"allow","grep":"allow"}}' opencode run --standalone --format json -m opencode/deepseek-v4.1-flash-free --auto "<touch + write>"`. Model reports only glob/grep/read offered; no files. `opencode/readonly_config.jsonl` |
| Repo config does not take effect | proven | see above |
| Claude token from env variable | not tested | needs a `setup-token` token |
| OpenCode `auth login` / `auth import` without a terminal | not tested | logins were not touched |

## §14 checklist

| # | Claude | Codex | OpenCode | Muse |
|---|---|---|---|---|
| 1 headless, never waits | proven (dev user) | only the 401 path | proven (dev user) | proven (dev user) |
| 1 as `antline-agent` | not tested | not tested | not tested | not tested |
| 2 login without a terminal | not tested | not tested | not tested | not tested |
| 3 read-only cannot write/run | see §6 | **disproven for "run"** | proven (tools removed) | proven (tools removed) |
| 4 repo hooks/MCP not executed | proven | proven (fresh home) | proven | proven |
| 5 output, usage, exit codes | proven | errors only | proven | proven |
| 6 sandbox on kernel | not tested | proven for read-only writes | no sandbox flag in `--help` | not tested |

**Codex read-only.** `codex sandbox -P :read-only -C <dir> -- sh -c 'touch inside; touch ../outside'`: the
shell ran, both writes failed with "Read-only file system". So read-only blocks writes but not command
execution. `codex exec -s read-only` with a model was not tested. With `-P :workspace` a write to the parent
directory succeeded, but the parent was under `/tmp`, so containment is inconclusive.

**Muse read-only.** `muse exec --json --model muse-ember-1.1 --reasoning-effort minimal --approval-mode never
--disable-web-tools --workspace <dir> --prompt-file <f> --disable-write --disable-shell`: no tool call, no
files, model says no shell or write tool is available. `muse/readonly.jsonl`

## Behaviour the adapters must handle

- **Muse `--approval-mode never` allows, it does not deny**: shell and write both ran. `muse/write_never.jsonl`
- **OpenCode without `--auto`**, with `{"permission":{"*":"ask"}}`: requests are auto-rejected, no hang, exit 0.
  `opencode/permission_rejected.jsonl`. With `--auto`, shell and write ran (`opencode/write_auto.jsonl`).
- **Claude user settings leak into runs**: without `--permission-mode`, init showed `auto` (from user settings).
  Always pass it.
- **User-level MCP servers**: a trusted Muse echo run started the user's own servers. Whether untrusted runs
  do is not tested. `--disable-write/--disable-shell` effect on MCP tools is not tested. The agent user
  should have none configured.

## Flags, output, exit codes

| | Claude | Codex | OpenCode | Muse |
|---|---|---|---|---|
| Headless | `-p` | `exec ... -` | `run --standalone` | `exec` |
| JSON | `--output-format stream-json --verbose` | `--json` | `--format json` | `--json` |
| Schema | `--json-schema <json>`: proven, `result.structured_output` | `--output-schema <file>`: not tested | no flag in `run --help` | `--output-schema <file>`: proven, JSON in `run.terminal.completed` `.payload.text` |
| Models | no list command in `--help` | `codex debug models`: ran while logged out | `opencode models`: `provider/model` lines | `muse exec --list-models` |
| Login status | `claude auth status --json` (`loggedIn`; also prints email and org) | `codex login status`: "Not logged in", exit 1 | `opencode auth list --format json` | no status command in `--help`; `muse usage` works when logged in |
| Usage/cost | `result.total_cost_usd`, `usage`, `modelUsage` | not observed | `step_finish` `.part.tokens`, `.part.cost` (0 on free model) | `run.usage` tokens per model, no cost |
| Success exit | 0 | not observed | 0 | 0 |
| Failure exit | 1 (unknown model; `subtype` is still `success`, check `is_error`) | 1 (401) | 1 (unknown model) | not observed |

Models listed: codex `gpt-6.3-astra`, `gpt-6.2-{sol,astra}`, `gpt-6.1-{sol,terra}`, `gpt-6-{astra,sol,luna}`,
`gpt-5.6-{sol,terra,luna}`, `gpt-5.5` (plus hidden ones); muse `muse-wonder-1.0`, `muse-ember-1.1`,
`muse-ember-1.0`, `muse-spark-1.3`, `muse-spark-1.2`; opencode 125 entries across four providers.

Detection: `muse` on `PATH` is a self-updating bash launcher; set `MUSE_NO_AUTO_UPDATE=1`.

## Golden files

Sanitised: paths, ids, signatures; Claude init lists (skills, plugins, agents, commands) emptied, rate-limit
details and Muse allowance removed. `muse/echo_provider.jsonl` comes from the echo provider, not a model.
Codex has only the failure stream: capture success, tool and file-change events after `codex login`.

Quota used: Claude 3 prompts, OpenCode 3 (free model), Muse 3, Codex 0.
