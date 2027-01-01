# Antline implementation plan

Implements [PRD.md](PRD.md) M1-M5 on top of M0. Specs are not restated here. Where this file and a spec differ, section 1 says why.

**Assumed post-M0 state** (M0 was still uncommitted when read): module `github.com/redantworks/antline`; no user roles, `ADMIN_EMAILS` or Users page; `domain.User.GoogleSub`, `domain.Identity`, `UserRepository.FindByGoogleSub`; `AuthClaims{UserID uint}`; `config.AllowedEmails`; `GET /auth/me` returns `{id,name,email,avatar_url}`; timeouts and shutdown in `cmd/api/server.go` (+ `server_test.go`), with a per-request write deadline; strict TS flags on; only `avatar, button, card` left in `components/ui`. F checks these first and reports differences.

**Rules for every package:** no new Go or npm dependencies (shadcn CLI may add `@radix-ui/*` only); touch only owned files; `contract.go` files are frozen after F (a change is requested from the coordinator, not made locally); tests come from the scenarios in section 6 and are written first; coverage at least 85%; commits under 200 changed lines; a different session reviews each package. `go build` needs `web/dist` (`make web-build`).

Gate: `go vet ./... && go test ./... && (cd web && bun run build) && npx aislop scan --changes --base origin/main`. DB tests use `TEST_DATABASE_URL` (`docker compose up db`); they skip without it, so the gate must set it.

## 1. Contradictions and gaps, with decisions

| # | Issue | Decision |
|---|---|---|
| 1 | PRD §5 and TECH §6 define different adapter interfaces | TECH §6, extended (section 4.2). `Parse` returns `[]Event`: one output line can carry several |
| 2 | TECH §1 shows only the worker using runner sockets; §10 needs the API for scan, login, test | API also dials the agent socket |
| 3 | §10 has no endpoints for the App manifest flow, connection status, manual CLI path | Add `GET /github/connection`, `GET /github/app`, `POST /github/app/manifest`, `GET /github/app/callback`, `PATCH /clis/{name}` |
| 4 | "Change agent" (PRD §8.2) has no endpoint | `PATCH /items/{id}` with `agent_id` |
| 5 | Marking a draft PR ready is GraphQL only | `github` calls `markPullRequestReadyForReview` with `net/http` |
| 6 | SPA CSP `form-action 'self'` blocks the manifest form post | Add `https://github.com` to `form-action` |
| 7 | App key is "worker only" but the API needs it to connect and list repos | Stored encrypted in `secrets`; both read it |
| 8 | No storage for global limits, pause all, review rounds, reason, reply draft, poll cursor | New `user_settings` table and extra columns. "Global" means per user |
| 9 | Unique review task per `(item_id, head_sha)` blocks Retry | Partial unique index on `kind='review'`; Retry requeues the same row |
| 10 | API and worker are separate processes: live updates, cancel | SSE handlers poll the DB every 1 s. Cancel sets `tasks.cancel_requested`; worker sees it at lease renewal (5 s) and calls `DELETE /jobs/{id}` |
| 11 | Runner user cannot read the worker spool | Bundle and patch travel in the `POST /jobs` multipart body; no shared spool |
| 12 | Socket "readable by antline group" without giving runners that group | `/run/antline/{agent,verify}/` owned `antline-<role>:antline`, mode 2750; socket 0660 |
| 13 | Runner runs `git diff` in an agent-written tree | Diff with a fresh git dir outside the job tree, `core.hooksPath=/dev/null`, `core.fsmonitor=false` |
| 14 | "argv only, never a shell" vs user verification command lines | Rule applies to CLIs. Verify runner runs each command with `sh -c` |
| 15 | No verification commands configured | PR is opened and marked unverified; auto merge refused |
| 16 | 1-5 tasks: when to verify, push, open PR | Each implement task is verified, committed, pushed; PR opens after the last. Fix tasks do not count toward 5 |
| 17 | External PR with `changes_requested` has no implementer | Post review, card to `needs_human` |
| 18 | Team lacks the matching implementer role | Use any implementer. No orchestrator or implementer at all: `needs_human` |
| 19 | §9 "model checked against detected values" vs free-text models | Regex `^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$`; must be in the list only when the list is non-empty and CLI is not `claude` |
| 20 | Reply draft for `question`/`unclear` has no send action | v1 shows it for copying. **Open** |
| 28 | Multiple organizations: one installation per connection was too little | One login, `public` App, `installation_id` per project; listings use the user's token only (TECH §8). Replaces the `installation_id` of `GitHubConnection`, `CanAccessInstallation`, `Repos`, and `GET /github/repos` below |
| 29 | A removed installation revoked the whole connection | `projects.access_error` stops that project only; the poller checks the owner's write access and clears it |
| 30 | `agy` cannot run read-only | `CLIName.HasReadOnly`; never orchestrator or reviewer, and no web test |
| 21 | Reopened issue or PR | `done` back to `todo` |
| 22 | Step limit default unset | 100 |
| 23 | Poller could see a harness PR before `pr_number` is saved | `Store.LockProject` (advisory lock) around both open-PR-and-save and PR ingest |
| 24 | Fork PR review | Clone base only; diff goes in the prompt. Head is never checked out |
| 25 | Redaction of the Claude token, which only the runner holds | Runner redacts known credentials; worker redacts token patterns |
| 26 | Copying team or columns, and presets | Client side: GET from source, then POST/PUT. No extra endpoints |
| 27 | No frontend test runner | `bun test` for pure logic; exclude `*.test.ts` from `tsconfig` |

Open, needs the user: PRD §15; #20; M1 recordings need logged-in CLIs and spend quota (never hand-write a "recording"); TECH §6/§14 **(verify)** items, especially repo-config isolation; private-repo draft PR support.

## 2. Impact map per milestone

| M | Files | Key symbols | Packages |
|---|---|---|---|
| M0 (other agent) | `go.mod`, config, domain, auth, users UI, `cmd/api`, Dockerfile, tsconfig | see assumed state | - |
| M1 | `cmd/antline/*`, `internal/{domain,repository,config,agentcli,runner}`, `usecase/cli.go`, `handler/cli.go`, `web/src/features/clis` | `Adapter`, `runner.Client`, `runner.Serve`, `domain.CLI`, `/clis*` | F, A, B, H, E |
| M2 | `internal/github`, `usecase/{github,project,agent}.go`, `spa.go`, `features/{onboarding,projects,agents,settings}` | `github.Client`, `secretbox`, `/github*`, `/projects*`, `/agents*` | C, H, E |
| M3 | `internal/{workspace,orchestrator}`, `cmd/antline/worker.go`, `usecase/{item,run,worker}.go`, `handler/{item,run,events}.go`, `features/board` | `Mirrors`, `PrepareJob`, `Service.Execute`, `Store.Claim`, `/items*`, SSE | B, D, H, E |
| M4 | `orchestrator/{plan,verdict,select,merge}.go`, card detail UI | `ParsePlan`, `ParseVerdict`, `SelectAgent`, `Approve`, `SendBack` | D, H, E |
| M5 | `orchestrator/{pr,policy}.go`, settings and activity, `deploy/` | `EvaluateMerge`, `Claim` limits, `/settings*`, `/activity` | D, F, H, E, G |

