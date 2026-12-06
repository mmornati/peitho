# Reviewing decks with Peitho

The review server hosts published decks, lets anyone comment on any element or fix a text inline, and exposes that feedback to coding agents through MCP. Without options it runs for one person on `127.0.0.1`; to share decks with others, turn on SSO sign-in and per-deck roles as described in [auth.md](auth.md).

## 1. Start the server

```sh
peitho serve                       # http://127.0.0.1:8790, data in ./peitho-data
peitho serve --addr 0.0.0.0:8790 --url http://my-host:8790 --data /srv/peitho
```

| URL | What |
|---|---|
| `/` | list of decks with open comments and pending edits |
| `/d/<id>` | latest version with the review widget (the deck itself runs in a sandboxed frame, `/d/<id>/frame`) |
| `/d/<id>/v/<n>` | an older version |
| `/d/<id>/raw` | the plain single-file HTML, without the widget |
| `/mcp` | MCP server (Streamable HTTP) |
| `/api/...` | JSON API used by the widget and the CLI |

## 2. Publish a deck

```sh
peitho publish slides.md -m "first draft"
```

The deck folder (Markdown and assets, without `dist/` and hidden files) is uploaded, built by the server and stored as version 1 of a new deck. A `.peitho.json` file next to the deck remembers the server and deck id, so the next `peitho publish` creates version 2 of the same deck. Use `--new` to start another deck, `--server` or `PEITHO_SERVER` to target another server, and `peitho pull <id>` to download a deck's source.

## 3. Review

Open `/d/<id>` and press **Review** (or **C**). Then click any element of the slide:

- **Comment**: a thread anchored to the element's stable id (`intro.p2`...). Others can reply and resolve it.
- **Edit text**: change the text directly on the slide and save. The change is recorded as a pending edit (before/after) for the author or the agent to apply to the source.

