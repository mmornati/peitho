// Package render turns a parsed deck into a single self-contained HTML file.
package render

import (
	"bytes"
	_ "embed"
	"encoding/base64"
	"fmt"
	"html/template"
	"mime"
	"path/filepath"
	"regexp"
	"strings"

	chromahtml "github.com/alecthomas/chroma/v2/formatters/html"
	"github.com/alecthomas/chroma/v2/styles"
	"github.com/yuin/goldmark"
	highlighting "github.com/yuin/goldmark-highlighting/v2"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	gmhtml "github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"

	"github.com/mmornati/peitho/internal/deck"
	"github.com/mmornati/peitho/internal/safepath"
	"github.com/mmornati/peitho/internal/theme"
)

//go:embed assets/base.css
var baseCSS string

//go:embed assets/runtime.js
var runtimeJS string

//go:embed assets/page.html.tmpl
var pageTemplate string

// Version is stamped in the generated HTML. It is set by the CLI.
var Version = "dev"

// Options controls a build.
type Options struct {
	// BaseDir is used to resolve relative image and theme paths.
	BaseDir string
	// Root, when set, confines image and theme paths to this folder.
	Root string
	// Theme overrides the theme chosen in the deck frontmatter.
	Theme string
	// AllowRemote keeps remote (http/https) images as links instead of failing lint.
	AllowRemote bool
}

// Warning is a non-fatal problem found while building.
type Warning struct {
	Slide   string
	Message string
}

func (w Warning) String() string {
	if w.Slide == "" {
		return w.Message
	}
	return fmt.Sprintf("slide %q: %s", w.Slide, w.Message)
}

// Result is the output of a build.
type Result struct {
	HTML     []byte
	Theme    string
	Warnings []Warning
}

type slideView struct {
	ID      string
	Index   int
	Number  int
	Title   string
	Classes string
	Layout  string
	Content template.HTML
	Notes   template.HTML
	Side    template.CSS
}

type pageView struct {
	Lang      string
	Title     string
	Author    string
	Theme     string
	Version   string
	CSS       template.CSS
	JS        template.JS
	Slides    []slideView
	Logo      template.URL
	Generator string
}

var rightMarker = regexp.MustCompile(`(?m)^::right::\s*$`)

// Build renders the deck to HTML.
func Build(d *deck.Deck, opts Options) (*Result, error) {
	themeRef := d.Meta.Theme
	if opts.Theme != "" {
		themeRef = opts.Theme
	}
	res := &Result{}
	th, err := theme.LoadIn(themeRef, opts.BaseDir, opts.Root)
	if err != nil && d.Slidev && opts.Theme == "" && deck.SlidevTheme(themeRef) {
		res.Warnings = append(res.Warnings, Warning{"", fmt.Sprintf("Slidev theme %q is not available in Peitho: using %q", themeRef, theme.Default)})
		th, err = theme.LoadIn("", opts.BaseDir, opts.Root)
	}
	if err != nil {
		return nil, err
	}
	res.Theme = th.Name
	for _, s := range d.Slides {
		for _, c := range s.Compat {
			res.Warnings = append(res.Warnings, Warning{s.ID, c})
		}
	}
	b := &builder{opts: opts, res: res}
	md := goldmark.New(
		goldmark.WithExtensions(
			extension.GFM,
			highlighting.NewHighlighting(
				highlighting.WithStyle(th.CodeStyle),
				highlighting.WithFormatOptions(chromahtml.WithClasses(true)),
			),
		),
		goldmark.WithParserOptions(parser.WithAttribute()),
		goldmark.WithRendererOptions(gmhtml.WithUnsafe()),
	)
	b.md = md

	known := map[string]bool{}
	for _, l := range theme.Layouts {
		known[l] = true
	}

	page := pageView{
		Lang:      orDefault(d.Meta.Lang, "en"),
		Title:     d.Meta.Title,
		Author:    d.Meta.Author,
		Theme:     th.Name,
		Version:   Version,
		Generator: "Peitho " + Version,
	}

	for _, s := range d.Slides {
		if !known[s.Layout] {
			res.Warnings = append(res.Warnings, Warning{s.ID, fmt.Sprintf("unknown layout %q, using \"default\"", s.Layout)})
			s.Layout = deck.DefaultLayout
		}
		v, err := b.slide(s)
		if err != nil {
			return nil, fmt.Errorf("slide %q: %w", s.ID, err)
		}
		page.Slides = append(page.Slides, v)
	}

	if d.Meta.Brand.Logo != "" {
		uri, err := b.inline(d.Meta.Brand.Logo, "")
		if err != nil {
			res.Warnings = append(res.Warnings, Warning{"", "brand logo: " + err.Error()})
		} else {
			page.Logo = template.URL(uri) //nolint:gosec // data URI or http(s) URL produced by inline()
		}
	}

	css, err := b.css(th, d.Meta.Brand)
	if err != nil {
		return nil, err
	}
	page.CSS = template.CSS(css)     //nolint:gosec // CSS comes from the theme and the deck author
	page.JS = template.JS(runtimeJS) //nolint:gosec // embedded runtime

	tpl, err := template.New("page").Parse(pageTemplate)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	if err := tpl.Execute(&out, page); err != nil {
		return nil, err
	}
	res.HTML = out.Bytes()
	return res, nil
}

