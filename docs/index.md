# Peitho documentation

Peitho turns a Markdown file into a single, self-contained HTML presentation, lets people comment on the deployed deck, and gives that feedback to your coding agent through MCP so it can fix the deck and publish a new version.

New here? Start with the [website](https://mmornati.github.io/peitho/) and its [two-minute video](https://mmornati.github.io/peitho/video/).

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
| [Deck format](format.md) | Frontmatter, slides, layouts, ids, notes, images, code |
| [Themes](themes.md) | Built-in themes, brand overrides, writing your own |
| [Review and MCP](review.md) | The review server, the widget, [changes between versions](review.md#see-what-changed-between-versions), the MCP tools, notifications |
| [Sign-in and roles](auth.md) | SSO with OpenID Connect or SAML 2.0, sharing, CLI and MCP sign-in |
| [Deployment](deploy.md) | Docker, Compose with HTTPS, PostgreSQL, backups |

For coding agents writing decks, the repository ships a skill: [`skills/peitho/SKILL.md`](https://github.com/mmornati/peitho/blob/main/skills/peitho/SKILL.md).
