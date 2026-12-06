package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mmornati/peitho/internal/mcpserver"
	"github.com/mmornati/peitho/internal/review"
	"github.com/mmornati/peitho/internal/server"
	"github.com/mmornati/peitho/internal/store"
)

func testServer(t *testing.T) (*httptest.Server, *store.Store) {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	svc := &review.Service{Store: st}
	srv := server.New(svc, slog.New(slog.NewTextHandler(io.Discard, nil)), mcpserver.New(svc, "http://x", "test", nil).Handler(false), nil)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, st
}

func TestPublishAndPull(t *testing.T) {
	ts, st := testServer(t)
	t.Setenv("PEITHO_SERVER", "")
	dir := filepath.Join(t.TempDir(), "talk")
	if code, _, stderr := run("new", dir); code != 0 {
		t.Fatal(stderr)
	}
	deckPath := filepath.Join(dir, "slides.md")
	// Build output must not be published.
	if code, _, stderr := run("build", deckPath); code != 0 {
		t.Fatal(stderr)
	}

	code, out, stderr := run("publish", deckPath, "--server", ts.URL, "-m", "v1", "--author", "marco")
	if code != 0 || !strings.Contains(out, "published deck 1 version 1") {
		t.Fatalf("publish: %d %s %s", code, out, stderr)
	}
	var l link
	b, _ := os.ReadFile(filepath.Join(dir, linkFile))
	if err := json.Unmarshal(b, &l); err != nil || l.Deck != 1 || l.Server != ts.URL {
		t.Fatalf("link file: %s", b)
	}
	files, _, err := st.SourceFiles(1, 1)
	if err != nil {
		t.Fatal(err)
	}
	for name := range files {
		if strings.HasPrefix(name, "dist/") || strings.HasPrefix(name, ".") {
			t.Errorf("published %s", name)
		}
	}
	if _, ok := files["assets/diagram.svg"]; !ok {
		t.Error("assets not published")
	}

	// The link file is reused: same deck, next version, without --server.
	code, out, _ = run("publish", deckPath)
	if code != 0 || !strings.Contains(out, "published deck 1 version 2") {
		t.Fatalf("republish: %s", out)
	}
	code, out, _ = run("publish", deckPath, "--new")
	if code != 0 || !strings.Contains(out, "published deck 2 version 1") {
		t.Fatalf("publish --new: %s", out)
	}

	pulled := filepath.Join(t.TempDir(), "copy")
	code, out, stderr = run("pull", "1", "--server", ts.URL, "-o", pulled)
	if code != 0 || !strings.Contains(out, "pulled deck 1") {
		t.Fatalf("pull: %s %s", out, stderr)
	}
	if _, err := os.Stat(filepath.Join(pulled, "slides.md")); err != nil {
		t.Fatal(err)
	}
	if l := readLink(pulled); l.Deck != 1 {
		t.Fatalf("pulled link: %+v", l)
	}
}

func TestPublishErrors(t *testing.T) {
	ts, _ := testServer(t)
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.md")
	_ = os.WriteFile(bad, []byte("<!-- layout: nope -->\n# A\n"), 0o644)
	if code, _, stderr := run("publish", bad, "--server", ts.URL); code != 1 || !strings.Contains(stderr, "lint") {
		t.Fatalf("lint error not reported: %d %s", code, stderr)
	}
	good := filepath.Join(dir, "good.md")
	_ = os.WriteFile(good, []byte("# A\n"), 0o644)
	if code, _, stderr := run("publish", good, "--server", "http://127.0.0.1:1"); code != 1 || !strings.Contains(stderr, "peitho serve") {
		t.Fatalf("unreachable server: %d %s", code, stderr)
	}
	if code, _, _ := run("publish", good, "--server", ts.URL, "--deck", "42"); code != 1 {
		t.Fatal("unknown deck accepted")
	}
	if code, _, _ := run("pull", "x"); code != 2 {
		t.Fatal("bad deck id accepted")
	}
	if code, _, _ := run("pull", "9", "--server", ts.URL, "-o", t.TempDir()); code != 1 {
		t.Fatal("unknown deck pulled")
	}
	if code, _, _ := run("serve", "extra"); code != 2 {
		t.Fatal("serve accepted a positional argument")
	}
}

func TestHealth(t *testing.T) {
	ts, _ := testServer(t)
	addr := strings.TrimPrefix(ts.URL, "http://")
	var out bytes.Buffer
	if err := cmdHealth([]string{"--addr", addr}, &out); err != nil || strings.TrimSpace(out.String()) != "ok" {
		t.Fatalf("health: %v %q", err, out.String())
	}
	if err := cmdHealth([]string{"--addr", "127.0.0.1:1"}, &out); err == nil {
		t.Fatal("a closed port is healthy")
	}
}

