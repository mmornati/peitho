# Sign-in, sharing and access

Without options, `peitho serve` runs for one person on `127.0.0.1` and asks nobody to sign in. To share decks with other people, turn on sign-in with any OpenID Connect provider (Google Workspace, Microsoft Entra ID, Okta, Keycloak, Authentik...) any SAML 2.0 identity provider (ADFS, Entra ID, Okta, Shibboleth, PingFederate...), or GitHub accounts.

Once sign-in is on:

- every page and API call needs a signed-in user, and each deck is visible only to the people it is shared with;
- the CLI signs in once with `peitho login`;
- MCP clients (Claude Code, VS Code, any client that supports MCP authorization) sign in with the same SSO through OAuth 2.1. Peitho is the authorization server of its `/mcp` endpoint: no token to copy around.

## 1. Create an OAuth client at your provider

Using SAML or GitHub instead? Skip to [SAML 2.0](#saml-20) or [GitHub](#github).

The redirect URI is `<public URL>/auth/callback`, for example `https://slides.example.com/auth/callback`.

**Google Workspace**: in the Google Cloud console, open *APIs & Services → Credentials → Create credentials → OAuth client ID*, type *Web application*, and add the redirect URI. Set the OAuth consent screen to *Internal* so that only your organization can sign in. The issuer is `https://accounts.google.com`.

**Microsoft Entra ID**: register an application with a *Web* redirect URI. The issuer is `https://login.microsoftonline.com/<tenant id>/v2.0`.

**Okta, Keycloak, Authentik...**: create an OIDC web application (authorization code flow) and use the issuer URL the provider shows.

## 2. Start the server

```sh
export PEITHO_OIDC_CLIENT_SECRET=...        # never on the command line
peitho serve --addr 0.0.0.0:8790 --url https://slides.example.com --data /srv/peitho \
  --oidc-issuer https://accounts.google.com --oidc-client-id 1234.apps.googleusercontent.com \
  --allowed-domains example.com --admins marco@example.com
```

| Flag | Environment | Meaning |
|---|---|---|
| `--url` | `PEITHO_URL` | public URL, used for redirects and links (required with sign-in) |
| `--oidc-issuer` | `PEITHO_OIDC_ISSUER` | turns sign-in on |
| `--oidc-client-id` | `PEITHO_OIDC_CLIENT_ID` | OAuth client id |
| | `PEITHO_OIDC_CLIENT_SECRET` | OAuth client secret |
| `--allowed-domains` | `PEITHO_ALLOWED_DOMAINS` | comma-separated email domains that may sign in (with one domain, Google only offers accounts of that domain) |
| `--allowed-emails` | `PEITHO_ALLOWED_EMAILS` | extra addresses allowed whatever their domain (external reviewers) |
| `--admins` | `PEITHO_ADMINS` | people who manage every deck and the sessions of people, without reading decks (see [Administrators](#administrators)) |
| `--admins-read-all` | `PEITHO_ADMINS_READ_ALL=1` | let admins read every deck, as before 1.1 |
| `--session-ttl` | `PEITHO_SESSION_TTL` | how long a browser session lasts (default `12h`) |
| `--cli-token-ttl` | `PEITHO_CLI_TOKEN_TTL` | how long a `peitho login` token lasts (default `720h`, 30 days) |
| `--audit-log` | `PEITHO_AUDIT_LOG` | audit log: a file, or `-` for standard output; default: in the server log (see [Audit log](#audit-log)) |
| `--trusted-proxies` | `PEITHO_TRUSTED_PROXIES` | addresses or CIDRs of your reverse proxies, whose `X-Forwarded-For` gives the client address |
| `--no-rate-limit` | `PEITHO_NO_RATE_LIMIT=1` | turn the rate limits off |
| `--mcp-clients` | `PEITHO_MCP_CLIENTS` | MCP clients allowed to connect, by where they send the browser back: host names (`claude.ai`, subdomains included), schemes (`vscode:`) or `localhost` (Claude Code, native apps); default: any (see [MCP clients](#5-mcp-clients)) |
| `--insecure-unsigned-webhooks` | `PEITHO_INSECURE_UNSIGNED_WEBHOOKS=1` | accept JSON webhooks without `PEITHO_WEBHOOK_SECRET` |
| | `PEITHO_SESSION_KEY` | key that signs session cookies (32 bytes or more): **required** on a non-loopback address, e.g. `openssl rand -base64 48` |
| `--allow-any-account` | `PEITHO_ALLOW_ANY_ACCOUNT=1` | let any account of the provider sign in when `--allowed-domains` and `--allowed-emails` are empty |
| `--insecure-stored-session-key` | `PEITHO_INSECURE_STORED_SESSION_KEY=1` | accept, on a non-loopback address, a session key generated and kept with the data |

Peitho refuses to start without `--allowed-domains`, `--allowed-emails` or `--admins`: with Google as the provider, any Gmail account could otherwise sign in. For an internal provider where every account is a colleague (Keycloak, an Okta or Entra tenant with an app assignment), pass `--allow-any-account`. With only `--admins`, only the admins can sign in.

The session key signs the browser session cookies. Without `PEITHO_SESSION_KEY`, Peitho generates one and keeps it with the data (`<data>/auth/session.key` or the database); anyone who gets a backup or a database dump could then forge a session for any account, admins included. That is why a server listening on a non-loopback address refuses to start without it, unless you pass `--insecure-stored-session-key`. Changing the key signs everybody out.

Peitho knows people by their email, so it ties each email to the account that first signed in with it (the `iss` and `sub` of the OpenID Connect token, the GitHub user id, or the SAML object id or persistent NameID). Another account showing up with the same address, from another tenant of a multi-tenant Entra ID app or an address that changed hands, is refused. If the account really changed (someone recreated in the directory), an admin runs `peitho admin unlink <email>` and the next sign-in binds the new account. With Entra ID, prefer a single-tenant app registration (`https://login.microsoftonline.com/<tenant>/v2.0` as issuer).

Every secret variable (`PEITHO_SESSION_KEY`, `PEITHO_OIDC_CLIENT_SECRET`, `PEITHO_GITHUB_CLIENT_SECRET`, `PEITHO_SMTP_PASSWORD`, `PEITHO_WEBHOOKS`, `PEITHO_WEBHOOK_SECRET`, `PEITHO_DATABASE_URL`) can also be read from a file: set `<NAME>_FILE` to its path (Docker and Kubernetes secrets).

Peitho refuses to listen on a non-loopback address without sign-in unless you pass `--insecure-no-auth`. Put it behind HTTPS (a reverse proxy or a load balancer): session cookies are marked `Secure` when the public URL is `https`.

### SAML 2.0

Use SAML when your identity provider does not speak OpenID Connect, or when your company asks for it. Everything else stays the same: roles, `peitho login`, OAuth for MCP clients and the allowed domains all work with a SAML sign-in.

1. Start the server with the metadata of your identity provider, as a URL or a file:

    ```sh
    peitho serve --addr 0.0.0.0:8790 --url https://slides.example.com --data /srv/peitho \
      --saml-metadata https://login.example.com/saml/metadata \
      --allowed-domains example.com --admins marco@example.com
    ```

2. Register Peitho at your identity provider with its metadata, served at `<public URL>/auth/saml/metadata`. If the provider wants the values one by one:

    | Setting | Value |
    |---|---|
    | Entity ID (audience) | `https://slides.example.com/auth/saml/metadata` |
    | Assertion Consumer Service (reply URL), HTTP-POST | `https://slides.example.com/auth/saml/acs` |
    | NameID | email address, or any format if the email is sent as an attribute |
    | Attributes | the email (`email`, `mail`, or the Microsoft `emailaddress` claim) and, if you like, a display name |

    **Microsoft Entra ID**: *Enterprise applications → New application → Create your own application*, then *Single sign-on → SAML*. Upload Peitho's metadata file, and give `--saml-metadata` the *App Federation Metadata Url* that Entra shows. The default claims already carry the email and the name.

    **Okta**: create a *SAML 2.0* app integration with the single sign-on URL and audience above, and use the *Metadata URL* of the *Sign On* tab.

    **ADFS**: add a relying party trust from Peitho's metadata URL and a claim rule that sends *E-Mail-Addresses*. The metadata is at `https://<adfs>/FederationMetadata/2007-06/FederationMetadata.xml`.

| Flag | Environment | Meaning |
|---|---|---|
| `--saml-metadata` | `PEITHO_SAML_METADATA` | metadata of the identity provider (`https://` URL or file); turns SAML sign-in on, instead of OIDC |
| `--saml-entity-id` | `PEITHO_SAML_ENTITY_ID` | entity ID of Peitho, if the provider needs another one (default: the metadata URL above) |
| `--saml-cert`, `--saml-key` | `PEITHO_SAML_CERT`, `PEITHO_SAML_KEY` | PEM files of Peitho's key pair; by default a self-signed RSA key pair is created once and kept in `<data>/auth/saml-sp.pem` (or in the database) |

How it works: Peitho sends an `AuthnRequest` with the HTTP-Redirect binding and reads the answer posted to `/auth/saml/acs`. It checks the signature against the provider's metadata, the audience, the validity window and that the answer is for the request this browser started (the request ID is kept in a signed cookie, so a stolen answer cannot be replayed elsewhere). Encrypted assertions are supported. Sign-ins started from the identity provider's portal are not accepted: open Peitho, it sends you to sign in. When the metadata comes from a URL, Peitho reads it again every day, so certificate rollovers at the provider need no restart.

The answer comes back as a cross-site POST, so Peitho must be served over HTTPS (the pending request cookie is `SameSite=None; Secure`). Over plain `http`, only an identity provider on the same host works, which is enough for local tests.

### GitHub

Sign in with GitHub accounts: handy for a personal server, open source reviewers or a team that lives on GitHub. GitHub is not an OpenID Connect provider for people's sign-in, so Peitho talks to it as an OAuth App and knows each person by the **primary email address GitHub verified** on their account.

1. On GitHub, open *Settings → Developer settings → OAuth Apps → New OAuth App* (or the same page of an organization). Set the *Homepage URL* to your public URL and the *Authorization callback URL* to `<public URL>/auth/callback`, for example `https://slides.example.com/auth/callback`. Then *Generate a new client secret*.
2. Start the server, with the people allowed in:

    ```sh
    export PEITHO_GITHUB_CLIENT_SECRET=...      # never on the command line
    peitho serve --addr 0.0.0.0:8790 --url https://slides.example.com --data /srv/peitho \
      --github-client-id Ov23li... \
      --allowed-emails marco@example.com,sophie@example.org --admins marco@example.com
    ```

Everybody has a GitHub account, so `--allowed-emails` or `--allowed-domains` is required: Peitho refuses to start without one. Peitho asks GitHub for `read:user` and `user:email` only (read-only: the name and the email addresses). An account whose primary email is not verified is refused. Roles, sharing, `peitho login` and OAuth for MCP clients work as with the other sign-ins.

| Flag | Environment | Meaning |
|---|---|---|
| `--github-client-id` | `PEITHO_GITHUB_CLIENT_ID` | client id of the OAuth App; turns sign-in with GitHub on |
| `--github-client-secret` | `PEITHO_GITHUB_CLIENT_SECRET` | its client secret (prefer the variable) |
| `--github-url`, `--github-api-url` | `PEITHO_GITHUB_URL`, `PEITHO_GITHUB_API_URL` | GitHub Enterprise Server only: `https://github.example.com` and `https://github.example.com/api/v3` |

## 3. Roles and sharing

| Role | Can |
|---|---|
| viewer | open the deck, its versions and comments |
| commenter | + comment, reply, resolve, suggest text edits |
| editor | + publish new versions, mark edits applied or rejected |
| owner | + change sharing. The person who published the deck first. |

The owner shares a deck from the review panel (**Share**): add people by email with a role, and optionally give a role to *everyone signed in* (everyone your domains allow): viewer or commenter. The editor role goes to named people only, since an editor publishes HTML and JavaScript that runs in every reader's browser; a deck shared with everyone as editor before 1.1 now gives them the commenter role. The list of members is shown to the deck's editors and owner only. The **Share** panel also turns the deck's chat notifications off, for confidential decks (see [notifications](review.md#notifications)). Admins manage every deck without reading it (see below). Decks published before sign-in was turned on have no owner: everyone signed in can view them, and an admin gives them to someone with `peitho admin owner`.

### Confidential decks, end dates and deletion

For HR, leadership or legal decks, the owner ticks **Confidential** in the **Share** panel (`"confidential": true` in the sharing API). A confidential deck:

- is for named people only: it cannot be shared with *everyone signed in*;
- never goes to chat channels, and the emails about it say what happened and link to the deck, without the text of comments or the summary of changes;
- can be downloaded (`/raw`, the source, `get_deck` and the other source tools of MCP) by its editors and owner only;
- shows a red **Confidential** badge to everyone who opens it.

Each member can get an end date (the date field next to their role; `"memberUntil": {"bob@example.com": "2027-01-31"}`): their access ends at the end of that day. The deck itself can get one too (**Delete the deck on**, `"expiresAt"`): that day it is deleted for good.

Deleting is final: there is no bin.

- **The deck**: its owner or an admin, from the **Share** panel (**Delete this deck**), `peitho delete <id> --yes` or `DELETE /api/decks/<id>`. This deletes the versions, comments, edits and activity of the deck, and its encryption key.
- **One version**, such as a file published by mistake: the owner, with `peitho delete <id> --version N --yes`.
- **One comment thread**: its author or the owner, with `peitho delete <id> --comment N --yes`.

A deleted deck's number is never given again.

### Encryption at rest

Set `PEITHO_MASTER_KEY` (32 bytes or more, e.g. `openssl rand -base64 48`; or `PEITHO_MASTER_KEY_FILE`) and every deck gets its own AES-256 key. The deck's versions (HTML and source) and its comments and edits are encrypted with that key (AES-GCM). The deck key is itself encrypted with the master key and kept apart from the content.

A database dump, a copy of the data folder or a backup is unreadable without the master key. Deleting a deck deletes its key, so the deck can no longer be read from the live data. A backup taken before the deletion still holds the encrypted key: it stays readable for as long as you keep that backup and the master key. Decks written before the key was set are encrypted when the server starts.

Deck titles, owners and members stay in clear, to list and share decks. Keep the master key out of the backups (a secret manager, Docker or Kubernetes secrets). If it is lost, the decks are lost.

Comments, replies and versions carry the name of the signed-in person: the name typed in the widget is only used without sign-in.

What someone without the right role gets, in the browser, the API and MCP alike:

- not signed in: the sign-in page (pages), `401` (API, `/mcp`);
- signed in, but the deck is not shared with them: `404`, exactly as for a deck that does not exist, so deck ids tell nothing (like GitHub's private repositories); the deck is not in their dashboard nor in `list_decks`;
- shared with a role that is too low (a viewer who comments, a commenter who publishes...): `403`, or an MCP tool error naming the role needed. Nothing is changed.

Removing someone from `--allowed-domains` or `--allowed-emails` (or from the deck's sharing) takes effect on their next request: their browser session, CLI token and MCP tokens stop working, and a live review stream they had open ends within 20 seconds.

### Sessions and people who leave

Browser sessions are kept on the server: signing out ends the session for every copy of the cookie, and a session lasts 12 hours (`--session-ttl`). `peitho login` tokens last 30 days (`--cli-token-ttl`), MCP access tokens one hour and their refresh tokens 30 days. When someone leaves, or loses a laptop, an admin ends everything at once:

```sh
peitho admin sessions bob@example.com   # browser sessions, CLI and MCP tokens
peitho admin revoke bob@example.com     # end them all now
```

Someone who leaves usually keeps an address of the allowed domain until the directory removes it: revoke their sessions, and give their decks to someone else.

### Administrators

Admins (`--admins`) run the server; they do not read the decks of others. They can:

- list every deck with its title, owner and number of members (`peitho admin decks`), and see a deck's activity (`peitho activity <id>`);
- give a deck to someone else, when its owner leaves or for decks published before sign-in (`peitho admin owner <id> <email>`). The previous and new owners get an email. An admin cannot give someone else's deck to themselves;
- end the sessions and tokens of a person (`peitho admin revoke`) and unlink an account (`peitho admin unlink`);
- open a deck in an emergency (legal hold, an owner who is gone): `peitho admin emergency <id> --reason "..."` gives them the owner role on that deck for one hour. The reason goes to the audit log and, by email, to the deck's owner.

`--admins-read-all` gives admins the owner role on every deck, as before 1.1.

### Audit log

Peitho records, one JSON line per event: sign-ins (and refusals), sign-outs, CLI and MCP tokens issued and revoked, decks opened, downloaded (`/raw`, the source, `get_deck` from an agent) and published, sharing changes, and every admin action. Each line has the time, the person, how they came (`browser`, `cli` or `mcp`), their address, the deck and version, the outcome and details:

```json
{"time":"2026-12-06T09:12:03Z","action":"deck.view","outcome":"ok","actor":"bob@example.com","via":"browser","ip":"198.51.100.7","deck":12,"version":3}
```

By default the lines go to the server log; `--audit-log /var/log/peitho/audit.jsonl` writes them to a file (append only, mode 0600) and `--audit-log -` to standard output, for Splunk, Elastic, Sentinel or any log shipper. The owner of a deck and the admins also see its last 500 events with `peitho activity <id>` (`GET /api/decks/<id>/activity`).

Behind a reverse proxy, set `--trusted-proxies` (e.g. `10.0.0.0/8`) so that the address is the client's, taken from `X-Forwarded-For`, and not the proxy's.

### Rate limits

Each address may make 60 sign-in and OAuth requests a minute and register 20 OAuth clients an hour (one more every 3 minutes); each person may make 300 changes a minute (comments, edits, publications, MCP calls). Beyond that the server answers `429` with `Retry-After`. Set `--trusted-proxies` behind a reverse proxy, otherwise everyone shares the proxy's address. `--no-rate-limit` turns the limits off.

### Deck scripts

A deck runs its own JavaScript in reviewers' browsers. Since 1.1 it runs in a sandboxed frame (`sandbox` without `allow-same-origin`), so it has an opaque origin: the browser does not send it the session cookie, does not let it read answers from Peitho, and Peitho refuses its writes. It talks to the review widget only through a small set of `postMessage` messages (selected element, slide changes, edited text), which the widget checks. Its Content Security Policy also blocks every network request, so a deck cannot send what it shows to another site; `--deck-network` (`PEITHO_DECK_NETWORK=1`) lifts that for decks that need remote fonts, images or scripts. The page around the frame only runs Peitho's own scripts (CSP with a nonce). A deck can still show misleading content to its readers, so the editor role stays for people you trust. Every page is served with `Referrer-Policy: same-origin` and may only be framed by Peitho itself.

## 4. CLI

```sh
peitho login --server https://slides.example.com
peitho publish slides.md
```

`peitho login` opens the browser, you approve, and the CLI receives a token on a loopback port. The command prints a short code (`ABCD-EFGH`) and the approval page shows it too: approve only if they match, so that a link someone else sent you cannot pass for your own sign-in. The token is valid 30 days (`--cli-token-ttl` on the server). Tokens are stored in `~/.config/peitho/credentials.json` (macOS: `~/Library/Application Support/peitho/`), one per server. In CI, set `PEITHO_TOKEN` instead. `peitho logout` revokes the token on the server and forgets it locally.

## 5. MCP clients

```sh
claude mcp add --transport http peitho https://slides.example.com/mcp
```

In Claude Code, run `/mcp`, choose *peitho* and *Authenticate*: your browser opens, you sign in with the SSO and approve. VS Code does the same when it first connects. The agent then acts as you: it sees the decks you can see, and the replies it posts are tagged *agent* and name you.

The approval page says where the browser goes back to (the application's address, or *an application on this computer*), and lets you narrow what the agent gets:

- **Read only**: the agent reads decks, comments and edits, but cannot reply, resolve, publish or create decks (your role is capped at viewer for that connection).
- **Only these decks**: a list of deck numbers; the agent sees nothing else and cannot create decks.

A client can ask for this itself with the OAuth scopes `decks:read` (read only), `decks:write` and `deck:<id>` (one per deck); `decks`, or no scope, means everything you can do, as in 1.0. The approval page can only take rights away from what the client asked for. Admins' agents never manage decks.

`--mcp-clients` (`PEITHO_MCP_CLIENTS`) limits which applications can connect at all, by their redirect address: for example `--mcp-clients localhost,vscode:` allows Claude Code and VS Code and refuses web clients. Registrations and approvals of other clients are refused, and clients registered before are checked again at each approval.

Text written by reviewers (comments, replies, edits) reaches the agent: someone who can comment on a deck could try to give the agent instructions. The MCP server tells agents to treat that text as data, and every tool answer that holds some carries a `notice` saying so. Give agents the narrowest access that does the job, and review what they publish (the [diff](review.md#see-what-changed-between-versions) shows it).

Under the hood, `/mcp` answers `401` with a link to its [protected resource metadata](https://www.rfc-editor.org/rfc/rfc9728); Peitho publishes [authorization server metadata](https://www.rfc-editor.org/rfc/rfc8414), accepts [dynamic client registration](https://www.rfc-editor.org/rfc/rfc7591) of public clients, and issues access tokens (1 hour) and rotating refresh tokens (30 days) with the authorization code flow and PKCE. Tokens can be revoked at `/oauth/revoke` ([RFC 7009](https://www.rfc-editor.org/rfc/rfc7009)): revoking an access or refresh token ends the whole sign-in of that client. A refresh token works once; if a used one comes back (a stolen copy, replayed by someone else or by the client after the thief), every token of that sign-in is revoked and the event is in the audit log: reconnect the client. A client that cannot do OAuth can send a CLI token as `Authorization: Bearer <token>`.

## Storage

`<data>/auth/session.key` signs the cookies, `<data>/auth/saml-sp.pem` holds the SAML key pair when SAML is on, `<data>/auth/tokens.json` keeps the registered OAuth clients and the SHA-256 of every token and browser session (never the tokens themselves), `<data>/auth/identities.json` ties each email to its account at the provider, and `<data>/auth/activity/` keeps the last events of each deck. Delete a line of `tokens.json`, or the whole file, to revoke tokens. With PostgreSQL storage both live in the `peitho_blobs` table (keys `auth/session.key`, `auth/saml-sp.pem` and `auth/tokens.json`), so every instance shares them; delete the `auth/tokens.json` row to revoke every token.
