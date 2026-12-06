package server

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

// TestAccessMatrix calls every deck route as every kind of user and checks
// the answer: 401 (API) or a sign-in redirect (pages) without a user, 404
// for a deck the user cannot see (as if it did not exist), 403 when the
// role is too low, success otherwise.
func TestAccessMatrix(t *testing.T) {
	e := newAuthServer(t)
	api := e.url + "/api/decks"
	owner := e.token(t, "alice@example.com", "Alice")
	if code, body := publishAs(t, api, owner); code != http.StatusCreated {
		t.Fatalf("publish: %d %s", code, body)
	}
	if code, body := publishAs(t, api+"/1/versions", owner); code != http.StatusCreated {
		t.Fatalf("publish v2: %d %s", code, body)
	}
	if code, body := call(t, "PUT", api+"/1/sharing", owner, "application/json", strings.NewReader(
		`{"members":{"vera@example.com":"viewer","colin@example.com":"commenter","edith@example.com":"editor"}}`)); code != http.StatusOK {
		t.Fatalf("share: %d %s", code, body)
	}
	if code, body := call(t, "POST", api+"/1/comments", owner, "application/json", strings.NewReader(`{"version":1,"slide":"intro","sid":"intro.h1","body":"c"}`)); code != http.StatusCreated {
		t.Fatalf("comment: %d %s", code, body)
	}
	if code, body := call(t, "POST", api+"/1/edits", owner, "application/json", strings.NewReader(`{"version":1,"slide":"intro","sid":"intro.h1","before":"Hello","after":"Hi"}`)); code != http.StatusCreated {
		t.Fatalf("edit: %d %s", code, body)
	}

	const (
		none = iota
		viewer
		commenter
		editor
		own
	)
	users := []struct {
		name  string
		token string
		role  int
	}{
		{"stranger", e.token(t, "bob@example.com", "Bob"), none},
		{"viewer", e.token(t, "vera@example.com", "Vera"), viewer},
		{"commenter", e.token(t, "colin@example.com", "Colin"), commenter},
		{"editor", e.token(t, "edith@example.com", "Edith"), editor},
		{"owner", owner, own},
		// Admins manage decks without reading them (see TestAdmin).
		{"admin", e.token(t, "root@example.com", "Root"), none},
	}
	jsonBody := func(s string) func() (string, string) {
		return func() (string, string) { return "application/json", s }
	}
	routes := []struct {
		method, path string
		min          int
		page         bool
		body         func() (string, string)
	}{
		{"GET", "/d/1", viewer, true, nil},
		{"GET", "/d/1/v/1", viewer, true, nil},
		{"GET", "/d/1/raw", viewer, true, nil},
		{"GET", "/d/1/frame?v=1", viewer, true, nil},
		{"GET", "/d/1/diff", viewer, true, nil},
		{"GET", "/d/1/diff/frame?side=to", viewer, true, nil},
		{"GET", "/api/decks/1", viewer, false, nil},
		{"GET", "/api/decks/1/source", viewer, false, nil},
		{"GET", "/api/decks/1/diff", viewer, false, nil},
		{"GET", "/api/decks/1/comments", viewer, false, nil},
		{"GET", "/api/decks/1/edits", viewer, false, nil},
		{"GET", "/api/decks/1/sharing", viewer, false, nil},
		{"GET", "/api/decks/1/live", viewer, false, nil},
		{"POST", "/api/decks/1/presence", viewer, false, jsonBody(`{"id":"tab-12345678","slide":"intro"}`)},
		{"POST", "/api/decks/1/comments", commenter, false, jsonBody(`{"version":1,"slide":"intro","body":"x"}`)},
		{"POST", "/api/decks/1/comments/1/replies", commenter, false, jsonBody(`{"body":"x"}`)},
		{"POST", "/api/decks/1/comments/1/status", commenter, false, jsonBody(`{"status":"open"}`)},
		{"POST", "/api/decks/1/edits", commenter, false, jsonBody(`{"version":1,"slide":"intro","sid":"intro.h1","before":"a","after":"b"}`)},
		{"POST", "/api/decks/1/edits/1/status", editor, false, jsonBody(`{"status":"pending"}`)},
		{"POST", "/api/decks/1/versions", editor, false, nil},
		{"PUT", "/api/decks/1/sharing", own, false, jsonBody(`{"members":{"vera@example.com":"viewer","colin@example.com":"commenter","edith@example.com":"editor"}}`)},
	}
	do := func(method, path, token string, body func() (string, string)) (int, string) {
		t.Helper()
		if method == "POST" && strings.HasSuffix(path, "/versions") {
			return publishAs(t, e.url+path, token)
		}
		if strings.HasSuffix(path, "/live") {
			// A stream: only look at the status.
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			req, _ := http.NewRequestWithContext(ctx, method, e.url+path, nil)
			if token != "" {
				req.Header.Set("Authorization", "Bearer "+token)
			}
			res, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			_ = res.Body.Close()
			return res.StatusCode, ""
		}
		ct, b := "", ""
		if body != nil {
			ct, b = body()
		}
		return call(t, method, e.url+path, token, ct, strings.NewReader(b))
	}

	for _, r := range routes {
		// Without a user.
		code, _ := do(r.method, r.path, "", r.body)
		if r.page && code != http.StatusFound || !r.page && code != http.StatusUnauthorized {
			t.Errorf("%s %s without a user: %d", r.method, r.path, code)
		}
		for _, u := range users {
			code, body := do(r.method, r.path, u.token, r.body)
			switch {
			case u.role == none:
				if code != http.StatusNotFound {
					t.Errorf("%s %s as %s: %d, want 404", r.method, r.path, u.name, code)
				}
			case u.role < r.min:
				if code != http.StatusForbidden {
					t.Errorf("%s %s as %s: %d, want 403", r.method, r.path, u.name, code)
				}
			default:
				if code < 200 || code > 299 {
					t.Errorf("%s %s as %s: %d %s, want success", r.method, r.path, u.name, code, body)
				}
			}
		}
		// A deck that does not exist answers like a deck you cannot see.
		missing := strings.Replace(r.path, "/1", "/99", 1)
		code, body := do(r.method, missing, users[0].token, r.body)
		_, hidden := do(r.method, r.path, users[0].token, r.body)
		if code != http.StatusNotFound || strings.ReplaceAll(body, "99", "1") != hidden {
			t.Errorf("%s %s: a missing deck (%d %q) answers differently from a hidden one (%q)", r.method, missing, code, body, hidden)
		}
	}
}

