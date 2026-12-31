# redantworks/boilerplate

Go clean architecture (`cmd/api`, `internal/...`) + React feature-based
(`web/src/features/{auth,users,health}`), satu binary via `go:embed`.
Auth 100% OIDC luar, peran admin dari `ADMIN_EMAILS`.

## Perintah

```bash
go test ./... && go vet ./...   # backend
cd web && bun run build         # frontend (tsc + vite)
make build                      # dist dibuild lalu di-embed ke binary
```

## Aturan komponen UI — WAJIB dari shadcn, jangan bikin sendiri

Dilarang membuat komponen UI manual (`button`, `card`, `input`, `select`,
`dialog`, `table`, `badge`, `avatar`, `toast`, dsb). Selalu ambil dari
shadcn (`style new-york`, alias `@/`, ikon `lucide`):

1. Cek dulu `web/src/components/ui/` dan `components.json` — pakai yang
   sudah terpasang sebelum menambah yang baru.
2. Butuh komponen baru: `bunx --bun shadcn@latest add <nama>` (bukan tulis
   tangan, bukan copas dari internet). Dependensi radix yang ikut
   dibutuhkan (`@radix-ui/react-select`, `react-alert-dialog`, ...) wajib
   ikut dipasang, jangan di-skip.
3. Komposisi mengikuti pola shadcn: varian via `cva`, class via `cn()`,
   warna via token semantik (`bg-primary`, `text-muted-foreground`) —
   larangan keras: `space-x-*`, warna mentah (`bg-blue-500`), `dark:`
   manual, `z-index` manual.
4. Dialog konfirmasi / error / pilihan wajib pakai primitive shadcn
   (`AlertDialog`, `toast`/`sonner`, `Select`) — larangan keras: `confirm()`,
   `alert()`, `<select>` native.

## Utang yang sudah dipetakan (perbaiki saat menyentuh file terkait)

- `UserForm.tsx`: `<select>` native → `Select` shadcn.
- `UsersPage.tsx`: `confirm()` hapus user → `AlertDialog` shadcn.
- `AppLayout.tsx`: `<button>` avatar-picker → `Button asChild`.
