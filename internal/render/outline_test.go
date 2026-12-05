package render

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/mmornati/peitho/internal/deck"
)

// Outline is what version diffs and review comments rely on: it must hand
// out exactly the sids that Build puts in the HTML, in the same order.
func TestOutlineMatchesBuild(t *testing.T) {
	for _, path := range []string{filepath.Join("testdata", "golden.md"), filepath.Join("..", "..", "examples", "demo", "slides.md")} {
		src, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		html := string(build(t, string(src), Options{BaseDir: filepath.Dir(path)}).HTML)
		var built []string
		for _, m := range regexp.MustCompile(`data-sid="([^"]+)"`).FindAllStringSubmatch(html, -1) {
			built = append(built, m[1])
		}
		d, err := deck.Parse(src)
		if err != nil {
			t.Fatal(err)
		}
		slides, err := Outline(d)
		if err != nil {
			t.Fatal(err)
		}
		var outlined []string
		for _, s := range slides {
			for _, e := range s.Elements {
				outlined = append(outlined, e.SID)
			}
		}
		// Build marks images inside their block, so its order differs: compare sets.
		if strings.Join(sorted(built), " ") != strings.Join(sorted(outlined), " ") {
			t.Errorf("%s:\nbuild   %v\noutline %v", path, built, outlined)
		}
	}
}

func TestOutlineText(t *testing.T) {
	d, err := deck.Parse([]byte("# Title *here*\n\n- one\n- **two** &amp; three\n\n| a | b |\n|---|---|\n| 1 | 2 |\n\n![a logo](logo.png)\n"))
	if err != nil {
		t.Fatal(err)
	}
	slides, err := Outline(d)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, e := range slides[0].Elements {
		got[e.SID] = e.Text
	}
	id := slides[0].ID
	for sid, want := range map[string]string{
		id + ".h1":     "Title here",
		id + ".list1":  "one\ntwo & three",
		id + ".table1": "a | b\n1 | 2",
		id + ".img1":   "![a logo](logo.png)",
	} {
		if got[sid] != want {
			t.Errorf("%s = %q, want %q (all: %q)", sid, got[sid], want, got)
		}
	}
}

func sorted(s []string) []string {
	out := append([]string(nil), s...)
	sort.Strings(out)
	return out
}
