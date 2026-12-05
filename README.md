# Peitho

**Slides as code, made for coding agents.**

[![CI](https://github.com/mmornati/peitho/actions/workflows/ci.yml/badge.svg)](https://github.com/mmornati/peitho/actions/workflows/ci.yml)
[![CodeQL](https://github.com/mmornati/peitho/actions/workflows/codeql.yml/badge.svg)](https://github.com/mmornati/peitho/actions/workflows/codeql.yml)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)

Peitho turns a Markdown file into a **single, self-contained HTML presentation**: no server, no network, no dependencies. Every element of every slide gets a **stable id**, so that review comments can be anchored to it and a coding agent (Claude Code, GitHub Copilot, Codex...) can find and fix exactly what a reviewer pointed at.

> Peitho is the Greek goddess of persuasion and eloquence, which is what a good deck is for.

**Status:** v1.0, stable. The deck format, the `data-sid` ids, the CLI, the HTTP API and the MCP tools stay compatible across 1.x ([what that covers](https://mmornati.github.io/peitho/docs/#stability)). See the [changelog](CHANGELOG.md) and the [roadmap](ROADMAP.md).

What you get:

- **Write**: Markdown (or Slidev) in, one self-contained HTML file out, three themes and your own brand.
- **Review**: comments and text edits on any element of the deployed deck, live presence like in Google Slides.
- **Fix**: your coding agent reads the feedback over MCP, fixes the source, publishes the next version and answers every thread.
- **Compare**: every version kept, side by side, word and Markdown diffs, and a pixel overlay for theme and style changes.
- **Notify**: Slack or Google Chat webhooks, and email digests.
- **Run it for a team**: SSO with OpenID Connect, SAML 2.0 or GitHub, roles per deck, Docker, files or PostgreSQL.

**Website:** [mmornati.github.io/peitho](https://mmornati.github.io/peitho/), with a [short video](https://mmornati.github.io/peitho/video/) and the [documentation](https://mmornati.github.io/peitho/docs/).

## Quick start

```sh
go install github.com/mmornati/peitho/cmd/peitho@latest

peitho new my-talk --theme agora     # starter deck showing every layout
peitho build my-talk/slides.md       # -> my-talk/dist/index.html
```

Open `dist/index.html` in any browser. Use the arrow keys, **O** for the overview, **N** for speaker notes, **F** for fullscreen, **?** for help. Print it to get a PDF.

## A deck

```markdown
---
title: Quarterly review
theme: nyx
brand:
  primary: "#0B5FFF"
---

<!-- layout: cover -->
# Quarterly review

Q4 2026

---

<!-- id: results -->
## Results

- Revenue up **12%**
- Two new markets

<!-- notes: Mention the churn numbers if asked. -->
```

Slides are separated by `---`. Layouts, slide ids and notes are HTML comments, so the file stays readable Markdown. The full format is in [docs/format.md](docs/format.md).

## Themes (design systems)

Changing the look of a deck is one line: `theme: agora`. The Markdown never contains styles.

| Theme | For | Style |
|---|---|---|
| `agora` | business, clients | light, sober, one accent color |
| `nyx` | tech talks, demos | dark, monospace titles, code highlighting |
| `fresco` | keynotes, storytelling | warm, serif titles, big images |

```sh
peitho themes                           # list the themes
peitho themes preview slides.md         # the same deck in every theme, side by side
```

Add your own touch with `brand:` overrides, or write a theme (design tokens + CSS) that `extends:` a built-in one. See [docs/themes.md](docs/themes.md).

## Review and fix with your agent

```sh
peitho serve                                   # review server on http://127.0.0.1:8790
peitho publish my-talk/slides.md               # publish version 1, prints the review URL
claude mcp add --transport http peitho http://127.0.0.1:8790/mcp
```

Reviewers open the deck, press **C**, click any element and comment on it or fix its text inline; they see each other live, slide by slide. Then ask your agent: **"fix deck 1"**. Through MCP it reads the comments and edits grouped by slide, changes the Markdown, publishes version 2 and answers every thread. Details in [docs/review.md](docs/review.md).

To try the whole loop, publish the French demo deck in [`examples/demo`](examples/demo/slides.md): `cd examples/demo && peitho publish`.

To share decks with your team, turn on SSO with OpenID Connect or SAML 2.0 (Google Workspace, Entra ID, Okta, Keycloak, ADFS...) or sign-in with GitHub: people sign in, each deck has an owner, editors, commenters and viewers, `peitho login` connects the CLI, and MCP clients sign in with the same SSO through OAuth. See [docs/auth.md](docs/auth.md). To deploy it, use the Docker image or the Compose example with HTTPS, with files or PostgreSQL storage: [docs/deploy.md](docs/deploy.md). To hear about new comments, agent replies and versions in Slack or Google Chat, set `PEITHO_WEBHOOKS`; to email the people concerned, set `PEITHO_SMTP_URL` ([docs/review.md](docs/review.md#notifications)).

## Working with coding agents

- `peitho new` writes an `AGENTS.md` next to the deck, so agents know the format.
- [`skills/peitho/SKILL.md`](skills/peitho/SKILL.md) is a skill for Claude Code (and any agent that reads skills).
- `peitho lint` reports what makes a deck hard to review or theme (hard-coded colors, missing images, dense slides), with `--json` output for agents.
- `peitho inspect` prints the deck structure (slide ids, layouts) as JSON.

## Commands

| Command | What it does |
|---|---|
| `peitho new <folder> [--theme NAME]` | create a starter deck |
| `peitho build <deck.md> [-o FILE] [--theme NAME\|PATH] [--strict] [--no-lint]` | build the single-file HTML |
| `peitho lint <deck.md> [--json]` | check the deck |
| `peitho inspect <deck.md>` | deck structure as JSON |
| `peitho convert <deck.md> [-o FILE]` | rewrite a deck (for example a [Slidev](docs/format.md#coming-from-slidev) one) in Peitho's format |
| `peitho themes [list]` / `peitho themes preview <deck.md> [-o DIR]` | list or compare themes |
| `peitho serve [--addr] [--data] [--url]` | run the review server and the MCP server |
| `peitho publish <deck.md> [--server] [--deck ID\|--new] [-m MSG]` | publish a new version |
| `peitho login [--server URL]` / `peitho logout` | connect the CLI to a server with sign-in |
| `peitho health [--addr HOST:PORT]` | check that a server answers (Docker health check) |
| `peitho pull <deck-id> [--server] [-o DIR]` | download a deck's source |
| `peitho diff [deck-id] [--from N] [--to N] [--stat\|--json]` | what changed between two versions |

## Development

```sh
make test      # unit tests (race detector)
make lint      # golangci-lint
make e2e       # Playwright end-to-end tests on the built decks
make golden    # refresh the golden HTML after an intended output change
```

CI runs lint, unit tests on Linux, macOS and Windows, a fuzzing pass on the parser, `govulncheck`, CodeQL, a GoReleaser snapshot build and the end-to-end tests in Chromium, Firefox and WebKit. See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[Apache License 2.0](LICENSE).
