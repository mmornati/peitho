# Deploying the review server

## Docker

Images for `linux/amd64` and `linux/arm64` are published on every release:

```sh
docker run -d --name peitho -p 8790:8790 -v peitho-data:/data \
  -e PEITHO_URL=https://slides.example.com \
  -e PEITHO_OIDC_ISSUER=https://accounts.google.com \
  -e PEITHO_OIDC_CLIENT_ID=... -e PEITHO_OIDC_CLIENT_SECRET=... \
  -e PEITHO_ALLOWED_DOMAINS=example.com -e PEITHO_ADMINS=you@example.com \
  ghcr.io/mmornati/peitho:latest
```

The image is distroless and runs as a non-root user. Data (decks, versions, comments, tokens) lives in the `/data` volume. Settings are environment variables (see [auth.md](auth.md) for the sign-in ones):

| Variable | Default | Meaning |
|---|---|---|
| `PEITHO_ADDR` | `0.0.0.0:8790` | listen address |
| `PEITHO_DATA` | `/data` | data folder |
| `PEITHO_URL` | | public URL (required with sign-in) |
| `PEITHO_INSECURE_NO_AUTH` | | `1` to run without sign-in on a public address: only for a trusted network |

The container has a health check (`peitho health`, which calls `/healthz`).

To try it on your machine without sign-in:

```sh
docker run --rm -p 8790:8790 -e PEITHO_INSECURE_NO_AUTH=1 ghcr.io/mmornati/peitho
```

## Docker Compose with HTTPS

[`deploy/docker-compose.yml`](../deploy/docker-compose.yml) runs Peitho behind Caddy, which gets a Let's Encrypt certificate for your host name:

```sh
cd deploy
cp peitho.env.example peitho.env    # fill it in
PEITHO_HOST=slides.example.com docker compose up -d
```

Use `https://slides.example.com/auth/callback` as the redirect URI of the OAuth client.

## Without Docker

Download a binary from the [releases](https://github.com/mmornati/peitho/releases) (or `go install github.com/mmornati/peitho/cmd/peitho@latest`) and run `peitho serve` with the same flags or variables, behind any reverse proxy that terminates HTTPS.

## Backups

Everything is in the data folder: copy it (or the Docker volume) while the server runs. Files are written atomically.

## Limits

The server keeps its data in files: run one instance per data folder. A Postgres backend for several instances is on the [roadmap](../ROADMAP.md).
