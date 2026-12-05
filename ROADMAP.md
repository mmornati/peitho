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

## v0.3: sharing beyond one machine (done)

- [x] Sign-in with OIDC (Google Workspace, Entra ID, Okta, Keycloak...), allowed domains and admins
- [x] Sign-in with SAML 2.0 (ADFS, Entra ID, Okta, Shibboleth...), as an alternative to OIDC
- [x] Roles per deck (viewer, commenter, editor, owner) and sharing from the review panel
- [x] `peitho login` for the CLI
- [x] OAuth 2.1 on the MCP server with the same SSO (dynamic client registration, PKCE, refresh token rotation)
- [x] Docker image (distroless, amd64/arm64, ghcr.io), Compose example with HTTPS
- [x] PostgreSQL storage option (several instances behind a load balancer)
- [x] Notifications: webhooks (Slack, Google Chat, signed JSON) for comments, replies (agents included), resolutions and versions
- [x] Live review: who is on the deck and on which slide, comments, replies, edits and versions as they happen (Server-Sent Events)
- [x] Email notifications: one digest per person (owner and editors for comments, the thread for replies, members for versions)
- [x] Diff between versions: slides side by side with the changes outlined, word diff, Markdown diff, linked feedback (`/d/<id>/diff`, `peitho diff`, MCP `get_diff`, link in version notifications)

## v1.0: stable (done)

Everything above, plus:

- [x] Visual diff of rendered slides: overlay (difference, fade, swipe) and detection of theme and style changes
- [x] Slidev-compatible input: per-slide frontmatter, notes, layouts mapped, `peitho convert`
- [x] Stability promise for 1.x: deck format, `data-sid` ids, CLI, HTTP API, MCP tools and storage stay compatible

## Next

Ideas are welcome in [issues](https://github.com/mmornati/peitho/issues). New feedback channels (chat apps beyond webhooks, issue trackers) are not planned for now.
