# Changelog

All notable changes to Peitho. The project follows [semantic versioning](https://semver.org/); what stays compatible within 1.x is listed under [Stability](https://mmornati.github.io/peitho/docs/#stability).

## Unreleased

### Added

- **Sign in with GitHub** (`--github-client-id`, `PEITHO_GITHUB_CLIENT_SECRET`): an OAuth App, people known by their primary verified email, `--allowed-emails` or `--allowed-domains` required. GitHub Enterprise Server with `--github-url` and `--github-api-url`.
- Deployment guide for Coolify, and publishing from CI with `PEITHO_TOKEN`.
- Tests that call every route and every MCP tool as every role (none, viewer, commenter, editor, owner, admin, signed out).
- **Audit log**: sign-ins, tokens, decks opened, downloaded and published, sharing changes and admin actions, one JSON line per event with the person, how they came (browser, CLI, MCP) and their address. `--audit-log FILE` (or `-` for standard output) for a SIEM; `peitho activity <deck>` shows a deck's last 500 events to its owner and the admins. `--trusted-proxies` takes the client address from `X-Forwarded-For` behind a reverse proxy.
- **`peitho admin`**: list decks without their content, give a deck to someone else, list and revoke the sessions and tokens of a person, unlink an account, open a deck in an emergency.

### Security

Hardening for servers that hold sensitive decks (HR, leadership). Some defaults are stricter: a server that worked with 1.0 may refuse to start, with a message naming the setting to add.

- **Sign-in needs an allowed list**: with OIDC or SAML, the server refuses to start without `--allowed-domains`, `--allowed-emails` or `--admins` (with Google as the provider, any Gmail account could sign in). Pass `--allow-any-account` for an internal provider where every account is a colleague. With GitHub and only `--admins`, any GitHub account was accepted; now only the admins are.
- **`PEITHO_SESSION_KEY` is required** with sign-in on a non-loopback address: the generated key was kept with the data, so a backup or a database dump was enough to forge a session for any account. `--insecure-stored-session-key` keeps the old behaviour. Setting the key signs everybody out once.
- **Secrets from files**: every secret variable can be read from `<NAME>_FILE` (Docker and Kubernetes secrets).
- **Everyone signed in can be a commenter at most**: the editor role, which publishes code that runs in every reader's browser, goes to named people only. A deck shared with everyone as editor gives them the commenter role.
- **Webhooks carry no deck content with sign-in**: only the kind of event, the deck number and links. `--webhook-content full` (`PEITHO_WEBHOOK_CONTENT`) sends titles, authors and comment text as before.
- **Chat notifications can be turned off per deck** in the **Share** panel (`noChannels` in the sharing API), for confidential decks.
- Emails go only to people who can still open the deck: someone removed from it, or no longer allowed on the server, is no longer told about replies.
- The list of a deck's members is shown to its editors and owner only.
- Every page is sent with `Referrer-Policy: same-origin`, `X-Frame-Options: SAMEORIGIN` and `frame-ancestors 'self'`; request bodies must arrive within 5 minutes and idle connections close after 2 minutes.
- Text edits keep the email of their author, like comments.
- A signed-in account removed from `--allowed-domains` or `--allowed-emails` now loses access on its next request: browser sessions, CLI tokens and MCP access tokens were still accepted until they expired.
- A live review stream ends (within 20 seconds) when the deck is unshared or the account is no longer allowed.
- `peitho logout` revokes its token on the server; OAuth clients can revoke theirs at `/oauth/revoke` (RFC 7009, advertised in the server metadata).
- **Encryption at rest**: with `PEITHO_MASTER_KEY`, each deck gets its own key; its versions, comments and edits are encrypted (AES-256-GCM), and the deck key is encrypted with the master key. Existing decks are encrypted when the server starts. Deleting a deck deletes its key.
- **Confidential decks**: named people only (no sharing with everyone signed in), never in chat channels, no comment text in emails, downloads for editors only, and a visible badge.
- **End dates**: a member's access can end on a date, and a deck can be deleted on a date (`memberUntil`, `expiresAt` in the sharing API, date fields in the Share panel).
- **Deletion**: a deck (its owner or an admin), a version or a comment thread can be deleted for good, from the Share panel, `peitho delete` or `DELETE` on the API. Numbers of deleted decks and versions are never given again.
- **Admins no longer read every deck**: they manage decks (list, give to someone else, revoke sessions) without seeing their content. To read one, `peitho admin emergency <deck> --reason ...` opens it for one hour, logged and told to its owner by email. `--admins-read-all` (`PEITHO_ADMINS_READ_ALL=1`) restores the 1.0 behaviour. Decks published before sign-in: give them an owner with `peitho admin owner`.
- **Browser sessions are kept on the server**: signing out, or `peitho admin revoke <email>`, ends them even if someone copied the cookie. Sessions last 12 hours (`--session-ttl`) and `peitho login` tokens 30 days (`--cli-token-ttl`; tokens issued before keep their expiry). Upgrading signs everybody out once.
- **An email stays tied to its account**: the first sign-in binds the email to the account at the provider (`iss` and `sub`, the GitHub user id, the SAML object id or persistent NameID); another account using the same address, such as one from another tenant of a multi-tenant Entra ID app, is refused. `peitho admin unlink <email>` accepts a new account.
- **Rate limits**: 60 sign-in and OAuth requests a minute and 20 OAuth client registrations an hour per address, 300 changes a minute per person; beyond that, `429` with `Retry-After`. `--no-rate-limit` turns them off.
- **Deck scripts are isolated**: on the review server a deck runs in a sandboxed frame with an opaque origin, and the review widget in the page around it, talking through `postMessage`. A deck's JavaScript can no longer use the reader's session to call the API, read other decks or post comments in their name. The page uses a strict Content Security Policy with a nonce, and the frame blocks network requests: `--deck-network` (`PEITHO_DECK_NETWORK=1`) allows remote fonts, images and scripts. The deck frame has no `localStorage`; print from `/d/<id>/raw`.
- A deck that does not exist and a deck you cannot see now give exactly the same `404` answer, on the API, the pages and MCP.
- **MCP access can be narrowed**: on the approval page (or with the OAuth scopes `decks:read`, `decks:write`, `deck:<id>`), an agent gets read-only access and/or a list of decks; it cannot create decks then. No scope still means full access. The page also says where the browser goes back to.
- **`--mcp-clients`** (`PEITHO_MCP_CLIENTS`) limits the MCP clients that can connect, by redirect address (`claude.ai`, `vscode:`, `localhost`).
- **A reused refresh token revokes the whole sign-in** of its MCP client (a stolen copy was used), and the event is audited.
- **Reviewer text is marked as untrusted for agents**: MCP instructions and a `notice` field on answers holding comments and edits tell agents not to follow instructions written in them.
- **`peitho login` shows a code** that the approval page shows too: approve only when they match.
- **JSON webhooks must be signed with sign-in**: the server refuses to start with a JSON webhook and no `PEITHO_WEBHOOK_SECRET`, unless `--insecure-unsigned-webhooks`.
- **Signed releases**: `checksums.txt` is signed with cosign (keyless), each archive has an SPDX SBOM, archives and the image have build provenance attestations, and the image is signed. All GitHub Actions are pinned to a commit SHA. See "Verifying a release" in SECURITY.md.

### Fixed

- Two slides could get the same derived id when a heading read like another one's numbered duplicate ("Intro 2" after two "Intro" slides): the duplicate now takes the next free number. Decks without such a clash keep their ids.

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