func TestServeRefusesPublicAddressWithoutSignIn(t *testing.T) {
	var out, errOut bytes.Buffer
	err := cmdServe([]string{"--addr", "0.0.0.0:0", "--data", t.TempDir()}, &out, &errOut)
	if err == nil || !strings.Contains(err.Error(), "without sign-in") {
		t.Fatalf("got %v", err)
	}
}

func TestRedactDSN(t *testing.T) {
	for in, want := range map[string]string{
		"postgres://peitho:s3cret@db:5432/peitho?sslmode=require": "db:5432/peitho",
		"host=db user=peitho password=s3cret":                     "connection string",
	} {
		if got := redactDSN(in); got != want {
			t.Errorf("redactDSN(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDiff(t *testing.T) {
	ts, _ := testServer(t)
	t.Setenv("PEITHO_SERVER", "")
	dir := t.TempDir()
	deckPath := filepath.Join(dir, "slides.md")
	v1 := "---\ntitle: Q3\n---\n<!-- id: intro -->\n# Hello\n\nOld text\n---\n<!-- id: next -->\n## Next\n"
	if err := os.WriteFile(deckPath, []byte(v1), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := run("publish", deckPath, "--server", ts.URL, "-m", "first"); code != 0 {
		t.Fatal(stderr)
	}
	if code, _, stderr := run("diff", "1", "--server", ts.URL); code == 0 || !strings.Contains(stderr, "single version") {
		t.Fatalf("diff of one version: %d %s", code, stderr)
	}
	if err := os.WriteFile(deckPath, []byte(strings.Replace(v1, "Old text", "New text", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := run("publish", deckPath, "--server", ts.URL, "-m", "reword", "--author", "Claude"); code != 0 {
		t.Fatal(stderr)
	}

	code, out, stderr := run("diff", "1", "--server", ts.URL)
	if code != 0 {
		t.Fatal(stderr)
	}
	for _, want := range []string{
		"deck 1 · v1 → v2 · 1 slide changed: intro",
		`v2: "reword" by Claude`,
		"~  1 intro  1 changed",
		ts.URL + "/d/1/diff?from=1&to=2",
		"--- slides.md (v1)\n+++ slides.md (v2)\n@@ -4,7 +4,7 @@ slide intro\n",
		"-Old text\n+New text\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("diff output misses %q:\n%s", want, out)
		}
	}
	if _, out, _ := run("diff", "1", "--server", ts.URL, "--stat"); strings.Contains(out, "@@") {
		t.Errorf("--stat prints the Markdown diff:\n%s", out)
	}
	_, out, _ = run("diff", "1", "--server", ts.URL, "--json", "--from", "1", "--to", "2")
	var d review.Diff
	if err := json.Unmarshal([]byte(out), &d); err != nil || d.Summary.ElementsChanged != 1 {
		t.Errorf("--json: %v %s", err, out)
	}
	if code, _, _ := run("diff", "--server", ts.URL, "x"); code != exitUsage {
		t.Errorf("bad id: exit %d", code)
	}
}

func TestServeRefusesStoredSessionKeyOnPublicAddress(t *testing.T) {
	t.Setenv("PEITHO_SESSION_KEY", "")
	var out, errOut bytes.Buffer
	err := cmdServe([]string{"--addr", "0.0.0.0:0", "--data", t.TempDir(), "--oidc-issuer", "http://127.0.0.1:1", "--oidc-client-id", "c", "--allowed-domains", "example.com"}, &out, &errOut)
	if err == nil || !strings.Contains(err.Error(), "PEITHO_SESSION_KEY") {
		t.Fatalf("got %v", err)
	}
	err = cmdServe([]string{"--addr", "127.0.0.1:0", "--data", t.TempDir(), "--webhook-content", "some"}, &out, &errOut)
	if err == nil || !strings.Contains(err.Error(), "--webhook-content") {
		t.Fatalf("bad --webhook-content: %v", err)
	}
}

func TestReadSecrets(t *testing.T) {
	f := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(f, []byte("s3cret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PEITHO_TEST_A", "direct")
	t.Setenv("PEITHO_TEST_B", "")
	t.Setenv("PEITHO_TEST_B_FILE", f)
	got, err := readSecrets("PEITHO_TEST_A", "PEITHO_TEST_B", "PEITHO_TEST_C")
	if err != nil || got["PEITHO_TEST_A"] != "direct" || got["PEITHO_TEST_B"] != "s3cret" || got["PEITHO_TEST_C"] != "" {
		t.Fatalf("got %v, %v", got, err)
	}
	t.Setenv("PEITHO_TEST_C_FILE", filepath.Join(t.TempDir(), "missing"))
	if _, err := readSecrets("PEITHO_TEST_C"); err == nil {
		t.Fatal("a missing secret file is accepted")
	}
}
