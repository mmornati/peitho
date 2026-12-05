package lint

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mmornati/peitho/internal/deck"
)

func check(t *testing.T, src string) []Issue {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "ok.png"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	d, err := deck.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	return Check(d, dir)
}

func rules(issues []Issue) string {
	var r []string
	for _, i := range issues {
		r = append(r, i.Rule)
	}
	return strings.Join(r, ",")
}

func TestCleanDeck(t *testing.T) {
	issues := check(t, "# A\n\n![ok](./ok.png)\n---\n<!-- layout: image-right -->\n<!-- image: ./ok.png -->\n# B\n")
	if len(issues) != 0 {
		t.Fatalf("unexpected issues: %v", issues)
	}
}

func TestRules(t *testing.T) {
	cases := []struct {
		name, src, rule string
		sev             Severity
	}{
		{"unknown layout", "<!-- layout: nope -->\n# A\n", "layout", Error},
		{"image-right without image", "<!-- layout: image-right -->\n# A\n", "layout", Warning},
		{"missing image", "# A\n![x](./nope.png)\n", "missing-image", Error},
		{"missing directive image", "<!-- layout: image-right -->\n<!-- image: ./nope.png -->\n# A\n", "missing-image", Error},
		{"remote image", "# A\n![x](https://example.com/x.png)\n", "remote-image", Warning},
		{"raw img", "# A\n<img src=\"./ok.png\">\n", "raw-img", Warning},
		{"inline color", "# A\n<span style=\"color: #ff0000\">x</span>\n", "hardcoded-style", Warning},
		{"inline font", "# A\n<p style='font-family: Comic Sans'>x</p>\n", "hardcoded-style", Warning},
		{"style tag", "# A\n<style>h1{color:red}</style>\n", "hardcoded-style", Warning},
		{"too dense", "# A\n" + strings.Repeat("word ", MaxWords+1), "too-dense", Warning},
		{"duplicate id", "<!-- id: a -->\n# A\n---\n<!-- id: a -->\n# B\n", "duplicate-id", Error},
		{"unknown theme", "---\ntheme: nope\n---\n# A\n", "theme", Error},
		{"empty slide", "<!-- layout: center -->\n", "empty", Warning},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			issues := check(t, c.src)
			found := false
			for _, i := range issues {
				if i.Rule == c.rule && i.Severity == c.sev {
					found = true
				}
			}
			if !found {
				t.Fatalf("want %s/%s, got %s", c.rule, c.sev, rules(issues))
			}
		})
	}
}

func TestCodeBlocksAreNotLinted(t *testing.T) {
	issues := check(t, "# A\n\n```html\n<span style=\"color:#f00\">x</span>\n```\n")
	if len(issues) != 0 {
		t.Fatalf("code blocks should be ignored, got %v", issues)
	}
}

func TestHasErrors(t *testing.T) {
	if HasErrors([]Issue{{Severity: Warning}}) {
		t.Error("warnings are not errors")
	}
	if !HasErrors([]Issue{{Severity: Warning}, {Severity: Error}}) {
		t.Error("error not detected")
	}
}
