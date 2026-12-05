package deck

import (
	"os"
	"strings"
	"testing"

	"github.com/mmornati/peitho/internal/theme"
)

func TestSlidevDeck(t *testing.T) {
	src, err := os.ReadFile("testdata/slidev.md")
	if err != nil {
		t.Fatal(err)
	}
	d, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	if !d.Slidev || d.Meta.Title != "Welcome to Slidev" || d.Meta.Theme != "seriph" {
		t.Fatalf("meta = %+v slidev=%v", d.Meta, d.Slidev)
	}
	var got []string
	for _, s := range d.Slides {
		got = append(got, s.ID+":"+s.Layout)
	}
	// The hidden slide is left out; layouts are mapped.
	if strings.Join(got, " ") != "welcome-to-slidev:default left:two-cols s-100:big-number code:image-right thanks:center" {
		t.Fatalf("slides = %v", got)
	}
	first := d.Slides[0]
	if first.Class != "text-center" || first.Notes != "The last comment block of each slide will be treated as slide notes." || strings.Contains(first.Body, "<!--") {
		t.Errorf("first slide = %+v", first)
	}
	if strings.Contains(d.Slides[1].Body, "layout:") || !strings.Contains(d.Slides[1].Body, "::right::") {
		t.Errorf("two-cols body = %q", d.Slides[1].Body)
	}
	code := d.Slides[3]
	if code.Directives["image"] != "public/photo.svg" || len(code.Compat) != 2 {
		t.Errorf("image slide = %+v", code)
	}
	if d.Slides[1].Line != 22 {
		t.Errorf("two-cols line = %d", d.Slides[1].Line)
	}
}

func TestSlidevTwoColsHeaderAndHeadLayout(t *testing.T) {
	d, err := Parse([]byte("---\nlayout: cover\nhighlighter: shiki\n---\n# Cover\n\n---\nlayout: two-cols-header\n---\n## Title\n\n::left::\nA\n\n::right::\nB\n"))
	if err != nil {
		t.Fatal(err)
	}
	if d.Slides[0].Layout != "cover" {
		t.Errorf("headmatter layout not applied: %q", d.Slides[0].Layout)
	}
	s := d.Slides[1]
	if s.Layout != "two-cols" || strings.Contains(s.Body, "::left::") || !strings.Contains(s.Body, "::right::") {
		t.Errorf("two-cols-header = %+v", s)
	}
}

// A Peitho deck is never read as a Slidev one: text that looks like
// frontmatter but uses other keys stays a slide, trailing comments stay
// comments.
func TestNativeDeckIsNotSlidev(t *testing.T) {
	src := "---\ntitle: Q3\ntheme: nyx\n---\n# A\n\nText\n\n<!-- just a comment -->\n---\nOwner: Ann\nStatus: draft\n---\n# C\n"
	d, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if d.Slidev || len(d.Slides) != 3 || d.Slides[0].Notes != "" || !strings.Contains(d.Slides[1].Body, "Owner: Ann") {
		t.Fatalf("deck = %+v", d)
	}
	if _, err := Parse([]byte("---\nformat: slidev\n---\n# A\n\n<!-- note -->\n")); err != nil {
		t.Fatal(err)
	} else if d2, _ := Parse([]byte("---\nformat: slidev\n---\n# A\n\n<!-- note -->\n")); !d2.Slidev || d2.Slides[0].Notes != "note" {
		t.Errorf("format: slidev = %+v", d2)
	}
}

func TestMarkdownRoundTrip(t *testing.T) {
	src, _ := os.ReadFile("testdata/slidev.md")
	d, _ := Parse(src)
	md, err := d.Markdown()
	if err != nil {
		t.Fatal(err)
	}
	back, err := Parse([]byte(md))
	if err != nil {
		t.Fatal(err)
	}
	if back.Slidev || back.Meta.Theme != "" || len(back.Slides) != len(d.Slides) {
		t.Fatalf("converted deck = %+v\n%s", back, md)
	}
	for i := range d.Slides {
		a, b := d.Slides[i], back.Slides[i]
		if a.ID != b.ID || a.Layout != b.Layout || a.Class != b.Class || a.Notes != b.Notes || a.Body != b.Body || a.Directives["image"] != b.Directives["image"] {
			t.Errorf("slide %d:\n%+v\n%+v", i, a, b)
		}
	}
}

func TestSlidevTheme(t *testing.T) {
	for ref, want := range map[string]bool{"seriph": true, "@slidev/theme-default": true, "./my-theme": false, "/abs": false, "themes/x": false, "": false} {
		if SlidevTheme(ref) != want {
			t.Errorf("SlidevTheme(%q) != %v", ref, want)
		}
	}
	infos, err := theme.Builtins()
	if err != nil {
		t.Fatal(err)
	}
	for _, i := range infos {
		if !builtinTheme(i.Name) {
			t.Errorf("builtinTheme misses %q", i.Name)
		}
	}
}
