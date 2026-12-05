# Peitho: notes for coding agents working on this repository

- Go module `github.com/mmornati/peitho`; the CLI is in `cmd/peitho`, everything else in `internal/`.
- Before finishing a change: `gofmt`, `go vet ./...`, `golangci-lint run ./...`, `go test -race ./...`.
- If the generated HTML changes on purpose, refresh the golden file with `go test ./internal/render -run TestGolden -update` and review the diff.
- End-to-end tests: `cd e2e && npm ci && npx playwright test`. They build the binary and the example decks themselves.
- The `data-sid` scheme (`<slide-id>.<kind><n>`) is a public contract used by review comments: do not change it casually.
- The output must stay a single self-contained HTML file that works offline.
- Docs for deck authors: `docs/format.md`, `docs/themes.md`, `docs/review.md` (server, widget, MCP), `docs/auth.md` (SSO, roles, OAuth for MCP).
- Access control lives in `internal/access` (roles) and `internal/auth` (OIDC sign-in, sessions, CLI tokens, OAuth authorization server). Every HTTP handler and MCP tool checks the caller's role on the deck; keep it that way when adding one. Tests use the fake provider in `internal/auth/fakeidp` (never use it elsewhere).
- The review widget (`internal/server/assets/review.js`) is injected by the server only; it must never end up in a built deck. For agents writing decks: `skills/peitho/SKILL.md`.