## 3. Work packages

**F is done** (uncommitted). M0 matched the assumed state. Differences from the first draft are folded into section 4. Besides its own files, F made these edits in other packages' files so that nothing points at the removed `cmd/api`: `Makefile` and `Dockerfile` build `./cmd/antline` (command `antline api`), `README.md` paths, and `ANTLINE_*` entries in `.env.example`. `CLAUDE.md` still names `cmd/api` in its layout line; it is left for the user. `worker` and the stubbed `runner` subcommands exit with "not implemented".

Order: **F** first, alone. Then **A, B, C, D, H, E, G in parallel** (all compile against F's contracts and stubs). Then **I** (integration). M1 spike (TECH §14) gates A's final parsers and G's unit hardening.

| WP | Owns (nothing else) | Depends on | Work, in order |
|---|---|---|---|
| F foundation | `internal/{domain,repository,config}/**`, `internal/pkg/{jwt,secretbox,redact}/**`, `cmd/antline/main.go`, `contract.go` + `stub.go` in `internal/{agentcli,runner,workspace,github,orchestrator}`, removal of `cmd/api` | M0 | 1 entities, errors; 2 config per subcommand; 3 contracts and stubs; 4 move `cmd/api` (incl. `server.go` and its test) to `cmd/antline/{api,server}.go`, stubs `worker.go`, `runner.go`; 5 repository, AutoMigrate, indexes, `Claim` |
| A agentcli | `internal/agentcli/**` except `contract.go` | F | fake-binary tests; claude, codex, opencode, muse; golden files in `testdata/`; login/logout |
| B runner+workspace | `internal/{runner,workspace}/**` except `contract.go`, `cmd/antline/runner.go` | F (A's `New` at runtime only; tests use a fake adapter) | job dir and patch checks; server, process group kill; client; verify jobs; mirrors, commit, push |
| C github | `internal/github/**` except `contract.go` | F | app JWT, tokens; manifest, OAuth; REST, ETag, rate limit, retry; GraphQL ready; `Poll` |
| D orchestrator | `internal/orchestrator/**` except `contract.go` | F | pure functions (transition, parse, select, merge policy); sink; execute plan/implement/review; actions; PR flow |
| H usecase+API+worker | `internal/usecase/**`, `internal/delivery/http/**`, `cmd/antline/{api,server,server_test,worker}.go` | F | CLI (M1); GitHub, projects, agents, columns (M2); items, runs, SSE, worker loop (M3); settings, activity (M5) |
| E web | `web/**` except `web/embed.go` | section 5 | types + api clients; CLIs; onboarding, agents, projects; board; card detail + log; settings, activity |
| G deploy | `deploy/**`, `Dockerfile`, `docker-compose.yml`, `Makefile`, `.env.example`, `README.md` | F (names) | build `bin/antline`; `deploy/install.sh`; 4 units, env files, tmpfiles; README |
| I integration | fixes routed to the owners | all | delete leftover stubs; end-to-end with fake CLI and fake GitHub; coverage; review |

`cmd/antline/{api,server,worker,runner}.go` are created by F and handed to H/B once F is merged. Each owner deletes the `stub.go` it replaces (`workspace.JobDir`, `NewMirrors`, `ValidatePatch`, `github.Poll` and the pure orchestrator functions live there too).

Worker loop (H, `usecase/worker.go`): claim every 2 s; renew lease and check cancel every 5 s; `Service.Reconcile` (which expires leases) every 30 s; `github.Poll` per project every 60 s; CLI rescan every 5 min; prune `run_events` daily.

## 4. Package contracts

Dependency direction: `domain` <- `repository`, `agentcli`, `workspace`, `github` <- `runner` <- `orchestrator` <- `usecase` <- `delivery/http`. `runner` imports `agentcli`.

### 4.1 `internal/domain`, `config`, `pkg`

```go
type ItemKind string    // "issue","pr"
type ItemType string    // "","bug","feature","question","unclear"
type Status string      // "todo","in_progress","review","needs_human","done"
type TaskKind string    // "plan","implement","review"
type TaskState string   // "queued","running","succeeded","failed","canceled"
type RunState string    // "running","succeeded","failed","canceled"
type AgentRole string   // "orchestrator","bug_fixer","feature_builder","reviewer"
type CLIName string     // "claude","codex","opencode","muse","agy"
type CLIState string    // "ready","not_logged_in","error","not_installed"
type AutoProcess string // "collaborators","everyone"
type JobMode string     // "read_only","write"
type EventType string   // "message","tool_call","file_change","usage","error","result","raw"
// Constants: <Type><Value>, e.g. StatusNeedsHuman, RoleBugFixer.

type Event struct { Type EventType `json:"type"`; At time.Time `json:"at"`; Data json.RawMessage `json:"data"` }
type MessageData struct { Text string `json:"text"` }            // message, error, raw
type ResultData struct { Text string `json:"text"`; Output json.RawMessage `json:"output,omitempty"`; IsError bool `json:"is_error"` }
type Usage struct { TokensIn int64 `json:"tokens_in"`; TokensOut int64 `json:"tokens_out"`; CostUSD *float64 `json:"cost_usd"` } // usage event data

type PlanTask struct { Title string `json:"title"`; Instructions string `json:"instructions"` }
type Plan struct { Classification ItemType `json:"classification"`; Summary string `json:"summary"`; ReplyDraft string `json:"reply_draft"`; Tasks []PlanTask `json:"tasks"` }
type Finding struct { File string `json:"file"`; Line int `json:"line"`; Severity string `json:"severity"`; Note string `json:"note"` }
type Verdict struct { Verdict string `json:"verdict"`; Summary string `json:"summary"`; Findings []Finding `json:"findings"` }
type CheckResult struct { Command string `json:"command"`; ExitCode int `json:"exit_code"`; Output string `json:"output"` } // last 64 KiB
type RunResult struct { Plan *Plan `json:"plan,omitempty"`; Verdict *Verdict `json:"verdict,omitempty"`; Checks []CheckResult `json:"checks,omitempty"` }
type Snapshot struct { Title, Body, Author, URL string; Labels []string; AuthorIsCollaborator, Fork bool; BaseRef string } // json tags snake_case
type AgentSnapshot struct { Name string; CLI CLIName; Model string; Roles []AgentRole; Instructions string }            // json tags snake_case

// existing: ErrNotFound, ErrUnauthorized, ErrForbidden, ErrInvalidInput. F adds (H maps them in response.go):
var ErrConflict /*409*/, ErrInvalidState /*409*/, ErrNotConnected /*409*/, ErrUnavailable /*503*/ error

const (
  AgentRunTimeout = 30*time.Minute; VerifyTimeout = 15*time.Minute; LeaseDuration = 2*time.Minute
  MaxVerifyRetries = 2; MaxReviewRounds = 2; MaxPlanTasks = 5; MaxSteps = 100
  MaxPatchBytes = 5<<20; ChecksGrace = 2*time.Minute; EventRetention = 30*24*time.Hour
)
```

Entities (all have `ID uint`, `CreatedAt`, `UpdatedAt` unless noted; slices and maps use `gorm:"serializer:json"`; secrets and patches are `json:"-"`):

| Struct | Fields beyond the above |
|---|---|
| `User` | unchanged from M0 |
| `GitHubConnection` | `UserID` uniq, `GitHubUserID int64` uniq, `Login string`, `TokenCiphertext`, `TokenNonce []byte`, `Revoked bool` |
| `Project` | `UserID`, `RepoID int64` uniq, `FullName`, `DefaultBranch string`, `VerifyCommands []string`, `AutoProcessFrom AutoProcess`, `AutoApproval`, `AutoApprovalExternal bool`, `DailyTaskLimit int` (0 = none), `DailyBudgetUSD float64` (0 = none), `Paused bool`, `PollSince time.Time`, `PollETag string` |
| `BoardColumn` | `ProjectID`, `Name string`, `Position int`, `Statuses []Status` |
| `CLI` | `Name CLIName` uniq, `Path`, `ManualPath`, `Version`, `Detail string`, `Status CLIState`, `Models []string`, `Isolated bool`, `CheckedAt time.Time` |
| `Agent` | `ProjectID`, `Name string`, `CLI CLIName`, `Model string`, `Roles []AgentRole`, `Instructions string`, `Concurrency int` (>=1), `Enabled bool` |
| `Item` | `ProjectID`, `Kind`, `Number int`, `Type`, `Status`, `ManualColumnID *uint`, `Snapshot`, `Branch string`, `PRNumber int`, `HeadSHA string`, `ReviewRounds int`, `Reason`, `ReplyDraft string`, `PreferredAgentID *uint`, `ReviewedSHA string` (passing verdict), `ChecksWaitSince *time.Time` |
| `Task` | `ItemID`, `Kind`, `Seq int`, `AgentID uint`, `State`, `Title`, `Instructions string`, `HeadSHA string`, `LeaseUntil *time.Time`, `StartedAt *time.Time` (last claim; daily task limit), `Attempt int`, `CancelRequested bool` |
| `Run` | `TaskID`, `AgentSnapshot`, `State`, `ExitCode int`, `TokensIn`, `TokensOut int64`, `CostUSD *float64`, `Patch []byte`, `Result RunResult` |
| `RunEvent` (no UpdatedAt) | `RunID`, `Seq int64` uniq with RunID, `Type EventType`, `Payload json.RawMessage` |
| `Secret` | `Name` uniq, `Ciphertext`, `Nonce []byte` |
| `AuditLog` (no UpdatedAt) | `UserID` (0 = system), `ProjectID` (0 = none), `RunID` (0 = none, gives the entry its cost), `Action`, `Target`, `Detail string` |
| `UserSettings` | `UserID` uniq, `Paused bool`, `DailyTaskLimit int`, `DailyBudgetUSD float64` |

```go
// config
func LoadAPI() (*Config, error)    // replaces Load; DATABASE_URL has no default; M0 fields (incl. AllowedEmails) plus MasterKey []byte, DataDir, RunDir
func LoadWorker() (*Config, error) // DB, MasterKey, DataDir, RunDir
func LoadRunner(role string) (*RunnerConfig, error) // {Role, SocketPath, HomeDir}; never reads DB or key
func AgentSocket(runDir string) string   // runDir/agent/runner.sock
func VerifySocket(runDir string) string  // runDir/verify/runner.sock

// secretbox
func New(key []byte) (*Box, error)
func (b *Box) Seal(plain []byte) (ciphertext, nonce []byte, err error)
func (b *Box) Open(ciphertext, nonce []byte) ([]byte, error)
// redact
func New(known ...string) *Redactor
func (r *Redactor) Bytes(b []byte) []byte
```

`repository` (`UserRepository` stays as is). Not found is `domain.ErrNotFound`; unique violation is `domain.ErrConflict`. `*For` methods scope by owner.

```go
type Store interface {
  Tx(ctx context.Context, fn func(Store) error) error
  LockProject(ctx context.Context, projectID uint) (unlock func(), err error)

  Connection(ctx, userID uint) (*domain.GitHubConnection, error)
  SaveConnection(ctx, c *domain.GitHubConnection) error
  DeleteConnection(ctx, userID uint) error

  Projects(ctx, userID uint) ([]domain.Project, error) // userID 0 = all, for the worker
  Project(ctx, id uint) (*domain.Project, error)
  ProjectFor(ctx, userID, id uint) (*domain.Project, error)
  SaveProject(ctx, p *domain.Project) error
  DeleteProject(ctx, id uint) error
  Columns(ctx, projectID uint) ([]domain.BoardColumn, error)
  ReplaceColumns(ctx, projectID uint, cols []domain.BoardColumn) error // keeps IDs given; clears orphaned item.ManualColumnID

  Agents(ctx, projectID uint) ([]domain.Agent, error)
  Agent(ctx, id uint) (*domain.Agent, error)
  AgentFor(ctx, userID, id uint) (*domain.Agent, error)
  SaveAgent(ctx, a *domain.Agent) error
  DeleteAgent(ctx, id uint) error
  RunningByAgent(ctx, projectID uint) (map[uint]int, error)

  CLIs(ctx) ([]domain.CLI, error)
  SaveCLI(ctx, c *domain.CLI) error // upsert by name

  Item(ctx, id uint) (*domain.Item, error)
  ItemFor(ctx, userID, id uint) (*domain.Item, error)
  ItemForUpdate(ctx, id uint) (*domain.Item, error) // inside Tx
  ItemByNumber(ctx, projectID uint, kind domain.ItemKind, number int) (*domain.Item, error)
  ItemByPR(ctx, projectID uint, pr int) (*domain.Item, error)
  Items(ctx, userID, projectID uint, changedSince time.Time) ([]domain.Item, error) // zero = no filter
  SaveItem(ctx, i *domain.Item) error

  Enqueue(ctx, t *domain.Task) error
  Claim(ctx, lease time.Duration) (*domain.Task, error) // ErrNotFound if none; claimers serialized by advisory lock + SKIP LOCKED; pause, daily limits (UTC day), agent concurrency, CLI ready, enabled, one running task per item
  RenewLease(ctx, taskID uint, lease time.Duration) (cancelRequested bool, err error)
  SaveTask(ctx, t *domain.Task) error
  Tasks(ctx, itemID uint) ([]domain.Task, error)
  CancelTasks(ctx, itemID uint) error // queued: canceled; running: CancelRequested
  ExpireLeases(ctx, now time.Time) ([]domain.Task, error) // marks task and run failed

  SaveRun(ctx, r *domain.Run) error
  Runs(ctx, taskID uint) ([]domain.Run, error)
  RunFor(ctx, userID, id uint) (*domain.Run, error)
  AppendEvent(ctx, runID uint, e domain.Event) error // assigns seq
  Events(ctx, runID uint, afterSeq int64, limit int) ([]domain.RunEvent, error)
  PruneEvents(ctx, before time.Time) error

  Settings(ctx, userID uint) (*domain.UserSettings, error) // zero value if absent
  SaveSettings(ctx, s *domain.UserSettings) error
  Secret(ctx, name string) (*domain.Secret, error)
  PutSecret(ctx, s *domain.Secret) error
  Audit(ctx, a *domain.AuditLog) error
  Activity(ctx, userID, projectID, beforeID uint, limit int) ([]ActivityRow, error)
  CostSince(ctx, userID, projectID uint, since time.Time) (float64, error)
}
type ActivityRow struct { domain.AuditLog; CostUSD *float64 } // ProjectID comes from AuditLog
func NewStore(db *gorm.DB) Store
```

(`ctx` means `ctx context.Context`.)

Behaviour beyond the signatures (details in `repository/store.go`): `Save*` with an ID never re-inserts a deleted row (`ErrNotFound`); `SaveTask` never changes `LeaseUntil` or `CancelRequested`; `SaveCLI` writes every field including `ManualPath`, so load before saving scan results; `ReplaceColumns` sets positions from slice order; `RenewLease` returns `ErrNotFound` when the task is no longer running (stop the job); `DeleteProject` cascades. A queued task whose agent is deleted or disabled is never claimed, so D must reassign or fail it. `ErrConflict` inside `Tx` aborts that transaction.

### 4.2 `internal/agentcli`

```go
type Status struct { State domain.CLIState; Path, Version, Detail string }
type Job struct {
  Dir, Prompt, PromptFile, Model, SchemaFile string // runner writes PromptFile and SchemaFile outside Dir
  Mode domain.JobMode
  Schema []byte // nil = none
  MaxSteps int
}
type Credential struct { Method string `json:"method"`; Secret string `json:"secret"`; Provider string `json:"provider,omitempty"` } // Method: "token","api_key","import"
type Adapter interface {
  Check(ctx context.Context) (Status, error)
  Models(ctx context.Context) ([]string, error)
  Command(j Job) (argv []string, env []string, stdin io.Reader, err error)
  Parse(line []byte) ([]domain.Event, error) // unknown line: one raw event, nil error
  Login(ctx context.Context, c Credential) error
  Logout(ctx context.Context) error
  Isolated() bool       // repo-supplied config cannot take effect
  Secrets() []string    // values to redact
}
type Options struct { Path, Home string } // Path "" = search PATH, ~/.local/bin, ~/.opencode/bin
func New(name domain.CLIName, o Options) (Adapter, error) // in stub.go; A provides it
var Names = []domain.CLIName{domain.CLIClaude, domain.CLICodex, domain.CLIOpenCode, domain.CLIMuse, domain.CLIAgy}
```

When `Isolated()` is false, the orchestrator refuses the CLI for items whose author is not a collaborator. `Parse` may keep state; `New` is called once per job.

### 4.3 `internal/runner`

```go
type CLIInfo struct { Name domain.CLIName `json:"name"`; Status domain.CLIState `json:"status"`; Path, Version, Detail string; Models []string; Isolated bool } // json snake_case
type JobRequest struct {
  ID string `json:"id"` // "run-<runID>"; test jobs "test-<uuid>"
  Kind string `json:"kind"` // "agent","verify","test"
  CLI domain.CLIName `json:"cli,omitempty"`
  CLIPath string `json:"cli_path,omitempty"`
  Model string `json:"model,omitempty"`
  Mode domain.JobMode `json:"mode,omitempty"`
  Prompt string `json:"prompt,omitempty"`
  Schema json.RawMessage `json:"schema,omitempty"`
  MaxSteps int `json:"max_steps,omitempty"`
  BaseSHA string `json:"base_sha,omitempty"`
  Commands []string `json:"commands,omitempty"`
  TimeoutSeconds int `json:"timeout_seconds"`
}
type JobFiles struct { Bundle io.Reader; Patch []byte } // nil Bundle = empty directory (test)
type JobResult struct {
  ExitCode int; Patch []byte; Text string; Output json.RawMessage; Usage domain.Usage
  TimedOut, Canceled bool; Checks []domain.CheckResult; Error string
} // json snake_case
type StreamLine struct { Event *domain.Event `json:"event,omitempty"`; Result *JobResult `json:"result,omitempty"` }
type Client interface {
  CLIs(ctx context.Context, manualPaths map[domain.CLIName]string) ([]CLIInfo, error) // GET /clis?<name>=<abs path>
  Login(ctx context.Context, name domain.CLIName, c agentcli.Credential) error
  Logout(ctx context.Context, name domain.CLIName) error
  Run(ctx context.Context, r JobRequest, f JobFiles, onEvent func(domain.Event)) (JobResult, error) // never retried
  Kill(ctx context.Context, jobID string) error
}
func NewClient(socketPath string) Client
type ServerConfig struct { Role, SocketPath, HomeDir string }
func Serve(ctx context.Context, c ServerConfig) error
```

Wire: `POST /jobs` multipart parts `job` (JSON), `bundle`, `patch`; NDJSON of `StreamLine`, result last. Stream ending without a result is an error. `verify` role answers 404 on `/clis*` and rejects non-verify jobs. Output lines over 1 MiB are truncated into `raw`.

### 4.4 `internal/workspace`

```go
type Repo struct { ProjectID uint; CloneURL, Token string } // token passed via GIT_CONFIG_* env, never argv or disk
type CommitRequest struct { BaseSHA, Branch, Message, AuthorName, AuthorEmail string; Patch []byte }
type Mirrors interface {
  Fetch(ctx context.Context, r Repo, refs ...string) error
  Resolve(ctx context.Context, projectID uint, ref string) (sha string, err error)
  Bundle(ctx context.Context, projectID uint, sha string, w io.Writer) error
  Diff(ctx context.Context, projectID uint, base, head string) ([]byte, error)
  CommitPush(ctx context.Context, r Repo, c CommitRequest) (sha string, err error) // clean clone, hooks off, no force
  Remove(ctx context.Context, projectID uint) error
}
func NewMirrors(dataDir string) Mirrors
func ValidatePatch(patch []byte, maxBytes int) error
var ErrEmptyPatch, ErrPatchTooLarge, ErrUnsafePath, ErrUnsafeSymlink, ErrWorkflowChange, ErrApply, ErrPushRejected error

// runner side; declared in stub.go, not contract.go, so that B owns the fields
type JobDir struct { /* private */ }
func PrepareJob(ctx context.Context, root string, bundle io.Reader, baseSHA string, patch []byte) (*JobDir, error)
func (j *JobDir) Dir() string
func (j *JobDir) Diff(ctx context.Context) ([]byte, error) // --binary, includes new files
func (j *JobDir) Close() error
```

### 4.5 `internal/github`

```go
type AppConfig struct { AppID int64; Slug, ClientID, ClientSecret, PrivateKeyPEM string } // json
const AppSecretName = "github_app"
type UserToken struct { Access, Refresh string; Expires time.Time }
type Identity struct { UserID int64; Login string; Token UserToken }
type Installation struct { ID int64; Account string; Organization, Suspended bool }
type Repo struct { ID int64 `json:"id"`; FullName string `json:"full_name"`; DefaultBranch string `json:"default_branch"`; Private bool `json:"private"`; CloneURL string `json:"-"` }
type Ref struct { InstallationID int64; FullName string }
type Issue struct { Number int; Title, Body, Author, State, URL string; Labels []string; AuthorIsCollaborator bool; UpdatedAt time.Time }
type Pull struct { Issue; NodeID, HeadSHA, HeadRef, BaseRef string; Draft, Merged, Fork bool; Mergeable *bool }
type CheckSummary struct { Total, Pending, Failed int; Names []string } // runs + statuses; Names = failed
type NewPull struct { Title, Body, Head, Base string; Draft bool }
type Client interface {
  ConvertManifest(ctx context.Context, code string) (AppConfig, error)
  AuthorizeURL(ctx context.Context, state string) (string, error)
  InstallURL(ctx context.Context) (string, error)
  Refresh(ctx context.Context, refreshToken string) (UserToken, error)
  Installations(ctx context.Context, userToken string) ([]Installation, error)
  UserRepos(ctx context.Context, userToken string, installationID int64) ([]Repo, error) // write or higher
  Identify(ctx context.Context, code string) (Identity, error)
  CanWrite(ctx context.Context, r Ref, login string) (bool, error) // write, maintain, admin; 404 => false
  Token(ctx context.Context, installationID int64) (string, error)
  Updated(ctx context.Context, r Ref, since time.Time, etag string) (Updates, error)
  Issue(ctx context.Context, r Ref, number int) (Issue, error)
  Pull(ctx context.Context, r Ref, number int) (Pull, error)
  PullFiles(ctx context.Context, r Ref, number int) ([]string, error)
  PullDiff(ctx context.Context, r Ref, number int) ([]byte, error)
  FindPull(ctx context.Context, r Ref, headBranch string) (Pull, error) // domain.ErrNotFound
  CreatePull(ctx context.Context, r Ref, p NewPull) (Pull, error)       // falls back to non-draft
  MarkReady(ctx context.Context, r Ref, nodeID string) error
  Comment(ctx context.Context, r Ref, number int, body string) error
  Review(ctx context.Context, r Ref, number int, headSHA, event, body string) error // "APPROVE","COMMENT","REQUEST_CHANGES"
  Checks(ctx context.Context, r Ref, sha string) (CheckSummary, error)
  Merge(ctx context.Context, r Ref, number int, headSHA string) error
  CloseIssue(ctx context.Context, r Ref, number int) error
}
type Updates struct { Issues []Issue; Pulls []Pull; Cursor time.Time; ETag string; NotModified bool }
type AppSource func(ctx context.Context) (AppConfig, error) // domain.ErrNotConnected until set up
func NewClient(src AppSource, hc *http.Client, baseURL string) Client // baseURL "" = api.github.com; set in tests
var ErrRevoked, ErrMergeRefused, ErrHeadMoved error
type RateLimitError struct { Reset time.Time } // implements error
type Sink interface {
  IssueSeen(ctx context.Context, projectID uint, i Issue) error
  PullSeen(ctx context.Context, projectID uint, p Pull) error
}
// Poll runs one pass; the caller persists cursor and etag only when err == nil.
func Poll(ctx context.Context, c Client, projectID uint, r Ref, since time.Time, etag string, s Sink) (time.Time, string, error)
```

### 4.6 `internal/orchestrator`

```go
type Deps struct {
  Store repository.Store
  GitHub github.Client
  Agents, Verify runner.Client // API process passes Verify nil; it never calls Execute
  Mirrors workspace.Mirrors
  Redact *redact.Redactor
  Now func() time.Time
}
type Service interface {
  github.Sink
  Execute(ctx context.Context, t *domain.Task) error // one claimed task: runs, events, transition
  Reconcile(ctx context.Context) error               // calls Store.ExpireLeases in the tx that moves those items; pending merges
  Process(ctx context.Context, itemID uint) error
  Retry(ctx context.Context, itemID uint) error
  Cancel(ctx context.Context, itemID uint) error     // status -> needs_human, reason "canceled"
  Approve(ctx context.Context, itemID uint, headSHA string) error
  SendBack(ctx context.Context, itemID uint, note string) error
  ChangeAgent(ctx context.Context, itemID, agentID uint) error
  SetManualColumn(ctx context.Context, itemID uint, columnID *uint) error
}
func New(d Deps) Service

// pure, table-tested
type MergeInput struct {
  Harness, Fork, AutoApproval, AutoApprovalExternal, Paused, TouchesWorkflows, Verified bool
  HeadSHA, ReviewedSHA string
  Mergeable *bool
  Checks github.CheckSummary
  WaitedFor time.Duration
}
type MergeAction string // MergeNow "merge", MergeWait "wait", MergeAwaitHuman, MergeNeedsHuman, MergeReview "review_again"
func EvaluateMerge(in MergeInput) (MergeAction, string /*reason*/)
func ParsePlan(raw []byte) (domain.Plan, error)
func ParseVerdict(raw []byte) (domain.Verdict, error) // pass + blocker => changes_requested
func SelectAgent(agents []domain.Agent, role domain.AgentRole, ready map[domain.CLIName]bool, running map[uint]int, exclude map[uint]bool, preferred *uint) (domain.Agent, bool) // tie: lowest ID
```

Disallowed actions return `domain.ErrInvalidState`. Only this package writes `Item.Status`, inside `Store.Tx` with the next `Enqueue`. Allowed actions per status are in section 5 (`actions`).

## 5. HTTP contract (`/api/v1`)

Success: `{"data": T}`; 204 has no body; failure: `{"error": "message"}` with 400/401/403/404/409/503 (500 message is generic). Unsafe methods send `X-CSRF-Token`. Times are RFC 3339 UTC. Lists are never `null`. PATCH: omitted = unchanged. Unknown-owner resources are 404.

```ts
type Status = "todo"|"in_progress"|"review"|"needs_human"|"done"
type Role = "orchestrator"|"bug_fixer"|"feature_builder"|"reviewer"
type CLIName = "claude"|"codex"|"opencode"|"muse"|"agy"
type Action = "process"|"retry"|"cancel"|"approve"|"send-back"

type Connection = {connected:boolean; login:string|null; revoked:boolean}
type Account = {installation_id:number; login:string; organization:boolean; suspended:boolean}
type Repo = {id:number; full_name:string; default_branch:string; private:boolean}
type Project = {id:number; repo_id:number; full_name:string; default_branch:string; installation_id:number; access_error:string; verify_commands:string[];
  auto_process_from:"collaborators"|"everyone"; auto_approval:boolean; auto_approval_external:boolean;
  daily_task_limit:number; daily_budget_usd:number; paused:boolean; team_ready:boolean; created_at:string}
type Column = {id:number; name:string; position:number; statuses:Status[]}
type Agent = {id:number; project_id:number; name:string; cli:CLIName; model:string; roles:Role[];
  instructions:string; concurrency:number; enabled:boolean}
type Item = {id:number; project_id:number; kind:"issue"|"pr"; number:number; type:""|"bug"|"feature"|"question"|"unclear";
  status:Status; manual_column_id:number|null; title:string; author:string; url:string; pr_number:number; pr_url:string;
  agent:{id:number;name:string}|null; cost_usd:number|null; reason:string; actions:Action[]; updated_at:string}
type Usage = {tokens_in:number; tokens_out:number; cost_usd:number|null}
type Check = {command:string; exit_code:number; output:string}
type Finding = {file:string; line:number; severity:"blocker"|"major"|"minor"; note:string}
type Plan = {classification:string; summary:string; reply_draft:string; tasks:{title:string;instructions:string}[]}
type Verdict = {verdict:"pass"|"changes_requested"; summary:string; findings:Finding[]}
type Run = Usage & {id:number; task_id:number; state:"running"|"succeeded"|"failed"|"canceled"; exit_code:number;
  agent:{name:string;cli:CLIName;model:string}; plan:Plan|null; verdict:Verdict|null; checks:Check[];
  created_at:string; updated_at:string}
type RunDetail = Run & {patch:string}
type Task = {id:number; kind:"plan"|"implement"|"review"; seq:number; title:string; agent_id:number;
  state:"queued"|"running"|"succeeded"|"failed"|"canceled"; attempt:number; runs:Run[]}
type ItemDetail = Item & {body:string; branch:string; head_sha:string; reply_draft:string; fork:boolean; tasks:Task[]; diff:string}
type CLI = {name:CLIName; status:"ready"|"not_logged_in"|"error"|"not_installed"; path:string; manual_path:string;
  version:string; detail:string; models:string[]; isolated:boolean; checked_at:string|null}
type Settings = {paused:boolean; daily_task_limit:number; daily_budget_usd:number}
type Activity = {id:number; action:string; target:string; detail:string; project_id:number; user_id:number;
  cost_usd:number|null; created_at:string}
type LogEvent = {seq:number; type:"message"|"tool_call"|"file_change"|"usage"|"error"|"result"|"raw"; at:string; data:object}
```

| Endpoint | Request | Response `data` |
|---|---|---|
| `GET /auth/me` | | `{id:number; name:string; email:string; avatar_url:string}` (M0, unchanged) |
| `GET /github/app` | | `{configured:boolean; slug:string}` |
| `POST /github/app/manifest` | `{organization?:string}` | `{action_url:string; manifest:string}` (browser posts a form field `manifest`) |
| `GET /github/app/callback?code&state` | | 302 to `/settings`; 409 if already configured |
| `GET /github/connect` | | 302 to GitHub (authorize) |
| `GET /github/install` | | 302 to GitHub (install on an account) |
| `GET /github/setup` | | 302 to `/onboarding` (`?install=requested`); no session |
| `GET /github/callback?code&state` | | 302 to `/onboarding` |
| `GET /github/connection` | | `Connection` |
| `DELETE /github/connection` | | 204 |
| `GET /github/installations` | | `Account[]` |
| `GET /github/installations/{id}/repos` | | `Repo[]`; 404 if the user cannot access the installation |
| `GET /projects` | | `Project[]` |
| `POST /projects` | `{installation_id:number; repo_id:number; verify_commands?:string[]}` | 201 `Project` (default Full columns) |
| `GET /projects/{id}` | | `Project` |
| `PATCH /projects/{id}` | any of `verify_commands, auto_process_from, auto_approval, auto_approval_external, daily_task_limit, daily_budget_usd, paused` | `Project`; 400 if auto approval without reviewer, or external without auto |
| `DELETE /projects/{id}` | | 204 |
| `GET /projects/{id}/columns` | | `Column[]` |
| `PUT /projects/{id}/columns` | `{columns:{id?:number; name:string; statuses:Status[]}[]}` (array order = position) | `Column[]`; 400 unless >=1 column and each status exactly once |
| `GET /projects/{id}/agents` | | `Agent[]` |
| `POST /projects/{id}/agents` | `Agent` without `id, project_id` | 201 `Agent` |
| `PATCH /agents/{id}` | any of those fields | `Agent` |
| `DELETE /agents/{id}` | | 204; 409 while it has a running task |
| `GET /items?project_id=` | | `Item[]` |
| `GET /items/{id}` | | `ItemDetail` |
| `PATCH /items/{id}` | `{manual_column_id?:number\|null; agent_id?:number}` | `Item`; 409 manual column unless `todo` |
| `POST /items/{id}/process`, `retry`, `cancel` | `{}` | `Item` |
| `POST /items/{id}/approve` | `{head_sha:string}` | `Item`; 409 if head moved |
| `POST /items/{id}/send-back` | `{note:string}` (1-4000) | `Item` |
| `GET /runs/{id}` | | `RunDetail` |
| `GET /runs/{id}/events` | header `Last-Event-ID` = seq | SSE `event: log`, `id: seq`, data `LogEvent`; `event: end`, data `{state}` |
| `GET /events` | header `Last-Event-ID` = unix microseconds | SSE `event: item`, data `Item`; `event: ping` every 25 s |
| `GET /clis` | | `CLI[]` |
| `POST /clis/scan` | `{}` | `CLI[]` |
| `PATCH /clis/{name}` | `{manual_path:string}` (`""` or absolute, basename = CLI name) | `CLI` |
| `POST /clis/{name}/login` | `{method:"token"\|"api_key"\|"import"; secret:string; provider?:string}` | `CLI` |
| `POST /clis/{name}/logout` | `{}` | `CLI` |
| `POST /clis/{name}/test` | `{model?:string}` | `{ok:boolean; output:string; duration_ms:number}` |
| `GET /settings` | | `Settings` |
| `PATCH /settings` | partial `Settings` except `paused` | `Settings` |
| `POST /settings/pause` | `{paused:boolean}` | `Settings` |
| `GET /activity?project_id=&before=&limit=` | | `{entries:Activity[]; cost_today_usd:number; next_before:number\|null}` |

H notes: cancel rules for global write timeouts (per request with `http.ResponseController`); CLI login bodies and secrets are never logged.

E notes: features `onboarding, board, agents, clis, projects, settings, activity` (card detail under `board`); remove `health`'s dashboard from the index route (Board is home). Shared types in `web/src/lib/types.ts`. Add via shadcn CLI only: `alert, alert-dialog, badge, checkbox, dialog, input, label, select, switch, table, tabs, textarea`. No toast library; errors use `Alert`. Native drag and drop. Fix the avatar `<button>` debt in `AppLayout.tsx` if M0 has not.

## 6. Test scenarios by package

PRD §14 (the named package must test it; others listed also test their side):

| Scenario | Primary | Also |
|---|---|---|
| Non-collaborator issue, defaults: stays `todo`, nothing runs | orchestrator (`IssueSeen`) | github (collaborator flag) |
| Duo, bug issue: B implements, A reviews | orchestrator (`SelectAgent`, flow) | |
| No reviewer: card in `review` waits for human | orchestrator | usecase (`actions` has `approve`) |
| Invalid orchestrator output twice: `needs_human` | orchestrator | |
| Simple preset, `review` shows in Progress with "waiting for review" | web (`board` mapping, `bun test`) | usecase (columns) |
| Delete column with mapped status: asks target | web | usecase (400 on unmapped status) |
| `auto_approval`, review and checks pass: merged, `done` | orchestrator (`EvaluateMerge` + flow) | github (merge sends `sha`) |
| `auto_approval`, CI red: no merge, `needs_human` | orchestrator | github (`Checks`) |
| New commit after pass: no merge until re-review | orchestrator (`review_again`) | github (`ErrHeadMoved`) |
| `auto_approval_external` off, external PR passes: waits | orchestrator (`await_human`) | |
| Fork PR: no repo command executed | orchestrator (no verify job, base-only bundle) | runner |
| Same event read twice: one card | repository (unique, two goroutines) | github (`Poll`), orchestrator |

Other required cases:

| Given / When / Then | Package |
|---|---|
| Given an issue with empty title/body, when processed, then a valid prompt is built and `unclear` goes to `needs_human` | orchestrator |
| Given a CLI printing very large output, when parsed, then memory is bounded and lines truncated | runner |
| Given broken JSON lines, when parsed, then `raw` events and no abort | agentcli, runner |
| Given two workers, when both claim, then one task each, never the same; agent concurrency holds | repository |
| Given a running job, when canceled, then the process group dies and the run is `canceled` | runner, usecase (worker) |
| Given an expired lease after restart, then run `failed`, item `needs_human`, no replay | repository, orchestrator |
| Given a revoked connection, then polling stops, items go `needs_human` | github, orchestrator |
| Given a timeout, then `TimedOut` and the group is killed | runner |
| Given a patch with `.git/`, escaping symlink, workflow file, oversize or empty, then the typed error | workspace |
| Given a repo with hooks and CLI/MCP config, when a job runs, then nothing executes | agentcli (argv), M1 spike |
| Given a secret in output, then stored events and comments are redacted | pkg/redact, runner, orchestrator |
| Given a rate limit header, then backoff and no cursor advance | github |
| Given a failing verification, then at most 2 retries; review at most 2 rounds | orchestrator |
| Given every row of TECH §5.1 and condition of TECH §8 | orchestrator |
| Given user B, when reading user A's project/item/run/agent, then 404 | usecase, delivery/http |
| Given daily limit, pause or CLI not ready, then the task stays queued | repository |
| Given unverified email or one not allowed, then sign-in is rejected | usecase |
| Given missing env, then the subcommand fails; runner config needs no DB or key | config |

## Proposed: resolve merge conflicts on harness pull requests (awaiting approval)

Scope: pull requests made by Antline only. Never forks or other people's PRs.

Trigger: GitHub reports the PR as not mergeable (reconcile or Approve). The harness
queues an implement task "Resolve merge conflicts", at most 2 times, then Needs You.
No manual button and no change to `orchestrator.Service`.

Flow:
1. The harness merges the default branch into the PR head in the trusted mirror
   (`git merge-tree --write-tree`) and makes a throwaway commit holding the
   conflict markers. A clean merge skips the agent.
2. The job gets that commit; the agent removes the conflicts. The first attempt may
   change only the conflicted files; a retry after failed verification may change
   others. No `.git` from the job directory is trusted.
3. The harness rejects leftover markers, then runs the existing patch checks,
   secret scan and verification.
4. It pushes a merge commit with parents (PR head, default branch). No force push.
5. The new head is reviewed again; approval rules do not change.

Needs You instead: binary or delete/modify conflicts, or a failed merge.

Frozen contract change (needs approval), `internal/workspace/contract.go`:
- `Mirrors.Merge(ctx, projectID, head, base) (sha string, conflicted []string, err error)`
- `CommitRequest.MergeParents []string`

Delivery, each with tests from the spec, then an independent review:
1. workspace: merge and merge-commit push.
2. orchestrator: trigger, task, retry limit, marker check.
3. web: readable message and card state instead of the raw GitHub error.

Risk: a merge brings in workflow files already on the default branch; GitHub may
refuse the push without the `workflows` permission. Then the card goes to Needs You.

## UI motion (Trello-like), proposed, awaiting approval

Finding: the shadcn dialog, alert-dialog, sheet, dropdown and select use
`animate-in`/`fade-*`/`zoom-*`/`slide-*` classes, but `tailwindcss-animate` is not
installed, so none of them animate.

Timing: 100 ms press, 150 ms hover, 200 ms exit, 250 ms enter (Atlassian motion
scale). Movement only under `motion-safe:`. No raw colors, no manual `dark:`.

Delivery, each under 200 changed lines:
1. Overlays: add `tailwindcss-animate` (new dependency) in `web/package.json`,
   `web/bun.lock`, `web/tailwind.config.js`. Check reduced motion for overlays.
2. Sidebar and buttons: `components/ui/button.tsx` (press scale, `nav` variant),
   `components/layout/AppLayout.tsx` (icon nudge on hover).
3. Dashboard and lists: `features/dashboard/DashboardPage.tsx` (row hover, lift on
   clickable preview cards only, entrance fade), `components/ui/card.tsx` unchanged.
4. Board drag: `features/board/ItemCard.tsx` (tilted drag image),
   `features/board/BoardPage.tsx` (column highlight on drag over).
5. Other pages (project, agents, CLIs, activity, settings): entrance fade and row
   hover, reusing the classes from step 3.

Verify: `bun run build`, `bun test`, aislop scan, and a browser check in both themes.

## Proposed: per-project intake switches (awaiting approval)

Three switches on the project page: Issues, Feature requests, Pull requests.
All are on by default, which is today's behavior.

Rules:
- A feature request is an issue labeled `enhancement`, `feature` or
  `feature request` (any case). Every other issue, unlabeled included, is an
  Issue. The planner's classification does not move a card between switches.
- Pull requests means pull requests not made by Antline. Antline's own pull
  request follows the switch of its issue.
- Off: the item is still recorded, is not processed, and its `todo` or `done`
  card is hidden. A card already `in_progress`, `review` or `needs_human` stays
  visible and runs to the end.
- On again: held `todo` cards start on the next reconcile (`startHeld`), within
  the existing "Auto-process from", concurrency and daily limits.

Impact map:
- `internal/domain/entities.go`: `Project.SkipIssues`, `SkipFeatures`,
  `SkipPulls` (`not null default false`, so existing rows stay on), and one
  method that says whether an item is switched off.
- `internal/orchestrator/sink.go`: `autoAllowed` uses it.
- `internal/orchestrator/reconcile.go`: `startHeld` must not let the
  `reasonNoTeam` path bypass a switch.
- `internal/usecase/project.go`: the three fields in the project patch.
- `internal/usecase/item.go`: `Items` marks hidden cards (list and SSE);
  `web/src/features/board/stream.ts` drops them, so an open board follows.
- `web/src/lib/types.ts`, `web/src/features/projects/api.ts`, `ProjectPage.tsx`:
  three switches in the Automation card, using the existing `Toggle`.
- No `contract.go` change, no new dependency.

Tests first:
- Each switch off: the new item stays `todo` with no task, and is not listed.
- Switch off with a card in progress: it stays listed and finishes.
- Switch on again: the held card starts once.
- Feature labels match in any case; an unlabeled issue follows Issues.
- A `reasonNoTeam` card of a switched-off type does not start.

Check during work: dashboard counts, and a board that is already open (the event
stream only adds and updates cards).

## Proposed: Update button for managed agent CLIs (awaiting approval)

Show "Update to <version>" on the CLIs page when the version the installer put
in place differs from the pinned recipe. Recipes stay pinned by size and digest:
no "latest" lookup and no automatic update.

Shown only when all hold:
- the installer has a managed version (`installed`) and a recipe for the platform;
- `installed` differs from the recipe `version`;
- no manual path is set, and the detected CLI version contains `installed`
  (a hand-installed CLI earlier on `PATH` would hide the update);
- no install of that CLI is running.

The existing install endpoint already replaces a version with one rename, keeps
the previous one for running jobs, and rescans afterwards. No server change.

Impact map:
- `web/src/features/clis/install.ts`: `canUpdate(cli, install)`.
- `web/src/features/clis/InstallPanel.tsx`: the button with a `Confirm` dialog;
  progress, log and failure show for a detected CLI too.
- `web/src/features/clis/install.test.ts`: written first.

Tests: shown for an older managed version; hidden when equal, not managed, not
supported, manual path set, another version detected, or an install is running.

Not included: raising recipe versions. The button appears only after a recipe is
raised (new URL, size and digest from the vendor) and deployed.

## Notifications (implemented)

A bell in the web app, with optional Telegram and webhook delivery. No browser
push, no service worker, no new dependency.

Events:
- `needs_human`: a card needs a person.
- `ready`: a pull request passed review and waits for a merge.
- `done`: a card is done.
- `cli_update`: an agent CLI has a newer version.

Source: a worker loop (every 10 s) compares each card with the last state it
notified (new table `notification_marks`) and writes `notifications`. The
orchestrator and its `contract.go` are not touched. The first run only records
the current states, so a deploy does not flood the bell. A state that lasts less
than one interval is not reported.

CLI versions: once a day the worker reads the vendors' release metadata (npm for
OpenCode, Google and Meta manifests, Claude and Codex releases) and notifies once
per new version. It installs nothing and changes no recipe; Update still offers
only the pinned version.

Bell: unread count, newest 50, opens the card or the CLIs page, "Mark all read".
Uses the installed `dropdown-menu`, `badge` and `scroll-area`; polls every 15 s.

Settings page, "Notifications" card, per channel an on switch, event choice and
"Send test":
- Telegram: bot token and chat id.
- Webhook (POST): URL, header rows (name, value), body template with
  `{{event}}`, `{{title}}`, `{{message}}`, `{{project}}`, `{{url}}`. Values are
  JSON-escaped when inserted. A default JSON body is prefilled.

Security:
- Bot token, webhook URL and header values are sealed with `secretbox` and never
  returned by the API; an empty field on save keeps the stored value.
- Sends: 10 s timeout, 3 attempts with backoff, no redirects, response body not
  stored or shown. Only the status or error is kept, with secrets redacted.
- Private network addresses are allowed, so a self-hosted receiver (n8n and the
  like) works. Every allowed user can therefore make the server POST to them.

Delivery, each under 200 changed lines, tests first:
1. Events and bell: `domain/entities.go`, `repository/` (two tables),
   `usecase/notify.go`, `usecase/worker.go`, `delivery/http/handler/`,
   `web/src/features/notifications/`, `AppLayout.tsx`.
2. Telegram and webhook: `usecase/notify_send.go`, settings endpoints,
   `web/src/features/settings/NotificationsPanel.tsx`.
3. CLI version check: `internal/runner/latest.go` or `usecase/`, decided when
   reading the runner boundary; `contract.go` stays unchanged.

Tests: one notification per state change; none on first run; no duplicate after a
restart; CLI version reported once; template values escaped; secrets absent from
API responses and logs; send retries then gives up; redirect refused.