type builder struct {
	opts Options
	res  *Result
	md   goldmark.Markdown
	// outline, when set, receives every element instead of images being inlined.
	outline func(Element)
}

func (b *builder) slide(s deck.Slide) (slideView, error) {
	v := slideView{
		ID:     s.ID,
		Index:  s.Index,
		Number: s.Index + 1,
		Layout: s.Layout,
		Title:  slideTitle(s),
	}
	classes := []string{"pt-slide", "layout-" + s.Layout}
	if s.Class != "" {
		classes = append(classes, strings.Fields(s.Class)...)
	}
	v.Classes = strings.Join(classes, " ")

	counter := newCounter(s.ID)
	var content strings.Builder
	parts := splitLayout(s)
	if parts.noRight {
		b.warn(s.ID, "two-cols layout without a '::right::' line: everything is in the left column")
	}
	if parts.twoCols {
		if strings.TrimSpace(parts.header) != "" {
			h, err := b.blocks(parts.header, s.ID, counter)
			if err != nil {
				return v, err
			}
			content.WriteString(`<div class="pt-header">` + h + `</div>`)
		}
		l, err := b.blocks(parts.left, s.ID, counter)
		if err != nil {
			return v, err
		}
		r, err := b.blocks(parts.right, s.ID, counter)
		if err != nil {
			return v, err
		}
		content.WriteString(`<div class="pt-col pt-left">` + l + `</div><div class="pt-col pt-right">` + r + `</div>`)
	} else {
		h, err := b.blocks(s.Body, s.ID, counter)
		if err != nil {
			return v, err
		}
		content.WriteString(h)
	}
	v.Content = template.HTML(content.String()) //nolint:gosec // rendered Markdown, raw HTML is allowed by design

	if img := s.Directives["image"]; img != "" {
		uri, err := b.inline(img, s.ID)
		if err != nil {
			b.warn(s.ID, "image: "+err.Error())
		} else {
			v.Side = template.CSS(fmt.Sprintf("background-image:url(%q)", uri)) //nolint:gosec // data URI or http(s) URL
		}
	} else if s.Layout == "image-right" {
		b.warn(s.ID, "image-right layout without an '<!-- image: path -->' directive")
	}

	if s.Notes != "" {
		var notes bytes.Buffer
		if err := b.md.Convert([]byte(s.Notes), &notes); err != nil {
			return v, err
		}
		v.Notes = template.HTML(notes.String()) //nolint:gosec // rendered Markdown
	}
	return v, nil
}

// layoutParts is a slide body cut the way its layout shows it.
type layoutParts struct {
	twoCols, noRight    bool
	header, left, right string
}

// splitLayout cuts a two-cols slide into its header and columns. Build and
// Outline both use it, so that they hand out the same sids.
func splitLayout(s deck.Slide) layoutParts {
	if s.Layout != "two-cols" {
		return layoutParts{}
	}
	parts := rightMarker.Split(s.Body, 2)
	p := layoutParts{twoCols: true, noRight: len(parts) != 2}
	if len(parts) == 2 {
		p.right = parts[1]
	}
	p.header, p.left = splitHeader(parts[0])
	return p
}

// splitHeader returns the leading headings of a column so that a two-cols
// slide can show its title across both columns.
func splitHeader(md string) (header, rest string) {
	lines := strings.Split(strings.TrimLeft(md, "\n"), "\n")
	i := 0
	for i < len(lines) && (strings.HasPrefix(lines[i], "#") || strings.TrimSpace(lines[i]) == "") {
		i++
	}
	return strings.Join(lines[:i], "\n"), strings.Join(lines[i:], "\n")
}

