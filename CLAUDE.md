# Antline

Go clean architecture (`cmd/antline`, `internal/...`) + React feature-based
(`web/src/features/...`), one binary via `go:embed`.
Auth is 100% external OIDC, limited by `ALLOWED_EMAILS`; there are no user roles.
Everything (UI, errors, comments, documentation) is in English.

## Layout

- `cmd/antline`: one binary, subcommands `api`, `worker`, `runner --role=agent|verify`.
- `internal/config`: environment loading. `LoadRunner` never reads `.env`.
- `internal/domain`: entities, enums, errors. `internal/repository`: GORM on Postgres.
- `internal/usecase`: application services. `internal/delivery/http`: handlers, router, middleware, SPA.
- `internal/orchestrator`: item state machine, the only writer of `Item.Status`.
- `internal/agentcli`: one adapter per agent CLI (claude, codex, opencode, muse, agy).
- `internal/runner`: job execution behind a unix socket. `internal/workspace`: mirrors, job dirs, patches.
- `internal/github`: GitHub App, REST client, poller. `internal/storage`, `internal/asset`: uploads.
- `internal/pkg/`: jwt, csrf, secretbox, redact.
- `web/src/features/`: `board` (kanban), `dashboard`, `projects`, `agents`, `clis`, `activity`, `settings`, `onboarding`, `auth`.
- `web/src/components/ui/`: shadcn primitives. `web/src/components/`: shared composites.
- `deploy/`: install.sh, systemd units, sysusers/tmpfiles, env templates.

## Commands

```bash
go test ./... && go vet ./...   # backend; needs web/dist (run make web-build once)
cd web && bun test              # frontend unit tests
cd web && bun run build         # frontend (tsc -b + vite build)
make build                      # build web/dist, then embed it into bin/antline
make test                       # go test; warns when TEST_DATABASE_URL is unset
```

Database tests need `TEST_DATABASE_URL` (Postgres, e.g. `docker compose up db`)
and skip without it. Do not claim they passed when they were skipped.

## Safety invariants

- The harness never trusts a `.git` inside an agent-written job directory. It
  deletes nested `.git` dirs and runs git with a fresh `--git-dir` outside the
  job (`internal/workspace/jobdir.go`).
- Only `internal/orchestrator` writes `Item.Status`. Moving a card to a manual
  column does not change status.
- The `contract.go` files in `agentcli`, `github`, `orchestrator`, `runner` and
  `workspace` are frozen package boundaries. Change them only with explicit approval.
- Runners get no database or master-key values in their environment.

## UI component rules — MUST come from shadcn, do not hand-roll

Hand-written UI components are forbidden (`button`, `card`, `input`, `select`,
`dialog`, `table`, `badge`, `avatar`, `toast`, etc.). Always take them from
shadcn (`style new-york`, alias `@/`, `lucide` icons):

1. Check `web/src/components/ui/` and `components.json` first — use what is
   already installed before adding anything.
2. Need a new component: `bunx --bun shadcn@latest add <name>` (not written by
   hand, not copied from the internet). The radix dependencies it needs
   (`@radix-ui/react-select`, `react-alert-dialog`, ...) must be installed too,
   do not skip them.
3. Compose the shadcn way: variants via `cva`, classes via `cn()`, colors via
   semantic tokens (`bg-primary`, `text-muted-foreground`) — strictly forbidden:
   `space-x-*`, raw colors (`bg-blue-500`), manual `dark:`, manual `z-index`.
4. Confirmation / error / choice dialogs must use shadcn primitives
   (`AlertDialog`, `toast`/`sonner`, `Select`) — strictly forbidden:
   `confirm()`, `alert()`, native `<select>`.

## Theme (light / dark)

- Colors are semantic tokens: HSL channels in `web/src/index.css` under `:root`
  (light) and `.dark` (dark). Every color used by Tailwind is mapped in
  `web/tailwind.config.js`; add a new token in both places and in both themes.
- `web/public/theme.js` sets the `dark` class on `<html>` before first paint.
  `ThemeSelect` (light / dark / system) changes the choice.
- Do not write manual `dark:` classes in feature code; the tokens handle both
  themes. (Some generated shadcn files already contain `dark:`; do not copy that pattern.)
