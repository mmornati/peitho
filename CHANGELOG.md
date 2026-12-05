# Changelog

All notable changes to Peitho. The project follows [semantic versioning](https://semver.org/); what stays compatible within 1.x is listed under [Stability](https://mmornati.github.io/peitho/docs/#stability).

## Unreleased

### Added

- **Sign in with GitHub** (`--github-client-id`, `PEITHO_GITHUB_CLIENT_SECRET`): an OAuth App, people known by their primary verified email, `--allowed-emails` or `--allowed-domains` required. GitHub Enterprise Server with `--github-url` and `--github-api-url`.
- Deployment guide for Coolify, and publishing from CI with `PEITHO_TOKEN`.
- Tests that call every route and every MCP tool as every role (none, viewer, commenter, editor, owner, admin, signed out).

### Security

- A signed-in account removed from `--allowed-domains` or `--allowed-emails` now loses access on its next request: browser sessions, CLI tokens and MCP access tokens were still accepted until they expired.
- A live review stream ends (within 20 seconds) when the deck is unshared or the account is no longer allowed.
- `peitho logout` revokes its token on the server; OAuth clients can revoke theirs at `/oauth/revoke` (RFC 7009, advertised in the server metadata).
- A deck that does not exist and a deck you cannot see now give exactly the same `404` answer, on the API, the pages and MCP.

## 1.0.0

The first stable release. Everything below, from 0.1 on, plus what came after 0.3.0:

### Added

- **Live review**, like in Google Slides: reviewers see who else has the deck open and on which slide, follow someone with a click, and get comments, replies, resolutions, text edits and new versions as they happen (Server-Sent Events at `GET /api/decks/<id>/live`, presence at `POST /api/decks/<id>/presence`, polling as a fallback).
- **Email notifications**: one digest per person through SMTP (`--smtp`, `--email-from`, `--email-digest`, or `PEITHO_SMTP_URL`...). The owner and editors hear about comments, a thread's participants about its replies and status, every member about new versions; nobody is told about their own actions.
- **Visual diff**: in the changes view, *Overlay* lays the new rendering of a slide over the old one (*Difference*, *Fade*, *Swipe*). Theme and style changes, which the text diff cannot see, are detected (`stylesChanged` in the JSON diff) and flagged as *Look changed*.
- **SAML 2.0 sign-in** as an alternative to OpenID Connect (`--saml-metadata`), for ADFS, Entra ID, Okta, Shibboleth...
- **Slidev input**: Slidev decks (per-slide frontmatter, notes, layouts) build as they are, and `peitho convert` rewrites them in Peitho's format.
- A stability promise for 1.x, a security policy with supported versions, and this changelog.
- Website: the explainer video shows live review, the overlay, email digests and SAML.

## 0.3.0

- Sign-in with OpenID Connect (Google Workspace, Entra ID, Okta, Keycloak...), allowed domains and admins.
- Roles per deck (viewer, commenter, editor, owner) and sharing from the review panel; `peitho login` for the CLI.
- OAuth 2.1 on the MCP server with the same SSO (dynamic client registration, PKCE, refresh token rotation).
- Docker image (distroless, amd64 and arm64, on ghcr.io), a Compose example with HTTPS, `peitho health`.
- PostgreSQL storage, for several instances behind a load balancer.
- Webhook notifications (Slack, Google Chat, signed JSON) for comments, replies, resolutions and versions.
- Changes between versions: slides side by side, word diff, Markdown diff, linked feedback (`/d/<id>/diff`, `peitho diff`, MCP `get_diff`).
- Website with a narrated explainer video, and the documentation site.

## 0.2 (milestone, not released on its own)

- `peitho serve`: a review server keeping every published version.
- The review widget: comments anchored to any element, threads, replies, resolution, and inline text edits.
- `peitho publish` and `peitho pull`.
- An MCP server (`get_feedback`, `get_slide`, `reply_comment`, `resolve_comment`, `publish_deck`...) and a `fix_deck` prompt for coding agents.

## 0.1 (milestone, not released on its own)

- The Markdown deck format: frontmatter, `---` separators, layouts, slide ids, speaker notes.
- Stable element ids (`data-sid`) on every block.
- Single-file HTML output that works offline and prints to PDF.
- Themes as design systems (W3C design tokens and shared layouts, `brand:` overrides, `extends:`), with Agora, Nyx and Fresco built in.
- `peitho new`, `build`, `lint`, `inspect`, `themes`; an `AGENTS.md` and a skill for coding agents.
