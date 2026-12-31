# redantworks-go-boilerplate

Boilerplate Go (clean architecture) + React (feature-based, shadcn).

## Struktur

```text
cmd/api              entrypoint HTTP
internal/
  config             env (DB, JWT, cookie, CORS)
  domain             entitas, peran, DTO, error
  repository         GORM (Postgres) + interface
  usecase            logika bisnis (auth, users)
  delivery/http      handler, router, middleware
  pkg/jwt|hash|csrf  util keamanan
migrations/          SQL tambahan (opsional, AutoMigrate aktif)
web/                 Vite + React + TS + Tailwind + shadcn
```

Peran: `admin` dan `user`. Tidak ada password lokal — auth 100% via
provider OIDC luar (Google default, SSO generik tinggal ganti
`OIDC_ISSUER`). Email di `ADMIN_EMAILS` otomatis jadi admin tiap login
dan diarahkan ke `/users`; sisanya ke `/`. Kelola pengguna
(tambah/ubah/hapus): admin saja.

## Keamanan

- **Cookie httpOnly**: JWT disimpan di cookie `access_token` (`HttpOnly`,
  `SameSite=Lax`, `Secure` otomatis di production). Token tidak pernah
  dikirim di body JSON dan tidak disimpan di `localStorage`. Klien
  mobile tetap bisa memakai header `Authorization: Bearer`.
- **CSRF**: pola double-submit cookie. Setiap request POST/PUT/PATCH/DELETE
  wajib menyertakan header `X-CSRF-Token` yang sama dengan cookie
  `csrf_token` (kecuali login/register yang memang belum punya sesi).
- **CSP + hardening**: setiap respons API membawa
  `Content-Security-Policy` ketat (`default-src 'none'`), `X-Frame-Options:
  DENY`, `nosniff`, `Referrer-Policy: no-referrer`, dan `Permissions-Policy`
  minimal.

## Satu binary (API + frontend)

Hasil `npm run build` dibenamkan ke binary via `go:embed`, jadi satu
binary menyajikan semuanya: `/health`, `/api/v1/*`, dan SPA di `/*`
dengan fallback ke `index.html`. Dokumen HTML mendapat CSP khusus SPA
(`script-src 'self'`, framing tetap ditolak); aset `/assets/*` di-cache
lama karena namanya ber-hash.

## Jalan lokal

```bash
cp .env.example .env
docker compose up --build   # API+FE :8080 + Postgres :5432
# atau tanpa docker:
make build                  # web/dist dibuild lalu di-embed
./bin/api                   # butuh Postgres di DATABASE_URL

cd web && bun run dev       # dev :5173 (proxy /api ke :8080)
```

Variabel penting: `JWT_SECRET` (wajib, min 16 char),
`COOKIE_SECURE=true` bila di balik HTTPS tanpa `APP_ENV=production`.
`VITE_API_URL` cukup diisi saat dev; untuk satu binary biarkan kosong
agar frontend memakai origin yang sama.

## Aset (avatar)

Upload via `POST /api/v1/assets` (multipart: `type` + `file`, perlu login).
Format yang diterima: jpg, webp, svg — dikonversi ke WebP di server,
disimpan sebagai `<type>/<uuid>.webp`. Hanya avatar yang di-downscale
(max 512 px); tipe lain menyimpan resolusi asli.

- Driver `local`: file di `UPLOADS_DIR`, disajikan di `/uploads/*`.
- Driver `s3`: butuh `S3_ENDPOINT/BUCKET/ACCESS_KEY/SECRET_KEY/PUBLIC_URL`;
  bucket dibuat otomatis saat start (`EnsureBucket`).
- Hanya `type=avatar` yang dibuka; `product`/`document`/`logo` tinggal
  mengaktifkan `AssetType.Enabled()`.
- Pasang avatar: `PATCH /api/v1/users/me {"avatar_key": "avatar/<uuid>.webp"}` —
  key divalidasi milik storage dan bendanya harus ada, jadi URL avatar
  selalu valid.

## Tes

```bash
go test ./...        # middleware auth/CSRF/CSP
cd web && npm run build
```
