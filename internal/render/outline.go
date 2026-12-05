package render

import (
	"html"
	"regexp"
	"strings"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	gmhtml "github.com/yuin/goldmark/renderer/html"

	"github.com/mmornati/peitho/internal/deck"
)

// Element is one block of a rendered slide, as a reviewer sees it.
type Element struct {
	// SID is the element's data-sid ("<slide-id>.<kind><n>").
	SID string `json:"sid"`
	// Kind is the block kind: h, p, list, quote, code, table, img...
	Kind string `json:"kind"`
	// Text is the visible text of the block. Images read "![alt](path)".
	Text string `json:"text"`
}

// SlideOutline is the content of one slide, element by element.
type SlideOutline struct {
	ID       string    `json:"id"`
	Index    int       `json:"index"`
	Title    string    `json:"title"`
	Layout   string    `json:"layout"`
	Notes    string    `json:"notes,omitempty"`
	Elements []Element `json:"elements"`
}

// Outline lists the elements of every slide with the sids Build gives them,
// without loading the theme or reading any image. It is what version diffs
// compare.
func Outline(d *deck.Deck) ([]SlideOutline, error) {
	var current *SlideOutline
	b := &builder{
		res: &Result{},
		md: goldmark.New(
			goldmark.WithExtensions(extension.GFM),
			goldmark.WithParserOptions(parser.WithAttribute()),
			goldmark.WithRendererOptions(gmhtml.WithUnsafe()),
		),
	}
	b.outline = func(e Element) { current.Elements = append(current.Elements, e) }
	out := make([]SlideOutline, 0, len(d.Slides))
	for _, s := range d.Slides {
		o := SlideOutline{ID: s.ID, Index: s.Index, Title: slideTitle(s), Layout: s.Layout, Notes: strings.TrimSpace(s.Notes), Elements: []Element{}}
		current = &o
		c := newCounter(s.ID)
		parts := splitLayout(s)
		bodies := []string{s.Body}
		if parts.twoCols {
			bodies = []string{parts.header, parts.left, parts.right}
		}
		for i, md := range bodies {
			if parts.twoCols && i == 0 && strings.TrimSpace(md) == "" {
				continue // Build skips an empty header too
			}
			if _, err := b.blocks(md, s.ID, c); err != nil {
				return nil, err
			}
		}
		out = append(out, o)
	}
	return out, nil
}

var (
	breakTags = regexp.MustCompile(`(?i)<br\s*/?>|</(li|p|tr|h[1-6]|blockquote|pre|div)>`)
	cellTags  = regexp.MustCompile(`(?i)</t[dh]>`)
	anyTag    = regexp.MustCompile(`<[^>]*>`)
	spaces    = regexp.MustCompile(`[ \t\r\f\v]+`)
)

// htmlText turns the HTML of one block into its visible text, one line per
// list item, paragraph or table row.
func htmlText(h string) string {
	if !strings.Contains(h, "<pre") {
		// Line breaks in the HTML source are not visible, except in code.
		h = strings.ReplaceAll(h, "\n", " ")
	}
	h = breakTags.ReplaceAllString(h, "\n")
	h = cellTags.ReplaceAllString(h, " | ")
	h = html.UnescapeString(anyTag.ReplaceAllString(h, ""))
	lines := strings.Split(h, "\n")
	out := lines[:0]
	for _, l := range lines {
		l = strings.TrimSpace(spaces.ReplaceAllString(l, " "))
		l = strings.TrimSuffix(l, " |")
		if l != "" {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// plainText is the text inside an inline node, such as an image's alt text.
func plainText(n ast.Node, src []byte) string {
	var b strings.Builder
	_ = ast.Walk(n, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch t := c.(type) {
		case *ast.Text:
			b.Write(t.Segment.Value(src))
		case *ast.String:
			b.Write(t.Value)
		}
		return ast.WalkContinue, nil
	})
	return b.String()
}