// An account removed from the allowed domains or emails loses access at
// once, even with a session or a token issued before.
func TestRemovedAccountLosesAccess(t *testing.T) {
	e := newAuthServer(t)
	eve := e.token(t, "eve@elsewhere.org", "Eve") // not in the allowed domain (any more)
	if code, _ := call(t, "GET", e.url+"/api/decks", eve, "", nil); code != http.StatusUnauthorized {
		t.Fatalf("api with the token of a removed account: %d", code)
	}
	if code, _ := call(t, "POST", e.url+"/mcp", eve, "application/json", strings.NewReader("{}")); code != http.StatusUnauthorized {
		t.Fatalf("mcp with the token of a removed account: %d", code)
	}
}

// peitho logout revokes its token on the server.
func TestRevokeToken(t *testing.T) {
	e := newAuthServer(t)
	tok := e.token(t, "alice@example.com", "Alice")
	if code, _ := call(t, "GET", e.url+"/api/decks", tok, "", nil); code != http.StatusOK {
		t.Fatalf("before: %d", code)
	}
	if code, body := call(t, "POST", e.url+"/oauth/revoke", "", "application/x-www-form-urlencoded", strings.NewReader("token="+tok)); code != http.StatusOK {
		t.Fatalf("revoke: %d %s", code, body)
	}
	if code, _ := call(t, "GET", e.url+"/api/decks", tok, "", nil); code != http.StatusUnauthorized {
		t.Fatalf("after: %d", code)
	}
	// An unknown token answers 200 too (RFC 7009), and tells nothing.
	if code, _ := call(t, "POST", e.url+"/oauth/revoke", "", "application/x-www-form-urlencoded", strings.NewReader("token=ptc_nope")); code != http.StatusOK {
		t.Fatalf("revoke unknown: %d", code)
	}
}

// A live stream ends when the deck is no longer shared with its follower.
func TestLiveStreamEndsWhenUnshared(t *testing.T) {
	old := livePing
	livePing = 50 * time.Millisecond
	t.Cleanup(func() { livePing = old })
	e := newAuthServer(t)
	alice, bob := e.token(t, "alice@example.com", "Alice"), e.token(t, "bob@example.com", "Bob")
	if code, body := publishAs(t, e.url+"/api/decks", alice); code != http.StatusCreated {
		t.Fatalf("publish: %d %s", code, body)
	}
	if code, _ := call(t, "PUT", e.url+"/api/decks/1/sharing", alice, "application/json", strings.NewReader(`{"members":{"bob@example.com":"viewer"}}`)); code != http.StatusOK {
		t.Fatal("share")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, "GET", e.url+"/api/decks/1/live", nil)
	req.Header.Set("Authorization", "Bearer "+bob)
	res, err := http.DefaultClient.Do(req)
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("stream: %v %v", res, err)
	}
	defer func() { _ = res.Body.Close() }()
	if code, _ := call(t, "PUT", e.url+"/api/decks/1/sharing", alice, "application/json", strings.NewReader(`{"members":{}}`)); code != http.StatusOK {
		t.Fatal("unshare")
	}
	if _, err := io.ReadAll(res.Body); err != nil {
		t.Fatalf("the stream did not end after unsharing: %v", err)
	}
}
