package render

import (
	"fmt"

	"github.com/yuin/goldmark/ast"
	east "github.com/yuin/goldmark/extension/ast"
)

// counter hands out stable element ids ("sids") inside one slide.
//
// A sid is "<slide-id>.<kind><n>", for example "intro.h1" or "intro.p2":
// the n-th element of that kind in the slide. Headings with an explicit
// {#name} attribute use "<slide-id>.<name>" instead. Because the counters are
// per kind, editing a paragraph's text or adding an image does not change the
// sid of the slide's headings or lists, which keeps review comments anchored
// across regenerations.
type counter struct {
	slide string
	n     map[string]int
}

func newCounter(slide string) *counter {
	return &counter{slide: slide, n: map[string]int{}}
}

func (c *counter) next(kind string) string {
	c.n[kind]++
	return fmt.Sprintf("%s.%s%d", c.slide, kind, c.n[kind])
}

func (c *counter) forBlock(n ast.Node, _ []byte) string {
	if h, ok := n.(*ast.Heading); ok {
		if v, ok := h.AttributeString("id"); ok {
			if b, ok := v.([]byte); ok && len(b) > 0 {
				return c.slide + "." + string(b)
			}
		}
	}
	return c.next(kindOf(n))
}

func kindOf(n ast.Node) string {
	switch n.(type) {
	case *ast.Heading:
		return "h"
	case *ast.Paragraph, *ast.TextBlock:
		return "p"
	case *ast.List:
		return "list"
	case *ast.Blockquote:
		return "quote"
	case *ast.FencedCodeBlock, *ast.CodeBlock:
		return "code"
	case *ast.ThematicBreak:
		return "hr"
	case *ast.HTMLBlock:
		return "html"
	case *east.Table:
		return "table"
	default:
		return "block"
	}
}
