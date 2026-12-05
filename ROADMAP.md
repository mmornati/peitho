# Roadmap

Peitho is built in small, usable steps. Each version is useful on its own.

## v0.1: format and CLI (done)

- [x] Markdown deck format: frontmatter, `---` separators, layouts, slide ids, speaker notes
- [x] Stable element ids (`data-sid`) on every block, ready for anchored comments
- [x] Single-file HTML output: inlined CSS, JS and images, works offline, prints to PDF
- [x] Keyboard, touch, overview, speaker notes, deep links
- [x] Themes as design systems: W3C design tokens + shared layouts, `brand:` overrides, `extends:`
- [x] Three built-in themes: Agora, Nyx, Fresco
- [x] `lint`, `inspect`, `themes preview`
- [x] Agent instructions (`AGENTS.md`, Claude Code skill)

## v0.2: review server and MCP, without authentication (done)

- [x] `peitho serve`: publish built decks as numbered versions, file-based storage
- [x] Review widget injected in published versions: comment on any element, threads, replies, resolve
- [x] Inline text edits by reviewers, recorded as edits (before/after, author, element)
- [x] `peitho publish` / `peitho pull`, `.peitho.json` link between a folder and a deck
- [x] MCP server (Streamable HTTP): `get_feedback`, `get_deck`, `get_slide`, `reply_comment`, `resolve_comment`, `set_edit_status`, `publish_deck`... and a `fix_deck` prompt

## v0.3: sharing beyond one machine

- [ ] Sign-in with OIDC (Google Workspace first), roles per deck
- [ ] OAuth on the MCP server with the same SSO
- [ ] Docker image; Postgres storage option
- [ ] Notifications when an agent answers

## Later

- [ ] SAML
- [ ] Visual diff between versions
- [ ] Slidev-compatible input
