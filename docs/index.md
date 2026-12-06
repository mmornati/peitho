# Peitho documentation

Peitho turns a Markdown file into a single, self-contained HTML presentation, lets people comment on the deployed deck, and gives that feedback to your coding agent through MCP so it can fix the deck and publish a new version.

New here? Start with the [website](https://mmornati.github.io/peitho/) and its [short video](https://mmornati.github.io/peitho/video/).

## Get started

```sh
go install github.com/mmornati/peitho/cmd/peitho@latest

peitho new my-talk --theme agora     # starter deck showing every layout
peitho build my-talk/slides.md       # -> my-talk/dist/index.html

peitho serve                         # review server on http://127.0.0.1:8790
peitho publish my-talk/slides.md     # prints the review URL
claude mcp add --transport http peitho http://127.0.0.1:8790/mcp
```

Then ask your agent: **"fix deck 1"**, and see what it changed with `peitho diff 1`.

## Guides

| Guide | What it covers |
|---|---|
| [Deck format](format.md) | Frontmatter, slides, layouts, ids, notes, images, code, [coming from Slidev](format.md#coming-from-slidev) |
| [Themes](themes.md) | Built-in themes, brand overrides, writing your own |
| [Review and MCP](review.md) | The review server, the widget, [reviewing together live](review.md#reviewing-together-live), [changes between versions](review.md#see-what-changed-between-versions) with the pixel overlay, the MCP tools, [webhooks](review.md#notifications) and [emails](review.md#emails) |
| [Sign-in and roles](auth.md) | SSO with OpenID Connect, SAML 2.0 or GitHub, sharing, CLI and MCP sign-in |
| [Deployment](deploy.md) | Docker, Compose with HTTPS, PostgreSQL, backups |

For coding agents writing decks, the repository ships a skill: [`skills/peitho/SKILL.md`](https://github.com/mmornati/peitho/blob/main/skills/peitho/SKILL.md).

## Stability

Peitho follows [semantic versioning](https://semver.org/). From 1.0 on, these stay compatible in every 1.x release:

- the deck format (frontmatter, directives, layouts) and the `data-sid` element ids, which review comments are anchored to;
- the CLI commands and their flags;
- the HTTP API under `/api/` and the names and arguments of the MCP tools;
- the storage: a newer 1.x server reads the data folder or the PostgreSQL database of an older one, with nothing to migrate by hand.

New features add commands, flags, fields and tools; they do not change or remove existing ones. The one exception is security: a 1.x release may make a default stricter (a server that refuses to start until a setting is given, a role that can no longer be granted to everyone), always with a clear error message, an opt-out flag where it makes sense, and a note under *Security* in the changelog. The look of the built-in themes may still be polished in a minor release. Breaking changes wait for 2.0 and are listed in the [changelog](https://github.com/mmornati/peitho/blob/main/CHANGELOG.md).
