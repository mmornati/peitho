package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/mmornati/peitho/internal/audit"
	"github.com/mmornati/peitho/internal/auth"
	"github.com/mmornati/peitho/internal/auth/fakeidp"
	"github.com/mmornati/peitho/internal/review"
	"github.com/mmornati/peitho/internal/store"
)

type authEnv struct {
	url   string
	a     *auth.Auth
	audit *syncBuffer // the audit log, one JSON line per event
	srv   *Server
}

// syncBuffer is a bytes.Buffer safe for concurrent writes.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func newAuthServer(t *testing.T) *authEnv {
	t.Helper()
	p, err := fakeidp.New("peitho-test", "alice@example.com")
	if err != nil {
		t.Fatal(err)
	}
	idp := httptest.NewServer(p.Handler())
	t.Cleanup(idp.Close)
	p.Issuer = idp.URL
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var h http.Handler
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { h.ServeHTTP(w, r) }))
	t.Cleanup(ts.Close)
	p.RedirectURIs = []string{ts.URL + "/auth/callback"}
	out := &syncBuffer{}
	log := audit.New(audit.Options{Out: out, Blobs: st})
	a, err := auth.New(context.Background(), auth.Config{BaseURL: ts.URL, Issuer: idp.URL, ClientID: "peitho-test", Blobs: st,
		AllowedDomains: []string{"example.com"}, Admins: []string{"root@example.com"}, Audit: log, Log: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	mcp := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "mcp ok") })
	srv := New(&review.Service{Store: st}, slog.New(slog.NewTextHandler(io.Discard, nil)), mcp, a)
	srv.Audit = log
	h = srv.Handler()
	return &authEnv{url: ts.URL, a: a, audit: out, srv: srv}
}

func (e *authEnv) token(t *testing.T, email, name string) string {
	t.Helper()
	tok, err := e.a.IssueCLIToken(email, name)
	if err != nil {
		t.Fatal(err)
	}
	return tok
}

func call(t *testing.T, method, url, token, contentType string, body io.Reader) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, url, body)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := (&http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode == http.StatusFound {
		return res.StatusCode, res.Header.Get("Location")
	}
	if res.StatusCode == http.StatusUnauthorized && res.Header.Get("WWW-Authenticate") != "" {
		return res.StatusCode, res.Header.Get("WWW-Authenticate")
	}
	return res.StatusCode, string(b)
}

func publishAs(t *testing.T, url, token string) (int, string) {
	t.Helper()
	z, _ := store.Zip(map[string][]byte{"slides.md": []byte(deckMD)})
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, _ := mw.CreateFormFile("source", "source.zip")
	_, _ = fw.Write(z)
	_ = mw.WriteField("author", "someone else")
	_ = mw.Close()
	return call(t, "POST", url, token, mw.FormDataContentType(), &body)
}

func TestAuthRequired(t *testing.T) {
	e := newAuthServer(t)
	if code, loc := call(t, "GET", e.url+"/", "", "", nil); code != http.StatusFound || !strings.HasPrefix(loc, "/auth/login?next=") {
		t.Fatalf("dashboard: %d %s", code, loc)
	}
	if code, loc := call(t, "GET", e.url+"/d/1", "", "", nil); code != http.StatusFound || !strings.Contains(loc, "%2Fd%2F1") {
		t.Fatalf("deck page: %d %s", code, loc)
	}
	if code, _ := call(t, "GET", e.url+"/api/decks", "", "", nil); code != http.StatusUnauthorized {
		t.Fatalf("api: %d", code)
	}
	if code, _ := publishAs(t, e.url+"/api/decks", ""); code != http.StatusUnauthorized {
		t.Fatalf("anonymous publish: %d", code)
	}
	code, hdr := call(t, "POST", e.url+"/mcp", "", "application/json", strings.NewReader("{}"))
	if code != http.StatusUnauthorized || !strings.Contains(hdr, "resource_metadata=") {
		t.Fatalf("mcp: %d %q", code, hdr)
	}
	if code, body := call(t, "POST", e.url+"/mcp", e.token(t, "alice@example.com", "Alice"), "application/json", strings.NewReader("{}")); code != 200 || body != "mcp ok" {
		t.Fatalf("mcp with token: %d %s", code, body)
	}
	if code, _ := call(t, "POST", e.url+"/mcp", "pta_forged", "application/json", strings.NewReader("{}")); code != http.StatusUnauthorized {
		t.Fatalf("mcp with a forged token: %d", code)
	}
}

