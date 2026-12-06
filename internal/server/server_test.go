package server

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/mmornati/peitho/internal/review"
	"github.com/mmornati/peitho/internal/store"
)

const deckMD = "---\ntitle: Demo\n---\n<!-- id: intro -->\n# Hello\n\nText\n---\n<!-- id: next -->\n## Next\n"

func newServer(t *testing.T) *httptest.Server {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	srv := New(&review.Service{Store: st}, slog.New(slog.NewTextHandler(io.Discard, nil)), http.NotFoundHandler(), nil)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts
}

func publishZip(t *testing.T, url string, files map[string][]byte) *http.Response {
	t.Helper()
	z, err := store.Zip(files)
	if err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("source", "source.zip")
	_, _ = fw.Write(z)
	_ = mw.WriteField("entry", "slides.md")
	_ = mw.WriteField("author", "marco")
	_ = mw.Close()
	resp, err := http.Post(url, mw.FormDataContentType(), &body)
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func postJSON(t *testing.T, url, body string) *http.Response {
	t.Helper()
	resp, err := http.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func decode(t *testing.T, r *http.Response, v any) {
	t.Helper()
	defer func() { _ = r.Body.Close() }()
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		t.Fatal(err)
	}
}

func TestPublishViewAndReview(t *testing.T) {
	ts := newServer(t)

	resp := publishZip(t, ts.URL+"/api/decks", map[string][]byte{"slides.md": []byte(deckMD)})
	if resp.StatusCode != http.StatusCreated {
		b, _ := io.ReadAll(resp.Body)
		t.Fatalf("publish: %s %s", resp.Status, b)
	}
	var pr review.PublishResult
	decode(t, resp, &pr)
	if pr.Deck.ID != 1 || pr.Version != 1 || pr.Deck.Title != "Demo" {
		t.Fatalf("publish result: %+v", pr)
	}
	resp = publishZip(t, ts.URL+"/api/decks/1/versions", map[string][]byte{"slides.md": []byte(deckMD)})
	decode(t, resp, &pr)
	if pr.Version != 2 {
		t.Fatalf("second version: %+v", pr)
	}

	page, _ := http.Get(ts.URL + "/d/1")
	html, _ := io.ReadAll(page.Body)
	_ = page.Body.Close()
	if !bytes.Contains(html, []byte(`id="peitho-review">{"api":"/api/decks/1"`)) || !bytes.Contains(html, []byte("prv-panel")) || !bytes.Contains(html, []byte(`"frame":"/d/1/frame?v=2"`)) {
		t.Fatalf("review page: %s", html)
	}
	// The review page holds the widget and a sandboxed frame, not the deck.
	if bytes.Contains(html, []byte(`class="pt-slide`)) || !bytes.Contains(html, []byte(`sandbox="allow-scripts allow-popups allow-popups-to-escape-sandbox"`)) {
		t.Error("the deck is not in a sandboxed frame")
	}
	frame, _ := http.Get(ts.URL + "/d/1/frame?v=2")
	frameHTML, _ := io.ReadAll(frame.Body)
	_ = frame.Body.Close()
	csp := frame.Header.Get("Content-Security-Policy")
	if !strings.HasPrefix(csp, "sandbox allow-scripts allow-popups allow-popups-to-escape-sandbox;") || strings.Contains(csp, "allow-same-origin") || !strings.Contains(csp, "connect-src 'none'") {
		t.Errorf("frame CSP: %q", csp)
	}
	if !bytes.Contains(frameHTML, []byte(`class="pt-slide`)) || !bytes.Contains(frameHTML, []byte("Peitho review bridge")) || bytes.Contains(frameHTML, []byte("prv-panel")) || bytes.Contains(frameHTML, []byte("/api/decks")) {
		t.Error("the frame must hold the deck and the bridge, and nothing of the review API")
	}
	raw, _ := http.Get(ts.URL + "/d/1/raw")
	rawHTML, _ := io.ReadAll(raw.Body)
	_ = raw.Body.Close()
	if bytes.Contains(rawHTML, []byte("PEITHO_REVIEW")) {
		t.Error("raw deck must not contain the widget")
	}
	old, _ := http.Get(ts.URL + "/d/1/v/1")
	oldHTML, _ := io.ReadAll(old.Body)
	_ = old.Body.Close()
	if !bytes.Contains(oldHTML, []byte(`"version":1`)) || !bytes.Contains(oldHTML, []byte(`/d/1/frame?v=1`)) {
		t.Error("old version not served")
	}

	resp = postJSON(t, ts.URL+"/api/decks/1/comments", `{"slide":"intro","sid":"intro.p1","quote":"Text","body":"Too short","author":"Marco"}`)
	var c store.Comment
	decode(t, resp, &c)
	if c.ID != 1 || c.Version != 2 {
		t.Fatalf("comment: %+v", c)
	}
	resp = postJSON(t, ts.URL+"/api/decks/1/comments/1/replies", `{"body":"agreed"}`)
	decode(t, resp, &c)
	if len(c.Replies) != 1 {
		t.Fatalf("reply: %+v", c)
	}
	resp = postJSON(t, ts.URL+"/api/decks/1/comments/1/status", `{"status":"resolved","by":"Marco"}`)
	decode(t, resp, &c)
	if c.Status != store.StatusResolved {
		t.Fatalf("status: %+v", c)
	}
	resp = postJSON(t, ts.URL+"/api/decks/1/edits", `{"slide":"intro","sid":"intro.p1","before":"Text","after":"Better text"}`)
	var e store.Edit
	decode(t, resp, &e)
	if e.ID != 1 || e.Status != store.EditPending {
		t.Fatalf("edit: %+v", e)
	}
	resp = postJSON(t, ts.URL+"/api/decks/1/edits/1/status", `{"status":"rejected","note":"no"}`)
	decode(t, resp, &e)
	if e.Status != store.EditRejected {
		t.Fatalf("edit status: %+v", e)
	}

	var list []store.Comment
	r, _ := http.Get(ts.URL + "/api/decks/1/comments?status=open")
	decode(t, r, &list)
	if len(list) != 0 {
		t.Fatalf("open comments: %v", list)
	}

	src, _ := http.Get(ts.URL + "/api/decks/1/source")
	z, _ := io.ReadAll(src.Body)
	_ = src.Body.Close()
	files, err := store.Unzip(z)
	if err != nil || string(files["slides.md"]) != deckMD {
		t.Fatalf("source: %v", err)
	}

	dash, _ := http.Get(ts.URL + "/")
	d, _ := io.ReadAll(dash.Body)
	_ = dash.Body.Close()
	if !bytes.Contains(d, []byte(`href="/d/1"`)) {
		t.Error("dashboard does not list the deck")
	}
}

func TestErrors(t *testing.T) {
	ts := newServer(t)
	publishZip(t, ts.URL+"/api/decks", map[string][]byte{"slides.md": []byte(deckMD)}).Body.Close()
	cases := []struct {
		name   string
		resp   func() *http.Response
		status int
	}{
		{"unknown deck", func() *http.Response { r, _ := http.Get(ts.URL + "/d/9"); return r }, http.StatusNotFound},
		{"bad id", func() *http.Response { r, _ := http.Get(ts.URL + "/api/decks/x"); return r }, http.StatusBadRequest},
		{"not json", func() *http.Response {
			r, _ := http.Post(ts.URL+"/api/decks/1/comments", "text/plain", strings.NewReader("{}"))
			return r
		}, http.StatusUnsupportedMediaType},
		{"no source", func() *http.Response {
			r, _ := http.Post(ts.URL+"/api/decks", "multipart/form-data; boundary=x", strings.NewReader("--x--\r\n"))
			return r
		}, http.StatusBadRequest},
		{"lint error", func() *http.Response {
			return publishZip(t, ts.URL+"/api/decks", map[string][]byte{"slides.md": []byte("<!-- layout: nope -->\n# A\n")})
		}, http.StatusUnprocessableEntity},
		{"missing entry", func() *http.Response {
			return publishZip(t, ts.URL+"/api/decks", map[string][]byte{"other.md": []byte("# A")})
		}, http.StatusUnprocessableEntity},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := c.resp()
			_ = r.Body.Close()
			if r.StatusCode != c.status {
				t.Fatalf("status = %d, want %d", r.StatusCode, c.status)
			}
		})
	}
}

func TestCrossOriginWritesAreRejected(t *testing.T) {
	ts := newServer(t)
	publishZip(t, ts.URL+"/api/decks", map[string][]byte{"slides.md": []byte(deckMD)}).Body.Close()
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/decks/1/comments", strings.NewReader(`{"body":"x"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Origin", "https://evil.example")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-origin write: %d", resp.StatusCode)
	}
}

func TestSAMLAnswerMayComeFromTheIdentityProvider(t *testing.T) {
	// The identity provider posts to the ACS from its own site: that one
	// route is left to its own checks (signature, pending request).
	ts := newServer(t)
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/auth/saml/acs", strings.NewReader("SAMLResponse=x"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	req.Header.Set("Origin", "https://idp.example")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusForbidden {
		t.Fatal("the SAML answer was blocked as a cross-origin request")
	}
}
