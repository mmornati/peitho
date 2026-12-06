# Deploying the review server

## Docker

Images for `linux/amd64` and `linux/arm64` are published on every release:

```sh
docker run -d --name peitho -p 8790:8790 -v peitho-data:/data \
  -e PEITHO_URL=https://slides.example.com \
  -e PEITHO_OIDC_ISSUER=https://accounts.google.com \
  -e PEITHO_OIDC_CLIENT_ID=... -e PEITHO_OIDC_CLIENT_SECRET=... \
  -e PEITHO_ALLOWED_DOMAINS=example.com -e PEITHO_ADMINS=you@example.com \
  -e PEITHO_SESSION_KEY="$(openssl rand -base64 48)" \
  ghcr.io/mmornati/peitho:latest
```

The image is distroless and runs as a non-root user. Data (decks, versions, comments, tokens) lives in the `/data` volume. Settings are environment variables (see [auth.md](auth.md) for the sign-in ones; for SAML, set `PEITHO_SAML_METADATA` instead of the `PEITHO_OIDC_*` variables; for GitHub, `PEITHO_GITHUB_CLIENT_ID` and `PEITHO_GITHUB_CLIENT_SECRET`):

| Variable | Default | Meaning |
|---|---|---|
| `PEITHO_ADDR` | `0.0.0.0:8790` | listen address |
| `PEITHO_DATA` | `/data` | data folder |
| `PEITHO_DATABASE_URL` | | PostgreSQL URL: store everything in PostgreSQL instead of the data folder |
| `PEITHO_URL` | | public URL (required with sign-in) |
| `PEITHO_WEBHOOKS` | | webhook URLs for notifications, comma-separated (see [review.md](review.md#notifications)) |
| `PEITHO_WEBHOOK_SECRET` | | signs JSON webhook payloads; required for JSON webhooks with sign-in |
| `PEITHO_MCP_CLIENTS` | any | MCP clients allowed to connect, e.g. `localhost,vscode:` (see [auth.md](auth.md#5-mcp-clients)) |
| `PEITHO_WEBHOOK_CONTENT` | `minimal` with sign-in | `full` to send titles, authors and comment text to webhooks |
| `PEITHO_MASTER_KEY` | | encrypts decks, comments and edits at rest, one key per deck (see [auth.md](auth.md#encryption-at-rest)); keep it out of the backups |
| `PEITHO_AUDIT_LOG` | server log | audit log file, or `-` for standard output (see [auth.md](auth.md#audit-log)) |
| `PEITHO_TRUSTED_PROXIES` | | your reverse proxy's addresses or CIDRs, so the audit log and rate limits see the client's address |
| `PEITHO_SESSION_TTL`, `PEITHO_CLI_TOKEN_TTL` | `12h`, `720h` | how long browser sessions and `peitho login` tokens last |
| `PEITHO_ADMINS_READ_ALL` | | `1` to let admins read every deck (as before 1.1) |
| `PEITHO_DECK_NETWORK` | | `1` to let decks load fonts, images and scripts from other sites (blocked by default) |
| `PEITHO_SESSION_KEY` | | signs session cookies, required with sign-in (see [auth.md](auth.md)); any secret can also come from a file with `<NAME>_FILE` |
| `PEITHO_SMTP_URL`, `PEITHO_SMTP_PASSWORD` | | SMTP server for email notifications (see [review.md](review.md#emails)) |
| `PEITHO_EMAIL_FROM` | `peitho@<host>` | sender of email notifications |
| `PEITHO_EMAIL_DIGEST` | `2m` | how long events are gathered into one email per person |
| `PEITHO_INSECURE_NO_AUTH` | | `1` to run without sign-in on a public address: only for a trusted network |

The container has a health check (`peitho health`, which calls `/healthz`).

To try it on your machine without sign-in:

```sh
docker run --rm -p 8790:8790 -e PEITHO_INSECURE_NO_AUTH=1 ghcr.io/mmornati/peitho
```

## Docker Compose with HTTPS

[`deploy/docker-compose.yml`](https://github.com/mmornati/peitho/blob/main/deploy/docker-compose.yml) runs Peitho behind Caddy, which gets a Let's Encrypt certificate for your host name:

```sh
cd deploy
cp peitho.env.example peitho.env    # fill it in
PEITHO_HOST=slides.example.com docker compose up -d
```

Use `https://slides.example.com/auth/callback` as the redirect URI of the OAuth client.

## Coolify (or any Docker platform)

On [Coolify](https://coolify.io), create a resource from the Docker image `ghcr.io/mmornati/peitho:latest`, port `8790`, with a domain (Coolify's proxy handles HTTPS) and a persistent volume mounted on `/data`. Add the variables, for example with GitHub sign-in:

```sh
PEITHO_URL=https://slides.example.com
PEITHO_GITHUB_CLIENT_ID=Ov23li...
PEITHO_GITHUB_CLIENT_SECRET=...            # mark it as a secret
PEITHO_ALLOWED_EMAILS=you@example.com,reviewer@example.org
PEITHO_ADMINS=you@example.com
PEITHO_SESSION_KEY=...                     # openssl rand -base64 48, mark it as a secret
PEITHO_TRUSTED_PROXIES=10.0.0.0/8,172.16.0.0/12   # Coolify's proxy, so logs show the client's address
PEITHO_MASTER_KEY=...                      # openssl rand -base64 48, mark it as a secret: encrypts the decks
```

The callback URL of the GitHub OAuth App is `https://slides.example.com/auth/callback`. To keep data in PostgreSQL instead of the volume, add a PostgreSQL resource and set `PEITHO_DATABASE_URL`.

Publishing from a repository's CI: create a token once with `peitho login --server https://slides.example.com` (it is in `~/.config/peitho/credentials.json`, valid 30 days, or what the server's `--cli-token-ttl` says), store it as the `PEITHO_TOKEN` secret, and run `peitho publish slides.md --server https://slides.example.com` in the workflow.

## Without Docker

Download a binary from the [releases](https://github.com/mmornati/peitho/releases) (or `go install github.com/mmornati/peitho/cmd/peitho@latest`) and run `peitho serve` with the same flags or variables, behind any reverse proxy that terminates HTTPS.

## PostgreSQL

By default the server keeps its data in files, so one instance per data folder. Set `PEITHO_DATABASE_URL` (or `--database`) to keep decks, versions, comments, sign-in tokens and the session key in PostgreSQL instead:

```sh
PEITHO_DATABASE_URL='postgres://peitho:secret@db:5432/peitho?sslmode=require' peitho serve
```

- Several instances can then share the database behind a load balancer: sign-ins, tokens and MCP clients work on every instance. Writes are serialized by a PostgreSQL advisory lock, which is plenty for review traffic.
- Peitho creates its tables (`peitho_decks`, `peitho_versions`, `peitho_reviews`, `peitho_blobs`) on start; the user needs the right to create tables in its schema the first time. Use `search_path` in the URL to pick a schema.
- Tested in CI with PostgreSQL 18.
- Prefer the environment variable to the flag: a password on the command line shows in `ps`. The startup banner prints only the host and database.

The Compose example has a PostgreSQL service you can turn on: uncomment it and set `PEITHO_DATABASE_URL` in `peitho.env`.

## Backups

With files, everything is in the data folder: copy it (or the Docker volume) while the server runs. Files are written atomically. With PostgreSQL, back up the database as usual (`pg_dump`).
