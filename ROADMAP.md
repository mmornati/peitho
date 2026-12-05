# Roadmap

Peitho is built in small, usable steps. Each version is useful on its own.

## v0.1: format and CLI (this version)

- [x] Markdown deck format: frontmatter, `---` separators, layouts, slide ids, speaker notes
- [x] Stable element ids (`data-sid`) on every block, ready for anchored comments
- [x] Single-file HTML output: inlined CSS, JS and images, works offline, prints to PDF
- [x] Keyboard, touch, overview, speaker notes, deep links
- [x] Themes as design systems: W3C design tokens + shared layouts, `brand:` overrides, `extends:`
- [x] Three built-in themes: Agora, Nyx, Fresco
- [x] `lint`, `inspect`, `themes preview`
- [x] Agent instructions (`AGENTS.md`, Claude Code skill)

## v0.2: self-hosted review server

- [ ] Publish a built deck as a numbered version
- [ ] Review widget injected in published versions: comment on any element, threads, resolve
- [ ] Inline text edits by reviewers, recorded as edit events (before/after, author, element)
- [ ] Sign-in with OIDC (Google Workspace first), roles per deck
- [ ] Docker image, single Go binary + Postgres

## v0.3: MCP server ("fix deck 123")

- [ ] Remote MCP server, OAuth with the same SSO
- [ ] Tools: `get_deck`, `list_open_comments`, `list_human_edits`, `get_slide_context`, `reply`, `resolve`, `publish`
- [ ] The agent fixes the source locally, republishes, and answers every thread

## Later

- [ ] SAML
- [ ] Visual diff between versions
- [ ] Slidev-compatible input
