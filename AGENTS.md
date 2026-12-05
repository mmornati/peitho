# Peitho: notes for coding agents working on this repository

- Go module `github.com/mmornati/peitho`; the CLI is in `cmd/peitho`, everything else in `internal/`.
- Before finishing a change: `gofmt`, `go vet ./...`, `golangci-lint run ./...`, `go test -race ./...`.
- If the generated HTML changes on purpose, refresh the golden file with `go test ./internal/render -run TestGolden -update` and review the diff.
- End-to-end tests: `cd e2e && npm ci && npx playwright test`. They build the binary and the example decks themselves.
- The `data-sid` scheme (`<slide-id>.<kind><n>`) is a public contract used by review comments: do not change it casually.
- The output must stay a single self-contained HTML file that works offline.
- Notifications: `internal/notify` (webhooks, email digests through SMTP; `review.Recipients` picks who gets an email). Tests use `internal/notify/fakesmtp`.
- Live review: `internal/live` (in-memory hub: presence and review events per deck), streamed by `GET /api/decks/<id>/live` (SSE) and fed by `POST /api/decks/<id>/presence`; the widget falls back to polling.
- Docs for deck authors: `docs/format.md`, `docs/themes.md`, `docs/review.md` (server, widget, MCP), `docs/auth.md` (SSO, roles, OAuth for MCP).
- Access control lives in `internal/access` (roles) and `internal/auth` (OIDC, SAML or GitHub sign-in, sessions, CLI tokens, OAuth authorization server). Every HTTP handler and MCP tool checks the caller's role on the deck; keep it that way when adding one. Tests use the fake providers in `internal/auth/fakeidp` (OIDC) and `internal/auth/fakesaml` (SAML, on crewjam/saml) and `internal/auth/fakegithub` (GitHub OAuth App); never use them elsewhere.
- Version diffs: `internal/diff` (matching slides and elements, word and line diffs), `review.Service.Diff`, the page `/d/<id>/diff` (`internal/server/assets/diff.*`, plain JS, no innerHTML) with sandboxed frames `/d/<id>/diff/frame` (also stacked in the Overlay view, with `mix-blend-mode: difference`; `review.Diff.StylesChanged` compares the built style sheets), `peitho diff` and the MCP tool `get_diff`. `render.Outline` must hand out the same sids as `render.Build`.
- The review widget (`internal/server/assets/review.js`) is injected by the server only; it must never end up in a built deck. For agents writing decks: `skills/peitho/SKILL.md`.
- Website: `site/` (landing page and the JS explainer video, plain HTML/CSS/JS, no dependencies) plus the docs built with Zensical from `docs/` (`mkdocs.yml`, `pip install -r requirements-docs.txt && zensical build`). `.github/workflows/pages.yml` publishes both to GitHub Pages. Screenshots come from a real run: `node site/scripts/capture.mjs <peitho binary>` (needs `cd e2e && npm ci`); the voice over from `site/video/script.json` with `site/scripts/voiceover.py`. Keep the site free of trackers and external requests.
- Record user-facing changes in `CHANGELOG.md` (under an "Unreleased" heading until the next tag). From 1.0 the deck format, `data-sid`, CLI flags, `/api/` and MCP tools must stay backward compatible (see "Stability" in `docs/index.md`).