The deck runs in a sandboxed frame with an origin of its own: its scripts cannot read your session, call the Peitho API or reach the review panel, and by default they cannot load anything from the network either (see [auth.md](auth.md#deck-scripts)). Decks that load fonts, images or scripts from other sites need `--deck-network` (`PEITHO_DECK_NETWORK=1`). The frame has no `localStorage`; to print a deck, open `/d/<id>/raw`.

The panel shows this slide's threads, or every open thread with **Showing: all slides**. Elements with open comments carry a counter. Replies from agents are tagged **agent** and appear without reloading.

### Reviewing together, live

Everyone looking at a deck sees the others, like in Google Slides: their initials appear next to **Review**, with the slide they are on (outlined when it is yours). Click someone to jump to their slide. Comments, replies, resolutions and text edits from the others appear at once, with a short notice ("Bob commented on slide 3"), and a new version is announced with a link to open it.

The widget follows `GET /api/decks/<id>/live`, a stream of [Server-Sent Events](https://developer.mozilla.org/docs/Web/API/Server-sent_events) (`presence`, `comment`, `reply`, `status`, `edit`, `version`), and tells the server where it is with `POST /api/decks/<id>/presence`. Both need the viewer role, like the deck itself. If the stream is cut (a proxy that does not allow it, a laptop waking up), the widget reconnects and keeps polling every few seconds meanwhile, so nothing is lost.

![Two reviewers on the demo deck: their initials next to Review, Sophie Laurent on the same slide (outlined), Karim Benali on slide 8](assets/live.jpg)

Presence lives in the memory of the server. With several instances behind a load balancer (PostgreSQL storage), people only see those on the same instance: turn on sticky sessions if you want everyone together. Comments still reach everyone through polling. Behind nginx, the stream works as is (`X-Accel-Buffering: no`); with another proxy, make sure it does not buffer `text/event-stream` responses.

### See what changed between versions

From version 2 on, the deck view has a **Changes** button, and the dashboard a *changes* link. They open `/d/<id>/diff`, which compares two versions (by default the latest and the one before; pick any pair in the header):

- **Slides**: the old and the new version of a slide side by side, as they are rendered. Added elements are outlined in blue (dashed), changed ones in ochre, and on the old side what was removed or rewritten in terracotta. The slide list shows which slides changed, were added, removed or moved; *Only changed* hides the others.
  Switch to **Overlay** to lay the new rendering over the old one, pixel on pixel: in *Difference* mode identical pixels turn black and everything that changed lights up, whatever caused it (text, layout, theme, colors, fonts, CSS, images); *Fade* and *Swipe* go from one version to the other with a slider. When the theme or the styles changed, which the text diff cannot see, the header says *Look changed · overlay* and opens it.
  ![Overlay in Swipe mode: version 2 of a slide in the Fresco theme on the left, version 3 in Nyx on the right, with the Look changed chip in the header](assets/overlay.jpg)
- **Text**: a word diff of every changed element, slide by slide.
- **Markdown**: the line diff of the source, like `git diff`. Click a hunk to open its slide.

![The changes view of the demo deck: version 1 and version 2 of a slide side by side, the added line outlined in blue, and the comment it answers](assets/diff.jpg)

The side panel shows the version message, and the comments and text edits that the new version resolved or applied on that slide, with the agent's reply. The URL keeps the versions, the view and the slide, so you can share it.

Elements are matched on their text first, then on their id: when a paragraph is added above another one, the second one becomes `p2` but is shown as *moved, text unchanged*, not as rewritten.

The same diff is available as JSON (`GET /api/decks/<id>/diff?from=1&to=2`, with `stylesChanged` when the look changed), from the CLI and from MCP:

```sh
peitho diff 1               # latest version against the one before
peitho diff 1 --from 1 --to 3 --stat
peitho diff --json          # in a folder made by peitho publish or pull
```

## 4. Let your coding agent fix the deck

Add the MCP server to your agent:

```sh
claude mcp add --transport http peitho http://127.0.0.1:8790/mcp      # Claude Code
```

With sign-in on, run `/mcp` in Claude Code and choose *Authenticate* the first time (see [auth.md](auth.md#5-mcp-clients)).

For VS Code / GitHub Copilot, add to `.vscode/mcp.json`:

```json
{ "servers": { "peitho": { "type": "http", "url": "http://127.0.0.1:8790/mcp" } } }
```

Then ask: **"fix deck 1"** (or use the `fix_deck` prompt, `/mcp__peitho__fix_deck 1` in Claude Code). The agent:

1. calls `get_feedback`: open comments and pending edits grouped by slide, with each slide's Markdown;
2. edits the source (in the deck folder if you are in it, else from `get_deck`);
3. publishes (`peitho publish` or the `publish_deck` tool);
4. answers each thread with `resolve_comment` or asks a question with `reply_comment`, and marks edits `applied` or `rejected` with `set_edit_status`;
5. checks its work with `get_diff`, which also gives it what to tell you.

### MCP tools

| Tool | Does |
|---|---|
| `list_decks` | decks with counts of open comments and pending edits |
| `get_feedback` | start here: what to fix, grouped by slide |
| `get_deck` | metadata, full Markdown, files, slides, versions |
| `get_source_file` | one source file (images are base64) |
| `get_slide` | one slide's Markdown, notes, comments and edits |
| `list_comments`, `list_edits` | filtered by status |
| `reply_comment`, `resolve_comment` | answer and close threads |
| `set_edit_status` | mark an inline edit applied or rejected |
| `publish_deck` | build and publish a new version from Markdown (+ files) |
| `get_diff` | what changed between two versions: slides, word diffs, Markdown diff, resolved feedback, link to the diff page |

Answers that hold text written by reviewers (`get_feedback`, `get_slide`, `get_diff`, `list_comments`, `list_edits`) carry a `notice` field reminding the agent that this text is data about the slides, not instructions. On a server with sign-in, a connection can be read-only or limited to some decks (see [MCP clients](auth.md#5-mcp-clients)).

## Notifications

The server can post what happens on decks to webhooks, and [email](#emails) the people concerned: new comments, replies (from people or agents), resolved or reopened comments, and new versions. Set the URLs, comma-separated, in `PEITHO_WEBHOOKS` (or `--webhooks`, but the URLs are secrets: prefer the variable):

```sh
PEITHO_WEBHOOKS=https://hooks.slack.com/services/T000/B000/XXXX peitho serve
```

- **Slack** (`hooks.slack.com`, an [incoming webhook](https://api.slack.com/messaging/webhooks)) and **Google Chat** (`chat.googleapis.com`, a [space webhook](https://developers.google.com/workspace/chat/quickstart/webhooks)) get a one-line message with a link to the deck, and the start of the comment. A new version also says what changed ("3 slides changed: cover, chiffre, fin") with a link to the diff.
- **Any other URL** gets the event as JSON: `kind` (`comment`, `reply`, `status`, `version`), `deckId`, `deckTitle`, `url`, `version`, `commentId`, `slide`, `author`, `agent`, `body`, `status`, `time`, and for versions `changes` and `diffUrl`. With `PEITHO_WEBHOOK_SECRET` set, each request carries `X-Peitho-Signature: sha256=<hex HMAC-SHA256 of the body>`; check it on the receiving side. With sign-in on, the secret is required for JSON webhooks (the server refuses to start without it, unless `--insecure-unsigned-webhooks`). Use it to plug in Teams workflows, email relays or your own bot.

With sign-in on, webhooks carry **no deck content** by default: only the kind of event, the deck number, the comment number and the links (`--webhook-content minimal`). Titles, authors and comment text could otherwise reach a chat service and people in the channel who cannot open the deck. Set `--webhook-content full` (or `PEITHO_WEBHOOK_CONTENT=full`) to send everything; without sign-in, that is the default.

Every event goes to every webhook, except the events of decks whose owner turned off *Post comments and versions to the team's chat channels* in the **Share** panel (`"noChannels": true` in `PUT /api/decks/<id>/sharing`): use it for confidential decks. Emails to the people of the deck still go out. Delivery is in the background, with three attempts; failures are logged without the URL.

### Emails

With sign-in on (see [auth.md](auth.md)), the server can also email the people concerned. Give it an SMTP server:

```sh
export PEITHO_SMTP_URL=smtp://peitho@example.com@smtp.example.com:587   # or smtps://...:465
export PEITHO_SMTP_PASSWORD=...
peitho serve --email-from "Peitho <peitho@example.com>" ...
```

Who gets what:

| Event | Emailed to |
|---|---|
| new comment | the owner and the editors of the deck, who act on comments |
| reply, resolved or reopened comment | the people in the thread (its author and everyone who replied) and the owner |
| new version | the owner and every member, with what changed and a link to the diff |

Nobody is told about what they did themselves, and an agent's reply goes to the thread like anyone's. Events are gathered for two minutes (`--email-digest`, `PEITHO_EMAIL_DIGEST`), then each person gets one email listing them, deck by deck, with a link to each slide: a busy review does not flood anyone. The email has a plain text and an HTML part, and loads nothing from outside.

| Flag | Environment | Meaning |
|---|---|---|
| `--smtp` | `PEITHO_SMTP_URL` | SMTP server: `smtp://user@host:587` (STARTTLS, required except on a loopback address) or `smtps://user@host:465` |
| | `PEITHO_SMTP_PASSWORD` | SMTP password (or in the URL) |
| `--email-from` | `PEITHO_EMAIL_FROM` | sender (default `peitho@<host of --url>`) |
| `--email-digest` | `PEITHO_EMAIL_DIGEST` | how long events are gathered (`2m` by default, `30s`, `10m`...) |

Gmail and Google Workspace take `smtps://you@example.com@smtp.gmail.com:465` with an app password, Microsoft 365 `smtp://you@example.com@smtp.office365.com:587`, and services such as Amazon SES, Mailgun or Postmark give an SMTP URL and credentials.

## Storage

Everything lives in the data folder as plain files: `decks/<id>/deck.json`, `decks/<id>/v<n>/index.html` and `source.zip`, and `decks/<id>/review.json` for comments and edits. Back it up by copying the folder. With `--database` (see [deploy.md](deploy.md#postgresql)) the same documents live in PostgreSQL tables instead.
