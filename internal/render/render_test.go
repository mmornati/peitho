package render

import (
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/mmornati/peitho/internal/deck"
)

var update = flag.Bool("update", false, "update golden files")

func build(t *testing.T, src string, opts Options) *Result {
	t.Helper()
	d, err := deck.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	if opts.BaseDir == "" {
		opts.BaseDir = "testdata"
	}
	res, err := Build(d, opts)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestGolden(t *testing.T) {
	Version = "test"
	src, err := os.ReadFile(filepath.Join("testdata", "golden.md"))
	if err != nil {
		t.Fatal(err)
	}
	res := build(t, string(src), Options{})
	golden := filepath.Join("testdata", "golden.html")
	if *update {
		if err := os.WriteFile(golden, res.HTML, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (run go test ./internal/render -update)", err)
	}
	if string(want) != string(res.HTML) {
		t.Errorf("output differs from %s; run go test ./internal/render -update and review the diff", golden)
	}
	if len(res.Warnings) != 0 {
		t.Errorf("unexpected warnings: %v", res.Warnings)
	}
}

func TestSingleFileHasNoExternalResources(t *testing.T) {
	src, _ := os.ReadFile(filepath.Join("testdata", "golden.md"))
	html := string(build(t, string(src), Options{}).HTML)
	for _, bad := range []string{`<link `, `<script src`, `src="./`, `url("./`, `src="http`} {
		if strings.Contains(html, bad) {
			t.Errorf("output references an external resource: %s", bad)
		}
	}
	if !strings.Contains(html, "data:image/svg+xml;base64,") {
		t.Error("image not inlined")
	}
}

func TestSidsAreUniqueAndPredictable(t *testing.T) {
	src, _ := os.ReadFile(filepath.Join("testdata", "golden.md"))
	html := string(build(t, string(src), Options{}).HTML)
	re := regexp.MustCompile(`data-sid="([^"]+)"`)
	seen := map[string]bool{}
	for _, m := range re.FindAllStringSubmatch(html, -1) {
		if seen[m[1]] {
			t.Errorf("duplicate sid %s", m[1])
		}
		seen[m[1]] = true
	}
	for _, want := range []string{"hello.hello", "hello.p1", "liste.h1", "liste.list1", "liste.img1", "liste.table1", "colonnes.code1", "slide-5.quote1"} {
		if !seen[want] {
			t.Errorf("missing sid %s (have %v)", want, keys(seen))
		}
	}
}

func TestSidsStableWhenTextChanges(t *testing.T) {
	a := string(build(t, "# T\n\nold\n\n- x\n", Options{}).HTML)
	b := string(build(t, "# T\n\nnew, much longer text\n\n- y\n- z\n", Options{}).HTML)
	re := regexp.MustCompile(`data-sid="([^"]+)"`)
	sa, sb := re.FindAllString(a, -1), re.FindAllString(b, -1)
	if strings.Join(sa, ",") != strings.Join(sb, ",") {
		t.Errorf("sids changed: %v vs %v", sa, sb)
	}
}

func TestThemeOverrideAndBrand(t *testing.T) {
	res := build(t, "---\ntheme: agora\nbrand:\n  primary: \"#abcdef\"\n  font: Lato\n---\n# T\n", Options{Theme: "nyx"})
	html := string(res.HTML)
	if res.Theme != "nyx" || !strings.Contains(html, `data-theme="nyx"`) {
		t.Errorf("theme override not applied: %s", res.Theme)
	}
	if !strings.Contains(html, "--pt-color-primary: #abcdef;") {
		t.Error("brand primary not applied")
	}
	if !strings.Contains(html, `--pt-font-body: "Lato", `) {
		t.Error("brand font not applied")
	}
}

func TestBrandRejectsCSSInjection(t *testing.T) {
	d, _ := deck.Parse([]byte("---\nbrand:\n  primary: \"red; } body { display:none\"\n---\n# T\n"))
	if _, err := Build(d, Options{BaseDir: "testdata"}); err == nil {
		t.Fatal("expected an error for a brand value with CSS syntax")
	}
}

func TestWarnings(t *testing.T) {
	res := build(t, "<!-- layout: nope -->\n# A\n\n![x](./missing.png)\n\n![r](https://example.com/a.png)\n---\n<!-- layout: two-cols -->\n# B\n---\n<!-- layout: image-right -->\n# C\n", Options{})
	all := ""
	for _, w := range res.Warnings {
		all += w.String() + "\n"
	}
	for _, want := range []string{"unknown layout", "cannot inline ./missing.png", "remote image", "::right::", "image-right layout without"} {
		if !strings.Contains(all, want) {
			t.Errorf("missing warning %q in:\n%s", want, all)
		}
	}
	if !strings.Contains(string(res.HTML), "layout-default") {
		t.Error("unknown layout should fall back to default")
	}
}

func TestRemoteAllowedHasNoWarning(t *testing.T) {
	res := build(t, "# A\n\n![r](https://example.com/a.png)\n", Options{AllowRemote: true})
	if len(res.Warnings) != 0 {
		t.Errorf("unexpected warnings: %v", res.Warnings)
	}
}

func TestNotesRenderedHidden(t *testing.T) {
	html := string(build(t, "# A\n<!-- notes: **secret** -->\n", Options{}).HTML)
	if !strings.Contains(html, `<aside class="pt-notes"><p><strong>secret</strong></p>`) {
		t.Error("notes not rendered")
	}
}

func TestEscaping(t *testing.T) {
	html := string(build(t, "---\ntitle: \"<script>alert(1)</script>\"\n---\n# A\n", Options{}).HTML)
	if strings.Contains(html, "<title><script>") {
		t.Error("title is not escaped")
	}
}

func TestUnknownTheme(t *testing.T) {
	d, _ := deck.Parse([]byte("---\ntheme: nope\n---\n# A\n"))
	if _, err := Build(d, Options{BaseDir: t.TempDir()}); err == nil {
		t.Fatal("expected an error")
	}
}

func keys(m map[string]bool) []string {
	out := []string{}
	for k := range m {
		out = append(out, k)
	}
	return out
}