func TestRoles(t *testing.T) {
	e := newAuthServer(t)
	alice, bob, carol, root := e.token(t, "alice@example.com", "Alice"), e.token(t, "bob@example.com", "Bob"), e.token(t, "carol@example.com", "Carol"), e.token(t, "root@example.com", "Root")
	api := e.url + "/api/decks"

	code, body := publishAs(t, api, alice)
	if code != http.StatusCreated {
		t.Fatalf("publish: %d %s", code, body)
	}
	var res struct {
		Deck store.Deck `json:"deck"`
	}
	_ = json.Unmarshal([]byte(body), &res)
	if res.Deck.Owner != "alice@example.com" || res.Deck.Versions[0].Author != "Alice" {
		t.Fatalf("owner/author not taken from the token: %+v", res.Deck)
	}

	// Bob sees nothing yet.
	for _, path := range []string{"/api/decks/1/diff", "/d/1/diff", "/d/1/diff/frame?side=to", "/api/decks/1/live"} {
		if code, _ := call(t, "GET", e.url+path, bob, "", nil); code != http.StatusNotFound {
			t.Errorf("%s answered %d to a user without access", path, code)
		}
	}
	if code, _ := call(t, "POST", api+"/1/presence", bob, "application/json", strings.NewReader(`{"id":"abcdefgh12","slide":"intro"}`)); code != http.StatusNotFound {
		t.Fatalf("bob tells he is on the deck: %d", code)
	}
	if code, _ := call(t, "GET", api+"/1", bob, "", nil); code != http.StatusNotFound {
		t.Fatalf("bob sees the deck: %d", code)
	}
	if _, body := call(t, "GET", api, bob, "", nil); strings.TrimSpace(body) != "[]" {
		t.Fatalf("bob lists: %s", body)
	}
	// The admin manages the deck but does not read it (see TestAdmin).
	if code, _ := call(t, "GET", api+"/1", root, "", nil); code != http.StatusNotFound {
		t.Fatalf("admin reads the deck: %d", code)
	}

	// Alice shares with Bob as commenter, and with everyone as viewer.
	code, body = call(t, "PUT", api+"/1/sharing", alice, "application/json", strings.NewReader(`{"members":{"Bob@Example.com":"commenter"},"linkAccess":"viewer"}`))
	if code != http.StatusOK || !strings.Contains(body, `"bob@example.com": "commenter"`) {
		t.Fatalf("share: %d %s", code, body)
	}
	if code, _ := call(t, "PUT", api+"/1/sharing", alice, "application/json", strings.NewReader(`{"members":{"bob@example.com":"owner"}}`)); code != http.StatusBadRequest {
		t.Fatalf("owner role granted: %d", code)
	}

	// Bob comments: the author is Bob whatever the body says.
	code, body = call(t, "POST", api+"/1/comments", bob, "application/json", strings.NewReader(`{"version":1,"slide":"intro","sid":"intro.h1","body":"typo","author":"Alice"}`))
	if code != http.StatusCreated || !strings.Contains(body, `"author": "Bob"`) {
		t.Fatalf("bob comments: %d %s", code, body)
	}
	// ...but cannot publish, accept edits or change sharing.
	if code, _ := publishAs(t, api+"/1/versions", bob); code != http.StatusForbidden {
		t.Fatalf("bob publishes: %d", code)
	}
	if code, _ := call(t, "PUT", api+"/1/sharing", bob, "application/json", strings.NewReader(`{"members":{}}`)); code != http.StatusForbidden {
		t.Fatalf("bob shares: %d", code)
	}
	// Carol only views.
	if code, _ := call(t, "GET", api+"/1/comments", carol, "", nil); code != http.StatusOK {
		t.Fatalf("carol reads: %d", code)
	}
	if code, _ := call(t, "POST", api+"/1/comments", carol, "application/json", strings.NewReader(`{"version":1,"slide":"intro","body":"x"}`)); code != http.StatusForbidden {
		t.Fatalf("carol comments: %d", code)
	}
	// Alice publishes version 2.
	if code, body := publishAs(t, api+"/1/versions", alice); code != http.StatusCreated {
		t.Fatalf("alice v2: %d %s", code, body)
	}
	// The deck page carries the user and role for the widget.
	if code, page := call(t, "GET", e.url+"/d/1", bob, "", nil); code != 200 || !strings.Contains(page, `"role":"commenter"`) || !strings.Contains(page, `"email":"bob@example.com"`) {
		t.Fatalf("page: %d", code)
	}
}

