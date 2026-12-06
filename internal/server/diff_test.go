package server

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/mmornati/peitho/internal/diff"
	"github.com/mmornati/peitho/internal/review"
)

func get(t *testing.T, url string) (int, http.Header, string) {
	t.Helper()
	resp, err := http.Get(url) //nolint:gosec // test server
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, string(b)
}

func TestDiff(t *testing.T) {
	ts := newServer(t)
	// The title tries to break out of the page's script and placeholders.
	v1 := "---\ntitle: Q3 </script> /*CSS*/\n---\n<!-- id: intro -->\n# Hello\n\nOld text\n---\n<!-- id: next -->\n## Next\n"
	v2 := strings.Replace(v1, "Old text", "New text\n\nAdded line", 1)

	if r := publishZip(t, ts.URL+"/api/decks", map[string][]byte{"slides.md": []byte(v1)}); r.StatusCode != http.StatusCreated {
		t.Fatalf("publish: %d", r.StatusCode)
	}
	if code, _, body := get(t, ts.URL+"/api/decks/1/diff"); code != http.StatusNotFound || !strings.Contains(body, "single version") {
		t.Fatalf("diff of a single version: %d %s", code, body)
	}
	if r := publishZip(t, ts.URL+"/api/decks/1/versions", map[string][]byte{"slides.md": []byte(v2)}); r.StatusCode != http.StatusCreated {
		t.Fatalf("republish: %d", r.StatusCode)
	}

	resp, err := http.Get(ts.URL + "/api/decks/1/diff")
	if err != nil {
		t.Fatal(err)
	}
	var d review.Diff
	decode(t, resp, &d)
	if d.From.Number != 1 || d.To.Number != 2 || d.SummaryText != "1 slide changed: intro" || len(d.Source.Hunks) != 1 || d.Source.Hunks[0].Slide != "intro" {
		t.Fatalf("diff = %+v", d)
	}
	statuses := []string{}
	for _, e := range d.Slides[0].Elements {
		statuses = append(statuses, e.Status)
	}
	if strings.Join(statuses, ",") != "same,modified,added" {
		t.Errorf("intro elements: %v", statuses)
	}

	for _, bad := range []string{"?from=x", "?to=0", "?from=1&to=7"} {
		if code, _, _ := get(t, ts.URL+"/api/decks/1/diff"+bad); code != http.StatusBadRequest && code != http.StatusNotFound {
			t.Errorf("%s answered %d", bad, code)
		}
	}

	// One side of the diff, with the changed elements outlined.
	code, hdr, frame := get(t, ts.URL+"/d/1/diff/frame?side=to")
	if code != http.StatusOK || !strings.HasPrefix(hdr.Get("Content-Security-Policy"), "sandbox allow-scripts") {
		t.Fatalf("frame: %d %v", code, hdr)
	}
	if !strings.Contains(frame, `[data-sid="intro.p1"]{outline:6px solid #b7791f`) || !strings.Contains(frame, `[data-sid="intro.p2"]{outline:6px dashed #1d4ed8`) {
		t.Errorf("frame marks missing:\n%s", frame[:min(len(frame), 600)])
	}
	if strings.Contains(frame, "PEITHO_REVIEW") {
		t.Error("the review widget must not be in a diff frame")
	}
	if _, _, old := get(t, ts.URL+"/d/1/diff/frame?side=from"); !strings.Contains(old, "Old text") || !strings.Contains(old, `[data-sid="intro.p1"]{outline:6px solid #c2410c`) {
		t.Error("the from side shows the old version, outlined")
	}
	if _, _, plain := get(t, ts.URL+"/d/1/diff/frame?side=to&marks=0"); strings.Contains(plain, `[data-sid=`) {
		t.Error("marks=0 still outlines elements")
	}
	if code, _, _ := get(t, ts.URL+"/d/1/diff/frame?side=left"); code != http.StatusBadRequest {
		t.Errorf("bad side answered %d", code)
	}

	// The page.
	code, _, page := get(t, ts.URL+"/d/1/diff?from=1&to=2")
	if code != http.StatusOK || !strings.Contains(page, "window.PEITHO_DIFF=") || strings.Contains(page, "/*CONFIG*/") || strings.Contains(page, "/*JS*/") {
		t.Fatalf("page: %d", code)
	}
	if strings.Contains(page, "Q3 </script>") || strings.Count(page, ":root {") != 1 {
		t.Error("the deck title is not escaped in the page")
	}

	// The deck view links to the changes, the dashboard too.
	if _, _, view := get(t, ts.URL+"/d/1"); !strings.Contains(view, `id="peitho-review"`) {
		t.Error("deck view")
	}
	if _, _, dash := get(t, ts.URL+"/"); !strings.Contains(dash, `href="/d/1/diff"`) {
		t.Error("the dashboard does not link to the changes")
	}
}

func TestCSSString(t *testing.T) {
	for in, want := range map[string]string{
		"intro.p1":           "intro.p1",
		`a"]{}</style><x`:    `a\22 \5d \7b \7d \3c \2f style\3e \3c x`,
		"é-ok_1":             `\e9 -ok_1`,
		"line\nbreak\\slash": `line\a break\5c slash`,
	} {
		if got := cssString(in); got != want {
			t.Errorf("cssString(%q) = %q, want %q", in, got, want)
		}
	}
	// A diff with an odd sid still yields a single style rule per element.
	css := frameCSS(&review.Diff{Slides: []diff.Slide{{Elements: []diff.Element{{Status: diff.Added, ToSID: `x"}`}}}}}, "to", true)
	if !strings.Contains(css, `[data-sid="x\22 \7d "]`) {
		t.Errorf("css = %s", css)
	}
}
