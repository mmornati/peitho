package cli

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAdminCommands(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, r.Method+" "+r.URL.EscapedPath()+" "+r.Header.Get("Authorization")+" "+string(b))
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/admin/decks":
			_, _ = io.WriteString(w, `[{"id":3,"title":"Q3 plan","owner":"ann@example.com","members":2,"updatedAt":"2026-12-01T10:00:00Z"}]`)
		case "/api/decks/3/activity":
			_, _ = io.WriteString(w, `{"deck":3,"events":[{"time":"2026-12-01T10:00:00Z","action":"deck.view","outcome":"ok","actor":"bob@example.com","via":"browser","version":2}]}`)
		case "/api/decks/3/emergency":
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":"this needs a server administrator (--admins)"}`)
		default:
			_, _ = io.WriteString(w, `{"ok":true}`)
		}
	}))
	defer srv.Close()
	t.Setenv("PEITHO_TOKEN", "ptc_test")
	run := func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := Run(append(args, "--server", srv.URL), &out, &errb, "test")
		return code, out.String(), errb.String()
	}
	if code, out, _ := run("admin", "decks"); code != 0 || !strings.Contains(out, "Q3 plan") || !strings.Contains(out, "ann@example.com, 2 members") {
		t.Fatalf("decks: %d %q", code, out)
	}
	if code, out, _ := run("activity", "3"); code != 0 || !strings.Contains(out, "deck.view") || !strings.Contains(out, "bob@example.com (browser) v2") {
		t.Fatalf("activity: %d %q", code, out)
	}
	if code, _, errs := run("admin", "emergency", "3"); code != exitUsage || !strings.Contains(errs, "--reason") {
		t.Fatalf("emergency without reason: %d %q", code, errs)
	}
	if code, _, errs := run("admin", "emergency", "3", "--reason", "legal hold, ticket 42"); code != exitError || !strings.Contains(errs, "server administrator") {
		t.Fatalf("emergency refused: %d %q", code, errs)
	}
	if code, _, _ := run("admin", "revoke", "carol@example.com"); code != 0 {
		t.Fatal("revoke")
	}
	if code, _, _ := run("admin", "owner", "3", "carol@example.com"); code != 0 {
		t.Fatal("owner")
	}
	want := []string{
		"DELETE /api/admin/users/carol@example.com/sessions Bearer ptc_test ",
		`PUT /api/admin/decks/3/owner Bearer ptc_test {"owner":"carol@example.com"}`,
	}
	if tail := got[len(got)-2:]; tail[0] != want[0] || tail[1] != want[1] {
		t.Fatalf("requests: %q", tail)
	}
}
