# Sonicos

A WhatsApp bot written in Go using [whatsmeow](https://github.com/tulir/whatsmeow). It links to a real WhatsApp account, processes messages through a durable database-backed queue, and includes an embedded web dashboard for onboarding and management.

This is the complete practical guide: requirements, configuration, local setup, Supabase database setup, Railway/Heroku deployment, backups, tuning, monitoring, troubleshooting, and security.

---

## Requirements

- **Go 1.26+** for local builds.
- **Docker** (optional) for container builds.
- **ffmpeg** and **ffprobe** on `PATH` (or set `FFMPEG_PATH`) for sticker/audio/video conversion.
- **yt-dlp** (`yt-dlp[default,curl-cffi]`) and **Node.js** (or Deno) on `PATH` for `!dl`, `!mp4`, and `!mp3` across 1,000+ video & music sites.
- **gallery-dl** on `PATH` (`uv tool install gallery-dl` or `pip install gallery-dl`) for `!dl`, `!ig`, and `!story` (image posts, carousels, and Instagram stories).
- A **WhatsApp account** — you link it after the bot starts (QR or phone-number pairing).
- A **PostgreSQL database** (Supabase) for cloud hosting, or nothing extra for local SQLite.

---

## Configuration

Configuration is entirely environment-based. `.env.example` contains the full annotated list.

| Variable | Default | Purpose |
|---|---|---|
| `DATABASE_DRIVER` | `sqlite3` | `sqlite3` or `pgx` (PostgreSQL). Auto-detected from `DATABASE_URL`. |
| `DATABASE_URL` | `file:./data/sonicos.db?...` | SQLite path or `postgresql://...` connection string. |
| `BOT_PREFIX` | `!` | Command prefix. |
| `DASHBOARD_PASSWORD` | _(empty)_ | Enables the web dashboard when set. Empty = terminal-only QR pairing. |
| `PORT` | `8080` | HTTP port. Provided automatically by Railway/Heroku — do not set it there. |
| `WORKERS` | `8` | Concurrent message workers (1–256). |
| `QUEUE_SIZE` | `512` | In-memory queue buffer (must be ≥ `WORKERS`). |
| `COMMAND_TIMEOUT` | `300s` | Per-command timeout (e.g. `120s`, `300s`). |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error`. |
| `FFMPEG_PATH` | `ffmpeg` | Path to the ffmpeg binary. |
| `BOT_OWNER` | _(empty)_ | Owner phone number. |
| `BOT_OWNER_JIDS` | _(empty)_ | Comma-separated owner numbers/JIDs (merged with `BOT_OWNER`). |
| `BOT_MODE` | `public` | Access mode: `public` (everyone) or `private` (bot account, owners & sudo only). |
| `BOT_SUDO` / `SUDO_NUMBERS` | _(empty)_ | Comma-separated sudo phone numbers/JIDs allowed in `private` mode. |
| `AUTO_APPROVE_REQUESTS` | `false` | Auto-approve group join requests (`true`/`1`/`yes`). |
| `BLOCKED_NUMBERS` | _(empty)_ | Comma-separated numbers to auto-reject. |
| `CORS_ALLOWED_ORIGINS` | _(empty)_ | Extra allowed CORS origins (same-origin always allowed). |
| `COOKIES_FILE` | _(empty)_ | Local path to a Netscape `cookies.txt` for Instagram stories/login-gated posts. |
| `COOKIES_B64` | _(empty)_ | Base64-encoded `cookies.txt` (ideal for Railway/Heroku env vars). |
| `MEDIA_PROXY` | _(empty)_ | Optional HTTP/SOCKS5 proxy URL used only for media downloads (`yt-dlp`/`gallery-dl`). |
| `TIKTOK_PROXY` | _(empty)_ | Optional proxy override for TikTok URLs when blocked locally by your ISP. |

> **Never commit `.env`.** It is gitignored because it holds your database URL and dashboard password. On Railway/Heroku, set these as environment variables in the host dashboard.

---

## Run locally (SQLite)

```sh
cp .env.example .env
# edit .env to change prefix, owner, etc. (optional)
set -a && . ./.env && set +a
go run ./cmd/sonicos
```

On first start, scan the QR code from **WhatsApp → Linked devices**. The session is stored in `data/sonicos.db` — keep it private, it contains linked-device credentials.

### Media Downloader Setup (Local)

- `!dl <url>` supports videos, music, image posts, carousels, and stories (with a one-shot WhatsApp Poll picker for multi-quality videos or multi-slide posts). `!mp4 <url>`, `!mp3 <url>`, `!ig <url>`, and `!story <username_or_url>` work as direct shortcuts.
- **Instagram Stories & login-walled posts:** Export cookies from a secondary Instagram browser session to `cookies.txt` and set `COOKIES_FILE=./cookies.txt` in `.env` (or `COOKIES_B64` on Railway/Heroku).
- **ISP-blocked sites (e.g. TikTok):** Either run a system VPN or set `TIKTOK_PROXY=socks5h://127.0.0.1:1080` (or `MEDIA_PROXY=...`) in `.env` to route only media downloads through a local proxy without affecting WhatsApp. (`socks5://` is automatically upgraded to `socks5h://` so DNS resolves remotely through the proxy.)

Build a binary:

```sh
go vet ./...
go build -o bin/sonicos ./cmd/sonicos
```

---

## Create the Supabase database

1. Create a free project at [supabase.com](https://supabase.com).
2. In the project, click **Connect** and copy a connection string:
   - **Session pooler** (port `5432`) — recommended for a long-running bot.
   - **Transaction pooler** (port `6543`) — also works.
   - **Direct** connection (`db.<ref>.supabase.co:5432`) — also works.
3. The URL looks like:
   ```
   postgresql://postgres.<ref>:<password>@<host>:5432/postgres
   ```
4. Sonicos auto-detects PostgreSQL from the URL and applies the required SSL and pooler settings. No volume is required.

No tables are created manually — the bot creates its schema on startup.

---

## Deploy to Railway

1. Push this repo to GitHub and create a new Railway project from it. Railway builds the root `Dockerfile` (see `railway.toml`).
2. In **Variables**, add:
   - `DATABASE_URL` = your Supabase connection string
   - `DASHBOARD_PASSWORD` = a strong password
   - `BOT_OWNER` = your phone number (optional)
   - `BOT_PREFIX` = `!` (optional)
   - **Do not** set `PORT` — Railway provides it.
3. Deploy. Open the generated public URL, sign in with `DASHBOARD_PASSWORD`, and link WhatsApp via QR or phone-number pairing.

`railway.toml` points the health check at `/health`.

---

## Deploy to Heroku

1. Create a new Heroku app and deploy this repo (the `Dockerfile` is used via `heroku.yml`).
2. In **Settings → Config Vars**, add:
   - `DATABASE_URL` = your Supabase connection string
   - `DASHBOARD_PASSWORD` = a strong password
   - `BOT_OWNER` = your phone number (optional)
   - **Do not** set `PORT` — Heroku provides it.
3. Open the app URL, sign in with `DASHBOARD_PASSWORD`, and link WhatsApp.

---

## Web dashboard

The embedded console is served at `/` on `$PORT`.

- **With `DASHBOARD_PASSWORD` set** — the dashboard is enabled. Open the app URL, sign in, and link WhatsApp by QR or phone number.
- **With `DASHBOARD_PASSWORD` empty** — the dashboard is disabled; pairing uses the terminal QR in the logs. `/health` still returns `200` so host health checks pass.

The dashboard covers connection/pairing, bot and per-group settings, welcome messages, moderation review, user warnings, and activity logs, with live updates over Server-Sent Events.

---

## Backups and the WhatsApp session

Your linked WhatsApp session lives in the database (a `whatsmeow_*` table in Postgres, or `data/sonicos.db` for SQLite). This is the most important thing to protect.

- **With Supabase** — the session persists across restarts and redeploys automatically. Use Supabase's built-in backups/PITR for extra safety.
- **With SQLite** — back up `data/sonicos.db` regularly. Because it is a single file, stop the bot (or copy the `-wal`/`-shm` files too) before copying to avoid a partial snapshot.
- If the session is lost, you simply re-link by scanning a new QR code; no data is migrated automatically.

---

## Performance and tuning

- **Workers / queue** — increase `WORKERS` (and keep `QUEUE_SIZE` ≥ `WORKERS`) on CPU-heavy hosts with many groups; lower them on small instances to save memory.
- **Command timeout** — raise `COMMAND_TIMEOUT` (e.g. `90s`–`180s`) if large stickers/videos or TTS jobs time out on slow CPUs.
- **ffmpeg** — media conversion is CPU-bound; a host with more cores handles sticker/TTS/download load better.
- **Postgres pooler** — prefer the Session pooler (`5432`) for a persistent bot; the Transaction pooler (`6543`) works but is tuned for short queries.
- **Logging** — use `LOG_LEVEL=warn` in production to reduce noise, `debug` when diagnosing.

---

## Updating and redeploying

- **Railway** — push to the connected GitHub branch; Railway rebuilds and redeploys. Database-backed state is preserved.
- **Heroku** — push to the `main` branch (or trigger a redeploy); state in Supabase is preserved.
- **Local** — `git pull`, then `go run ./cmd/sonicos` (or rebuild the binary).
- After changing environment variables, redeploy/restart so the new values take effect.

---

## Monitoring and health

- The service exposes `GET /health` (always `200`) — wire this into your host's health check (Railway already does via `railway.toml`).
- Watch the structured JSON logs for `WhatsApp connected`, pairing QR output, and any `level":"error"` lines.
- The dashboard's overview shows connection status, uptime, and recent activity.

---

## Troubleshooting

- **`ERROR: type "blob" does not exist (SQLSTATE 42704)` on startup** — the queue table used a SQLite-only `BLOB` column. This is fixed: the column is `bytea` on PostgreSQL and `blob` on SQLite. Run a build that includes the fix.
- **502 / web console not reachable** — the console requires `DASHBOARD_PASSWORD`. Set it in the host's variables and redeploy. `/health` stays `200`.
- **Dashboard shows "disabled"** — `DASHBOARD_PASSWORD` is empty. Set it and restart.
- **WhatsApp disconnects after every redeploy** — the session is stored in the database. With SQLite on an ephemeral container it is lost on redeploy; use Supabase `DATABASE_URL` (or a volume) to persist it.
- **Sticker/TTS/download commands fail** — ensure `ffmpeg`/`ffprobe` are installed (they are in the Docker image) and `FFMPEG_PATH` is correct.
- **Slow or timing-out commands** — increase `COMMAND_TIMEOUT` and `WORKERS` as above.

---

## Security

- Do not commit `.env`, `data/`, or any `*.db` file — they are gitignored.
- Keep `DASHBOARD_PASSWORD` and the database URL only in your host's environment variables.
- The WhatsApp session grants access to your linked account; treat it as a secret.
- Dashboard sessions use opaque server-side tokens in `HttpOnly`, `SameSite=Lax` cookies (`Secure` over HTTPS). Login is rate-limited per IP, and administrative actions emit audit logs.
- Same-origin CORS is enforced by default; extend with `CORS_ALLOWED_ORIGINS` only if hosting the UI separately.

---

## License

See [LICENSE](LICENSE).