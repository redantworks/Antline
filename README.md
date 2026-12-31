![Antline: coding agents for your GitHub issues and pull requests, on a kanban board](docs/banner.svg)

# Antline

Antline runs coding agents on your GitHub issues and pull requests from a
kanban board. It is one Go binary that serves the API, the React frontend, and
the background worker and runners that execute the agent jobs. Go (clean
architecture) on the backend, React + Vite + Tailwind + shadcn/ui on the
frontend. See [PRD.md](PRD.md) and [TECH_SPEC.md](TECH_SPEC.md) for the design.

## Features

- **Kanban board**: items from your GitHub repositories move through columns
  (todo, in progress, review, needs human, done). Columns are editable per
  project, and cards can be moved to manual columns.
- **Dashboard**: an area chart of items added per day and a pie chart of items by status.
- **Agents and roles**: agents are assigned roles (orchestrator, bug fixer,
  feature builder, reviewer) and run on one of five agent CLIs:
  - `claude`, `codex`, `opencode`, `muse`: supported by the adapters. Caveats
    are listed under [Agent CLIs](#agent-clis).
  - `agy` (Antigravity): adapter written from the documentation only, never run.
    It has no read-only mode, so it can only build or fix, never orchestrate or review.
- **Multiple organizations**: one GitHub App can be installed on your personal
  account and on several organizations. Projects are added per organization,
  then per repository.
- **Light, dark, and system theme**: chosen from the header and kept in the browser.

## Sign-in

There are no local passwords: authentication is done by an external OIDC
provider (Google by default, generic SSO by changing `OIDC_ISSUER`). The
provider must report `email_verified`, and the address must match
`ALLOWED_EMAILS`, a comma-separated list of emails or `@domain` entries
(subdomains are not included). An empty list rejects everyone. Users are
identified by the provider's subject (`google_sub`), not by email. All users
have the same role.

The allowlist is checked at sign-in and again on every authenticated request, so
removing an address ends its existing sessions at their next request. The JWT
itself is valid until `JWT_EXPIRY`.

## Layout

```text
cmd/antline          one binary: api, worker, runner --role=agent|verify
internal/
  config             environment (DB, JWT, cookies, CORS, allowlist, storage)
  domain             entities, enums, errors
  repository         GORM (Postgres) + interface
  usecase            business logic (sign-in, projects, items, settings)
  orchestrator       item state machine and task execution
  agentcli           one adapter per agent CLI
  runner             job execution behind a unix socket
  workspace          bare mirrors, job directories, patches
  github             GitHub App, REST client, poller
  delivery/http      handlers, router, middleware, SPA
  pkg/               jwt, csrf, secretbox, redact
  storage, asset     uploads and image conversion
web/                 Vite + React + TS + Tailwind + shadcn
deploy/              install.sh, systemd units, sysusers/tmpfiles, env templates
```

## Security

- **httpOnly cookie**: the JWT is stored in the `access_token` cookie
  (`HttpOnly`, `SameSite=Lax`, `Secure` automatically in production). The
  token is never sent in a JSON body or kept in `localStorage`. Non-browser
  clients can use the `Authorization: Bearer` header.
- **CSRF**: double-submit cookie. Every authenticated POST/PUT/PATCH/DELETE
  request must send an `X-CSRF-Token` header equal to the `csrf_token` cookie.
- **CSP and hardening**: every API response carries a strict
  `Content-Security-Policy` (`default-src 'none'`), `X-Frame-Options: DENY`,
  `nosniff`, `Referrer-Policy: no-referrer`, and a minimal
  `Permissions-Policy`.
- **Secrets at rest**: stored secrets (the GitHub App key, CLI tokens) are
  encrypted with `ANTLINE_MASTER_KEY`. The runners never receive it.
- **Job isolation**: agent and verify jobs run as separate unprivileged users
  under systemd (see Deployment). Jobs cannot use an agent-written `.git`, and
  patches are checked for unsafe paths, symlinks, and workflow changes before
  they are pushed.

### Residual risk in v1

All projects share one agent user and one verify user. Concurrent jobs run under
the same uid and can read or change each other's files, and any agent job can
read the stored CLI credentials, send them over the network, or overwrite them.
Do not host mutually untrusting users or repositories on one server (TECH_SPEC
section 9).

## One binary (API + frontend)

The output of `bun run build` is embedded into the binary via `go:embed`, so a
single binary serves everything: `/health`, `/api/v1/*`, and the SPA at `/*`
with a fallback to `index.html`. HTML documents get their own SPA CSP
(`script-src 'self'`, framing still denied); `/assets/*` is cached for long
because the file names are hashed.

## Quick start (development)

Prerequisites: Go, Bun, and Docker (or a local Postgres).

```bash
cp .env.example .env        # fill ANTLINE_MASTER_KEY, JWT_SECRET, OIDC_*, ALLOWED_EMAILS
docker compose up --build   # Postgres :5432 and the API + frontend on :8080
```

The compose file starts only the database and the API. The API container reads
`.env`, and inside that container Postgres is host `db`, not `localhost`, so set
`DATABASE_URL` to use `db` there. The compose setup does not start the worker or
the runners, so no agent jobs run in it; use the development mode below for that.

Without Docker, or to run the frontend against the API:

```bash
make build                  # builds web/dist, then embeds it into bin/antline
./bin/antline api           # needs Postgres at DATABASE_URL

cd web && bun run dev       # dev server :5173, proxies /api and /health to :8080
```

Running the worker and the runners as well (without the socket units, as your
own user), see Development mode under Deployment.

## Configuration

Read from the environment, or from `.env` for the API and the worker. The runners
read no `.env` file.

| Variable | Default | Notes |
|---|---|---|
| `DATABASE_URL` | none, required | Postgres (API and worker) |
| `ANTLINE_MASTER_KEY` | none, required | 32 bytes, base64 (`openssl rand -base64 32`). Losing it makes stored secrets unreadable |
| `JWT_SECRET` | none, required | At least 16 characters |
| `OIDC_CLIENT_ID`, `OIDC_CLIENT_SECRET`, `OIDC_REDIRECT_URL` | none, required | Redirect is `<API URL>/api/v1/auth/callback` |
| `OIDC_ISSUER` | `https://accounts.google.com` | Change for generic SSO |
| `ALLOWED_EMAILS` | empty (rejects everyone) | Comma-separated emails or `@domain` entries |
| `FRONTEND_URL` | `http://localhost:5173` | Public base URL, used in the GitHub App manifest (Setup URL) |
| `CORS_ORIGIN` | `http://localhost:5173` | One allowed origin |
| `APP_ENV` | `development` | `production` turns on secure cookies |
| `COOKIE_SECURE` | `false` | Set `true` when behind HTTPS without `APP_ENV=production` |
| `COOKIE_DOMAIN` | empty | Optional cookie domain |
| `JWT_EXPIRY` | `24h` | Lifetime of a session token |
| `PORT` | `8080` | API listen port |
| `APP_NAME` | `antline` | |
| `ANTLINE_DATA_DIR` | `/var/lib/antline` | Mirrors, job data. Must be writable |
| `ANTLINE_RUN_DIR` | `/run/antline` | Runner sockets. API and worker need the same value |
| `STORAGE_DRIVER` | `local` | `local` or `s3` |
| `UPLOADS_DIR` | `./uploads` | `local` driver |
| `S3_ENDPOINT`, `S3_BUCKET`, `S3_ACCESS_KEY`, `S3_SECRET_KEY`, `S3_PUBLIC_URL` | none | Required for `s3` |
| `S3_REGION` | `us-east-1` | |
| `S3_PATH_STYLE` | `true` | Set `false` for virtual-host style |
| `VITE_API_URL` | empty | Development only. Leave empty for the single binary |

## Assets (avatars)

Upload with `POST /api/v1/assets` (multipart: `type` + `file`, sign-in
required). Accepted formats are jpg, webp, and svg. They are converted to WebP
on the server and stored as `<type>/<uuid>.webp`. Only avatars are downscaled
(max 512 px); other types keep their original resolution.

- `local` driver: files in `UPLOADS_DIR`, served at `/uploads/*`.
- `s3` driver: the bucket is created at startup (`EnsureBucket`).
- Only `type=avatar` is open; `product`/`document`/`logo` only need
  `AssetType.Enabled()`.
- Set an avatar with `PATCH /api/v1/users/me {"avatar_key": "avatar/<uuid>.webp"}`.
  The key must be valid and the object must exist, so the avatar URL is always
  valid.

## Deployment (single Linux host)

Four systemd services run the same binary as three unprivileged users. No
service runs as root and no service has sudo.

| Unit | User | Runs |
|---|---|---|
| `antline-api` | `antline` | `antline api` (HTTP, SPA) |
| `antline-worker` | `antline` | `antline worker` (queue, GitHub polling) |
| `antline-runner-agent` | `antline-agent` | `antline runner --role=agent` (CLI agents, CLI credentials) |
| `antline-runner-verify` | `antline-verify` | `antline runner --role=verify` (repository verification commands) |

The verify user runs repository code, so it has no credentials and cannot
read the agent home or the data directory. The runners get their own env files
(`/etc/antline/runner-*.env`) with no database or key values. The API and the
worker share `/etc/antline/antline.env`.

Each runner also has a `.socket` unit (`antline-runner-agent.socket`,
`antline-runner-verify.socket`). systemd creates the socket in the root-owned
`/run/antline/{agent,verify}/`, so a job can neither replace it nor connect to it.

**CLIs and toolchains** must be installed root-owned, in `/usr/local` or in
`/opt/antline/agent/bin` (agent CLIs) and `/opt/antline/verify/bin`
(toolchains). The runners ignore `PATH` entries and CLI paths that jobs could
write, so an install inside a service user's or your own home is not used.
`install.sh` warns about tools it cannot find.

```bash
make build                    # needs bun and Go; produces bin/antline
sudo deploy/install.sh        # installs the binary, users, directories, units, env files; starts nothing
sudoedit /etc/antline/antline.env
# install the agent CLIs and verify toolchains (see Agent CLIs)
sudo systemctl start antline-runner-agent.socket antline-runner-verify.socket \
  antline-runner-agent antline-runner-verify antline-worker antline-api
journalctl -u antline-api -f
```

`install.sh` generates `ANTLINE_MASTER_KEY` and `JWT_SECRET` on first install
and keeps existing env files. Back up `ANTLINE_MASTER_KEY`: without it the
stored secrets cannot be decrypted. Postgres is not installed by the script;
point `DATABASE_URL` at an existing server.

Runner limits (`MemoryMax`, `CPUQuota`, `TasksMax`) and hardening can be
changed with a drop-in, for example `systemctl edit antline-runner-agent`.

**Development mode.** Running the runners yourself (without the socket units, as
the current user) turns isolation off: jobs can reach the runner and forge
results. The API and the runners log a warning. Use it only with repositories
you trust.

Each runner needs its own socket directory, closed to other users, and reads no
`.env`, so export the variables. The API and the worker need the same
`ANTLINE_RUN_DIR`, and a writable `ANTLINE_DATA_DIR`.

```bash
export ANTLINE_RUN_DIR="$HOME/.antline-dev/run" ANTLINE_DATA_DIR="$HOME/.antline-dev/data"
install -d -m 0750 "$ANTLINE_RUN_DIR/agent" "$ANTLINE_RUN_DIR/verify" "$ANTLINE_DATA_DIR"
# one terminal each, with the exports above
./bin/antline runner --role=agent
./bin/antline runner --role=verify
./bin/antline worker
./bin/antline api
```

The agent runner uses your own `HOME` as the credential store: logging in or out
on the CLIs page changes your own CLI logins.

## GitHub accounts and organizations

The first user creates the GitHub App from Settings. It is **public**, so that
it can be installed on your personal account and on several organizations; only
accounts and repositories your GitHub user can access are shown. An App created
with an earlier manifest is private: in its GitHub settings, make it public and
set the Setup URL to `<FRONTEND_URL>/api/v1/github/setup`.

Connect GitHub once, then use **Add organization** for each account. On an
organization you do not own, GitHub sends the owner a request to approve.
Adding a project is two steps: organization, then repository.

A database created by an unreleased build of Antline has a required
`github_connections.installation_id` column; recreate it or drop that column.

## Agent CLIs

`claude`, `codex`, `opencode`, `muse`, and `agy` (Antigravity). Install them as
described under Deployment. Only `agy` lacks a read-only mode: it can only be a
bug fixer or feature builder, never orchestrator or reviewer.

Log in on the CLIs page with a token or API key. For Claude, run
`claude setup-token` on your own machine and paste the token there; do not run
`claude auth login` by hand on the server, the agent home is root-owned. `agy`
takes a Gemini API key on the CLIs page.

**Caveats (not yet proven):**

- **agy**: never run by Antline. The adapter follows the official docs only.
- **codex**: only the failure output has been captured. Success, tool, and
  file-change events are unverified until a logged-in run is recorded. Its
  read-only sandbox is also unverified against a model run.
- **opencode**: the login cannot be imported without a terminal (unverified), and
  its token rotation is a limitation (below).
- **claude**: read-only jobs do not use plan mode, because the spike showed plan
  mode is not a read-only guarantee. The adapter restricts MCP servers and
  settings instead, and not every case has been tested.

**OpenCode token rotation (limitation).** OpenCode keeps its logins in a SQLite
database, and nothing a job writes to it is kept: Antline cannot tell a rotated
token from other content a job planted, or merge the database and its WAL across
concurrent jobs. If the provider rotates refresh tokens (OAuth), the stored login
can stop working after a job refreshes it; log in again, or use an API key.

Spike results and details are in `internal/agentcli/testdata/SPIKE.md`.

## Tests

```bash
go test ./... && go vet ./...   # needs web/dist (make web-build)
TEST_DATABASE_URL=postgres://postgres:postgres@localhost:5432/redantworks?sslmode=disable go test ./...
cd web && bun test              # frontend unit tests
cd web && bun run build         # type-check and build
```

Database tests skip without `TEST_DATABASE_URL`, so a green run without it does
not cover the database code. `make test` prints a warning in that case.

## Status

What has been verified and what has not:

- **Verified by the automated tests**: the state machine, parsers for recorded CLI
  output, patch validation, the HTTP layer, and the frontend unit tests. Database
  tests run only when `TEST_DATABASE_URL` is set.
- **Not verified against real GitHub**: the GitHub App flow, installations,
  polling, and pushes are tested with fakes and local HTTP servers only.
- **Not verified on a host**: `deploy/install.sh`, the systemd units, and the
  socket isolation have not been run on a real server.
- **Not verified for agy**: never run.
- **Not verified for codex**: success output and read-only behavior on a model run.
- **Not verified for claude and opencode**: token-based setup from an environment
  variable, and login without a terminal.

Given the residual risk above, v1 is only suitable for a single team that trusts
every repository and user on the server.

## License

Antline is released under the [MIT License](LICENSE).
