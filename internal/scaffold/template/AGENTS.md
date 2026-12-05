# Working on this Peitho deck

This folder is a [Peitho](https://github.com/mmornati/peitho) deck. The source is `slides.md`; the output is a single HTML file.

- Build: `peitho build slides.md -o dist/index.html`
- Check before you finish: `peitho lint slides.md` must report no errors.
- Slides are separated by a line containing only `---`.
- Choose a layout with `<!-- layout: NAME -->` at the top of a slide: default, cover, section, two-cols (split with a `::right::` line), image-right (`<!-- image: path -->`), quote, big-number, center.
- Give important slides a stable id with `<!-- id: my-slide -->` so review comments stay attached.
- Speaker notes go in `<!-- notes: ... -->`.
- Never hard-code colors or fonts in the slides: change `theme:` or `brand:` in the frontmatter instead.
- Keep slides short (under 120 words). Split dense slides.