func TestSharingSafeguards(t *testing.T) {
	e := newAuthServer(t)
	alice, bob, carol := e.token(t, "alice@example.com", "Alice"), e.token(t, "bob@example.com", "Bob"), e.token(t, "carol@example.com", "Carol")
	api := e.url + "/api/decks"
	if code, body := publishAs(t, api, alice); code != http.StatusCreated {
		t.Fatalf("publish: %d %s", code, body)
	}
	// Everyone signed in can be a commenter at most.
	code, body := call(t, "PUT", api+"/1/sharing", alice, "application/json", strings.NewReader(`{"members":{},"linkAccess":"editor"}`))
	if code != http.StatusBadRequest || !strings.Contains(body, "named people") {
		t.Fatalf("link access editor: %d %s", code, body)
	}
	code, body = call(t, "PUT", api+"/1/sharing", alice, "application/json", strings.NewReader(`{"members":{"bob@example.com":"editor"},"linkAccess":"commenter","noChannels":true}`))
	if code != http.StatusOK || !strings.Contains(body, `"noChannels": true`) {
		t.Fatalf("share: %d %s", code, body)
	}
	// Leaving noChannels out keeps it.
	if code, body = call(t, "PUT", api+"/1/sharing", alice, "application/json", strings.NewReader(`{"members":{"bob@example.com":"editor"},"linkAccess":"commenter"}`)); !strings.Contains(body, `"noChannels": true`) {
		t.Fatalf("noChannels dropped: %d %s", code, body)
	}
	// Carol (commenter through the link) does not see who else is in.
	if _, body = call(t, "GET", api+"/1/sharing", carol, "", nil); strings.Contains(body, "bob@example.com") || !strings.Contains(body, `"role": "commenter"`) {
		t.Fatalf("commenter sees the members: %s", body)
	}
	if _, body = call(t, "GET", api+"/1/sharing", bob, "", nil); !strings.Contains(body, "bob@example.com") {
		t.Fatalf("editor does not see the members: %s", body)
	}
	// An edit keeps the email of its author.
	code, body = call(t, "POST", api+"/1/edits", carol, "application/json", strings.NewReader(`{"version":1,"slide":"intro","sid":"intro.h1","before":"a","after":"b"}`))
	if code != http.StatusCreated || !strings.Contains(body, `"by": "carol@example.com"`) {
		t.Fatalf("edit: %d %s", code, body)
	}
}

func TestSecurityHeaders(t *testing.T) {
	e := newAuthServer(t)
	alice := e.token(t, "alice@example.com", "Alice")
	for _, u := range []string{e.url + "/api/decks", e.url + "/api/decks/1/versions"} {
		if code, body := publishAs(t, u, alice); code != http.StatusCreated {
			t.Fatalf("publish: %d %s", code, body)
		}
	}
	for path, csp := range map[string]string{
		"/d/1":                    "frame-ancestors 'self'",
		"/d/1/frame?v=1":          "sandbox allow-scripts allow-popups allow-popups-to-escape-sandbox; frame-ancestors 'self'",
		"/api/decks":              "frame-ancestors 'self'",
		"/d/1/diff/frame?side=to": "sandbox allow-scripts; frame-ancestors 'self'",
	} {
		req, _ := http.NewRequest("GET", e.url+path, nil)
		req.Header.Set("Authorization", "Bearer "+alice)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = res.Body.Close()
		h := res.Header
		if h.Get("Referrer-Policy") != "same-origin" || h.Get("X-Frame-Options") != "SAMEORIGIN" || h.Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(h.Get("Content-Security-Policy"), csp) {
			t.Errorf("%s: headers %v", path, h)
		}
	}
}
