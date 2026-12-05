# Peitho: notes for coding agents working on this repository

- Go module `github.com/mmornati/peitho`; the CLI is in `cmd/peitho`, everything else in `internal/`.
- Before finishing a change: `gofmt`, `go vet ./...`, `golangci-lint run ./...`, `go test -race ./...`.
- If the generated HTML changes on purpose, refresh the golden file with `go test ./internal/render -run TestGolden -update` and review the diff.
- End-to-end tests: `cd e2e && npm ci && npx playwright test`. They build the binary and the example decks themselves.
- The `data-sid` scheme (`<slide-id>.<kind><n>`) is a public contract used by review comments: do not change it casually.
- The output must stay a single self-contained HTML file that works offline.
- Docs for deck authors: `docs/format.md`, `docs/themes.md`. For agents writing decks: `skills/peitho/SKILL.md`.
