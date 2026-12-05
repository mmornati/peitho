---
name: peitho
description: Write, edit and build Peitho slide decks (Markdown to single-file HTML). Use when the user asks for slides, a presentation or a deck, or works on a slides.md built with peitho.
---

# Peitho decks

Peitho builds a Markdown file into one self-contained HTML presentation.

## Workflow

1. New deck: `peitho new <folder> --theme <agora|nyx|fresco>` (run `peitho themes` to list themes, and ask the user which look they want if they did not say: agora = business, nyx = tech talk, fresco = keynote).
2. Edit `<folder>/slides.md`.
3. Check: `peitho lint <folder>/slides.md --json` must return no `error`; fix warnings when you can.
4. Build: `peitho build <folder>/slides.md` writes `<folder>/dist/index.html`.

## Format

- Frontmatter: `title`, `author`, `theme`, `lang`, `brand` (`primary`, `accent`, `font`, `logo`).
- Slides are separated by a line with only `---`.
- Directives at the top of a slide: `<!-- layout: NAME -->`, `<!-- id: slug -->`, `<!-- image: path -->`.
- Layouts: `default`, `cover`, `section`, `two-cols` (split with a `::right::` line), `image-right` (needs `image`), `quote`, `big-number`, `center`.
- Speaker notes: `<!-- notes: ... -->`.
- A Slidev deck (per-slide YAML frontmatter) builds as it is; when asked to move it to Peitho, run `peitho convert slides.md -o slides.md.new`, check it, then replace the file.

## Rules

- Give every slide an explicit `<!-- id: ... -->` when you create it, and never change existing ids: review comments are attached to them.
- Never write colors, fonts or `<style>` in slides. To change the look, change `theme` or `brand`.
- One idea per slide, under 120 words. Prefer a list of 3 to 5 short items.
- Use local images (`./assets/...`) so the HTML works offline.
- When the user points at an element id such as `results.p2`, it means the second paragraph of the slide with id `results`.

## Review feedback (MCP)

When the user asks to "fix deck N" and the `peitho` MCP server is available:

1. `get_feedback` with the deck id: open comments and pending text edits grouped by slide, with each slide's Markdown.
2. Edit the source. If the current folder has a `.peitho.json` for that deck, edit the local files; otherwise use `get_deck` (and `get_source_file`).
3. Apply each pending edit exactly (an edit's `sid` tells you the element), unless it is clearly wrong.
4. Publish: `peitho publish <deck.md>` in the deck folder, or the `publish_deck` tool.
5. `resolve_comment` each addressed comment with a one-line reply saying what changed; `set_edit_status` each edit (`applied` or `rejected` with a note). Use `reply_comment` to ask when a comment is unclear.
6. `get_diff` to check that the new version changes only what you meant to; sum it up for the user with its `summaryText` and `url`.

If the server uses sign-in: a tool error saying you are only viewer or commenter means the user lacks the editor role on that deck (ask the owner to share it). If `peitho publish` answers that you need to sign in, ask the user to run `peitho login --server <url>`: it opens a browser and cannot be done for them.
