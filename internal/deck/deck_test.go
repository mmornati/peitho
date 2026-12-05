package deck

import (
	"strings"
	"testing"
)

func TestParseFrontmatterAndSlides(t *testing.T) {
	src := `---
title: My talk
theme: nyx
brand:
  primary: "#ff0000"
---

# First

Hello

---

<!-- layout: two-cols -->
<!-- id: second -->
## Second slide

left
::right::
right
`
	d, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if d.Meta.Title != "My talk" || d.Meta.Theme != "nyx" || d.Meta.Brand.Primary != "#ff0000" {
		t.Fatalf("unexpected meta: %+v", d.Meta)
	}
	if len(d.Slides) != 2 {
		t.Fatalf("want 2 slides, got %d", len(d.Slides))
	}
	if d.Slides[0].ID != "first" || d.Slides[0].Layout != DefaultLayout {
		t.Errorf("slide 1: %+v", d.Slides[0])
	}
	s := d.Slides[1]
	if s.ID != "second" || s.Layout != "two-cols" || strings.Contains(s.Body, "<!--") {
		t.Errorf("slide 2: %+v", s)
	}
	if d.Slides[0].Line != 8 {
		t.Errorf("slide 1 line = %d, want 8", d.Slides[0].Line)
	}
}

func TestNoFrontmatterTitleFromFirstHeading(t *testing.T) {
	d, err := Parse([]byte("# Deck title\n\ntext\n"))
	if err != nil {
		t.Fatal(err)
	}
	if d.Meta.Title != "Deck title" {
		t.Errorf("title = %q", d.Meta.Title)
	}
}

func TestSeparatorInsideCodeFenceIsIgnored(t *testing.T) {
	src := "# A\n\n```yaml\n---\nkey: value\n---\n```\n\n---\n\n# B\n"
	d, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Slides) != 2 {
		t.Fatalf("want 2 slides, got %d", len(d.Slides))
	}
	if !strings.Contains(d.Slides[0].Body, "key: value") {
		t.Errorf("code block lost: %q", d.Slides[0].Body)
	}
}

func TestTildeFenceAndLongerFence(t *testing.T) {
	src := "# A\n\n~~~~\n---\n~~~\n---\n~~~~\n\n---\n# B\n"
	d, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Slides) != 2 {
		t.Fatalf("want 2 slides, got %d: %#v", len(d.Slides), d.Slides)
	}
}

func TestNotesAreExtracted(t *testing.T) {
	src := "# A\n\nvisible\n\n<!-- notes:\nsay **hello**\n-->\n"
	d, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	s := d.Slides[0]
	if s.Notes != "say **hello**" {
		t.Errorf("notes = %q", s.Notes)
	}
	if strings.Contains(s.Body, "hello") {
		t.Errorf("notes left in body: %q", s.Body)
	}
}

func TestDuplicateDerivedIDsAreUnique(t *testing.T) {
	src := "# Same\n---\n# Same\n---\n# Same\n---\nno heading\n"
	d, err := Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"same", "same-2", "same-3", "slide-4"}
	for i, w := range want {
		if d.Slides[i].ID != w {
			t.Errorf("slide %d id = %q, want %q", i, d.Slides[i].ID, w)
		}
	}
}

func TestIDsAreStableWhenContentChanges(t *testing.T) {
	a, _ := Parse([]byte("<!-- id: intro -->\n# Hello\n\nold text\n---\n# Next\n"))
	b, _ := Parse([]byte("<!-- id: intro -->\n# Hello again\n\nnew text, longer\n---\n# Next\n"))
	if a.Slides[0].ID != b.Slides[0].ID || a.Slides[1].ID != b.Slides[1].ID {
		t.Errorf("ids changed: %s/%s vs %s/%s", a.Slides[0].ID, a.Slides[1].ID, b.Slides[0].ID, b.Slides[1].ID)
	}
}

func TestInvalidSlideID(t *testing.T) {
	if _, err := Parse([]byte("<!-- id: 1 bad -->\n# A\n")); err == nil {
		t.Fatal("expected an error for an invalid id")
	}
}

func TestErrors(t *testing.T) {
	cases := map[string]string{
		"empty":           "",
		"only separators": "---\n---\n",
		"unclosed":        "---\ntitle: x\n# A\n",
		"bad yaml":        "---\ntitle: [\n---\n# A\n",
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse([]byte(src)); err == nil {
				t.Fatalf("expected an error for %q", src)
			}
		})
	}
}

func TestCRLF(t *testing.T) {
	d, err := Parse([]byte("---\r\ntitle: T\r\n---\r\n# A\r\n---\r\n# B\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	if d.Meta.Title != "T" || len(d.Slides) != 2 {
		t.Fatalf("got %+v", d)
	}
}

func TestSlugify(t *testing.T) {
	cases := map[string]string{
		"Hello World!":          "hello-world",
		"Pourquoi Peitho ?":     "pourquoi-peitho",
		"Élégance & Clarté":     "elegance-clarte",
		"1 file":                "s-1-file",
		"   ":                   "",
		strings.Repeat("a", 60): strings.Repeat("a", 48),
	}
	for in, want := range cases {
		if got := Slugify(in); got != want {
			t.Errorf("Slugify(%q) = %q, want %q", in, got, want)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add("# A\n---\n# B\n")
	f.Add("---\ntitle: x\n---\n<!-- layout: cover -->\n# A\n<!-- notes: n -->\n")
	f.Add("```\n---\n```\n")
	f.Add("---\ntheme: seriph\nmdc: true\n---\n# A\n<!-- n -->\n---\nlayout: two-cols-header\nhide: false\n---\n# B\n::left::\nx\n::right::\ny\n")
	f.Fuzz(func(t *testing.T, src string) {
		d, err := Parse([]byte(src))
		if err != nil {
			return
		}
		seen := map[string]bool{}
		for _, s := range d.Slides {
			if s.ID == "" {
				t.Fatalf("empty slide id for %q", src)
			}
			if seen[s.ID] && s.Directives["id"] == "" {
				t.Fatalf("duplicate derived id %q for %q", s.ID, src)
			}
			seen[s.ID] = true
		}
	})
}
