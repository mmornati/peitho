package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func run(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := Run(args, &out, &errb, "test")
	return code, out.String(), errb.String()
}

func TestNewBuildLintInspect(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "deck")
	if code, _, stderr := run("new", dir, "--theme", "fresco"); code != 0 {
		t.Fatalf("new failed: %s", stderr)
	}
	deckPath := filepath.Join(dir, "slides.md")
	src, err := os.ReadFile(deckPath)
	if err != nil || !strings.Contains(string(src), "theme: fresco") {
		t.Fatalf("theme not written in the starter deck: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "AGENTS.md")); err != nil {
		t.Errorf("AGENTS.md missing: %v", err)
	}

	if code, out, stderr := run("lint", deckPath); code != 0 || !strings.Contains(out, "no issues") {
		t.Fatalf("lint: code=%d out=%s err=%s", code, out, stderr)
	}

	out := filepath.Join(t.TempDir(), "out.html")
	code, stdout, stderr := run("build", deckPath, "-o", out)
	if code != 0 {
		t.Fatalf("build failed: %s", stderr)
	}
	if !strings.Contains(stdout, "theme fresco") {
		t.Errorf("unexpected output: %s", stdout)
	}
	html, err := os.ReadFile(out)
	if err != nil || !bytes.Contains(html, []byte(`data-peitho-version="test"`)) {
		t.Fatalf("bad output: %v", err)
	}

	code, stdout, _ = run("inspect", deckPath)
	if code != 0 {
		t.Fatal("inspect failed")
	}
	var info struct {
		Slides []struct {
			ID     string `json:"id"`
			Layout string `json:"layout"`
		} `json:"slides"`
	}
	if err := json.Unmarshal([]byte(stdout), &info); err != nil || len(info.Slides) == 0 || info.Slides[0].ID != "cover" {
		t.Fatalf("inspect output: %v %s", err, stdout)
	}

	if code, _, _ := run("new", dir); code == 0 {
		t.Error("new over an existing deck should fail")
	}
}

func TestBuildDefaultOutputAndThemeFlag(t *testing.T) {
	dir := t.TempDir()
	deckPath := filepath.Join(dir, "talk.md")
	if err := os.WriteFile(deckPath, []byte("# Hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := run("build", "--theme", "nyx", deckPath); code != 0 {
		t.Fatalf("build failed: %s", stderr)
	}
	html, err := os.ReadFile(filepath.Join(dir, "dist", "index.html"))
	if err != nil || !bytes.Contains(html, []byte(`data-theme="nyx"`)) {
		t.Fatalf("default output missing or wrong theme: %v", err)
	}
}

func TestBuildFailsOnLintErrors(t *testing.T) {
	dir := t.TempDir()
	deckPath := filepath.Join(dir, "d.md")
	_ = os.WriteFile(deckPath, []byte("# A\n![x](./missing.png)\n"), 0o644)
	if code, _, stderr := run("build", deckPath); code != 1 || !strings.Contains(stderr, "missing-image") {
		t.Fatalf("want lint failure, got code=%d stderr=%s", code, stderr)
	}
	if code, _, stderr := run("build", deckPath, "--no-lint"); code != 0 || !strings.Contains(stderr, "warning") {
		t.Fatalf("--no-lint should build with a warning: code=%d %s", code, stderr)
	}
}

func TestStrict(t *testing.T) {
	dir := t.TempDir()
	deckPath := filepath.Join(dir, "d.md")
	_ = os.WriteFile(deckPath, []byte("# A\n![x](https://example.com/x.png)\n"), 0o644)
	if code, _, _ := run("build", deckPath); code != 0 {
		t.Fatal("warnings alone should not fail the build")
	}
	if code, _, _ := run("build", deckPath, "--strict"); code != 1 {
		t.Fatal("--strict should fail on warnings")
	}
}

func TestLintJSON(t *testing.T) {
	dir := t.TempDir()
	deckPath := filepath.Join(dir, "d.md")
	_ = os.WriteFile(deckPath, []byte("<!-- layout: nope -->\n# A\n"), 0o644)
	code, out, _ := run("lint", "--json", deckPath)
	if code != 1 {
		t.Fatalf("want exit 1, got %d", code)
	}
	var issues []map[string]any
	if err := json.Unmarshal([]byte(out), &issues); err != nil || len(issues) != 1 || issues[0]["rule"] != "layout" {
		t.Fatalf("bad JSON: %v %s", err, out)
	}
}

func TestThemes(t *testing.T) {
	code, out, _ := run("themes")
	if code != 0 {
		t.Fatal("themes failed")
	}
	for _, name := range []string{"agora", "nyx", "fresco"} {
		if !strings.Contains(out, name) {
			t.Errorf("theme %s not listed", name)
		}
	}

	dir := t.TempDir()
	deckPath := filepath.Join(dir, "d.md")
	_ = os.WriteFile(deckPath, []byte("# A\n"), 0o644)
	outDir := filepath.Join(dir, "preview")
	if code, _, stderr := run("themes", "preview", deckPath, "-o", outDir); code != 0 {
		t.Fatalf("preview failed: %s", stderr)
	}
	for _, f := range []string{"index.html", "agora.html", "nyx.html", "fresco.html"} {
		if _, err := os.Stat(filepath.Join(outDir, f)); err != nil {
			t.Errorf("missing %s", f)
		}
	}
}

func TestUsageErrors(t *testing.T) {
	for _, args := range [][]string{{}, {"nope"}, {"build"}, {"build", "a.md", "b.md"}, {"lint"}, {"new"}, {"themes", "nope"}, {"build", "--bogus", "a.md"}} {
		if code, _, _ := run(args...); code != 2 {
			t.Errorf("%v: want exit 2, got %d", args, code)
		}
	}
	if code, _, _ := run("build", "does-not-exist.md"); code != 1 {
		t.Errorf("missing file: want exit 1, got %d", code)
	}
	if code, out, _ := run("version"); code != 0 || !strings.Contains(out, "test") {
		t.Errorf("version: %d %s", code, out)
	}
	if code, _, _ := run("new", t.TempDir(), "--theme", "nope"); code != 1 {
		t.Errorf("unknown theme: want exit 1, got %d", code)
	}
}
