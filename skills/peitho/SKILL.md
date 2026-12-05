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

## Rules

- Give every slide an explicit `<!-- id: ... -->` when you create it, and never change existing ids: review comments are attached to them.
- Never write colors, fonts or `<style>` in slides. To change the look, change `theme` or `brand`.
- One idea per slide, under 120 words. Prefer a list of 3 to 5 short items.
- Use local images (`./assets/...`) so the HTML works offline.
- When the user points at an element id such as `results.p2`, it means the second paragraph of the slide with id `results`.