// blocks renders Markdown, wrapping each top-level block with a stable data-sid.
func (b *builder) blocks(md, slideID string, c *counter) (string, error) {
	src := []byte(md)
	doc := b.md.Parser().Parse(text.NewReader(src))

	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		if img, ok := n.(*ast.Image); ok {
			if b.outline != nil {
				sid := c.next("img")
				b.outline(Element{SID: sid, Kind: "img", Text: "![" + plainText(img, src) + "](" + string(img.Destination) + ")"})
				img.SetAttributeString("data-sid", []byte(sid))
				return ast.WalkContinue, nil
			}
			uri, err := b.inline(string(img.Destination), slideID)
			if err != nil {
				b.warn(slideID, err.Error())
			} else {
				img.Destination = []byte(uri)
			}
			img.SetAttributeString("data-sid", []byte(c.next("img")))
		}
		return ast.WalkContinue, nil
	})
	var out strings.Builder
	for n := doc.FirstChild(); n != nil; n = n.NextSibling() {
		sid := c.forBlock(n, src)
		var buf bytes.Buffer
		if err := b.md.Renderer().Render(&buf, src, n); err != nil {
			return "", err
		}
		if b.outline != nil {
			b.outline(Element{SID: sid, Kind: kindOf(n), Text: htmlText(buf.String())})
		}
		fmt.Fprintf(&out, `<div class="pt-b pt-%s" data-sid="%s">%s</div>`, kindOf(n), template.HTMLEscapeString(sid), buf.String())
	}
	return out.String(), nil
}

func (b *builder) warn(slide, msg string) {
	b.res.Warnings = append(b.res.Warnings, Warning{slide, msg})
}

// inline turns a local file into a data URI. Remote URLs are kept as they are.
func (b *builder) inline(ref, slide string) (string, error) {
	switch {
	case strings.HasPrefix(ref, "data:"):
		return ref, nil
	case strings.HasPrefix(ref, "http://"), strings.HasPrefix(ref, "https://"):
		if !b.opts.AllowRemote {
			b.warn(slide, fmt.Sprintf("remote image %s is not inlined: the HTML file will need network access", ref))
		}
		return ref, nil
	}
	p, err := safepath.Resolve(b.opts.Root, b.opts.BaseDir, ref)
	if err != nil {
		return ref, fmt.Errorf("cannot inline %s: %w", ref, err)
	}
	data, err := safepath.ReadFile(b.opts.Root, p)
	if err != nil {
		return ref, fmt.Errorf("cannot inline %s: %w", ref, err)
	}
	typ := mime.TypeByExtension(strings.ToLower(filepath.Ext(p)))
	if typ == "" {
		typ = "application/octet-stream"
	}
	if i := strings.Index(typ, ";"); i >= 0 {
		typ = typ[:i]
	}
	return "data:" + typ + ";base64," + base64.StdEncoding.EncodeToString(data), nil
}

func (b *builder) css(th *theme.Theme, brand deck.Brand) (string, error) {
	var css strings.Builder
	css.WriteString(theme.CSSVariables(th.Tokens))
	css.WriteString(baseCSS)
	css.WriteString("\n/* theme: " + th.Name + " */\n")
	css.WriteString(th.CSS)

	overrides := map[string]string{}
	if brand.Primary != "" {
		overrides["pt-color-primary"] = brand.Primary
	}
	if brand.Accent != "" {
		overrides["pt-color-accent"] = brand.Accent
	}
	if brand.Font != "" {
		overrides["pt-font-heading"] = fmt.Sprintf("%q, %s", brand.Font, th.Tokens["pt-font-heading"])
		overrides["pt-font-body"] = fmt.Sprintf("%q, %s", brand.Font, th.Tokens["pt-font-body"])
	}
	for k, v := range overrides {
		if strings.ContainsAny(v, ";{}<") {
			return "", fmt.Errorf("brand value for %s contains forbidden characters", k)
		}
	}
	if len(overrides) > 0 {
		css.WriteString("\n/* brand overrides */\n")
		css.WriteString(theme.CSSVariables(overrides))
	}

	style := styles.Get(th.CodeStyle)
	formatter := chromahtml.New(chromahtml.WithClasses(true))
	var code bytes.Buffer
	if err := formatter.WriteCSS(&code, style); err != nil {
		return "", err
	}
	css.WriteString("\n/* code: " + th.CodeStyle + " */\n")
	// Keep the theme's code background instead of chroma's.
	css.WriteString(strings.ReplaceAll(code.String(), "/* Background */ .bg {", "/* Background */ .bg-unused {"))
	css.WriteString("\n.pt-slide pre.chroma { background: var(--pt-color-code-bg); }\n")
	return css.String(), nil
}

func slideTitle(s deck.Slide) string {
	for _, l := range strings.Split(s.Body, "\n") {
		t := strings.TrimSpace(l)
		if strings.HasPrefix(t, "#") {
			t = strings.TrimSpace(strings.TrimLeft(t, "#"))
			if i := strings.Index(t, "{#"); i > 0 {
				t = strings.TrimSpace(t[:i])
			}
			return t
		}
	}
	return fmt.Sprintf("Slide %d", s.Index+1)
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}
