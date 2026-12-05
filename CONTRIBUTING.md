# Contributing to Peitho

Thanks for helping. Issues and pull requests are welcome.

## Setup

You need Go (see `go.mod`) and, for the end-to-end tests, Node.js 22.

```sh
make test        # go test -race ./...
make lint        # golangci-lint v2 (see .golangci.yml)
make e2e         # builds the binary, builds the example decks, runs Playwright
```

## Layout of the code

| Path | What |
|---|---|
| `cmd/peitho` | the binary |
| `internal/cli` | commands and flags |
| `internal/deck` | Markdown deck parser (frontmatter, slides, directives, notes, ids) |
| `internal/render` | HTML builder; `assets/` holds the base CSS, the runtime JS and the page template |
| `internal/theme` | theme loader; `builtin/` holds the embedded themes |
| `internal/lint` | deck checks |
| `internal/scaffold` | `peitho new` starter deck |
| `internal/store` | file storage of decks, versions, comments and edits |
| `internal/review` | publish and review logic shared by the HTTP and MCP servers |
| `internal/server` | review server; `assets/` holds the review widget and the dashboard |
| `internal/mcpserver` | MCP tools and prompt |
| `internal/publish` | build from uploaded source files, collect a deck folder |
| `e2e/` | Playwright tests against built decks |

## Rules of thumb

- Output must stay a single file that works offline: no external URLs in the generated HTML.
- Element ids (`data-sid`) are a public contract: changing how they are computed breaks review comments. Discuss it in an issue first.
- If you change the HTML output on purpose, run `make golden` and commit the updated `internal/render/testdata/golden.html`.
- New layouts must be supported by every built-in theme and covered by the starter deck, which the e2e tests check for overflow.
- Commit messages follow [Conventional Commits](https://www.conventionalcommits.org/) (`feat:`, `fix:`, `docs:`...).

## Releases

Tag `vX.Y.Z` on `main`; the release workflow runs GoReleaser and publishes binaries for Linux, macOS and Windows.
