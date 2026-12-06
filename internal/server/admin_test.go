package server

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestAdmin(t *testing.T) {
	e := newAuthServer(t)
	api := e.url + "/api/decks"
	alice, bob, carol, root := e.token(t, "alice@example.com", "Alice"), e.token(t, "bob@example.com", "Bob"), e.token(t, "carol@example.com", "Carol"), e.token(t, "root@example.com", "Root")
	if code, body := publishAs(t, api, alice); code != http.StatusCreated {
		t.Fatalf("publish: %d %s", code, body)
	}
	json := "application/json"

	// The admin lists every deck, without content, and cannot read it.
	if code, body := call(t, "GET", e.url+"/api/admin/decks", root, "", nil); code != http.StatusOK || !strings.Contains(body, `"owner": "alice@example.com"`) {
		t.Fatalf("admin decks: %d %s", code, body)
	}
	if code, _ := call(t, "GET", e.url+"/api/admin/decks", alice, "", nil); code != http.StatusForbidden {
		t.Fatalf("admin decks as alice: %d", code)
	}
	if code, _ := call(t, "GET", api+"/1/source", root, "", nil); code != http.StatusNotFound {
		t.Fatalf("admin downloads the source: %d", code)
	}

	// The activity of the deck: for its owner and the admins.
	_, _ = call(t, "GET", e.url+"/d/1", alice, "", nil)
	for _, tok := range []string{alice, root} {
		code, body := call(t, "GET", api+"/1/activity", tok, "", nil)
		if code != http.StatusOK || !strings.Contains(body, `"action": "deck.view"`) || !strings.Contains(body, `"action": "deck.publish"`) || !strings.Contains(body, `"via": "cli"`) {
			t.Fatalf("activity: %d %s", code, body)
		}
	}
	if code, _ := call(t, "GET", api+"/1/activity", bob, "", nil); code != http.StatusNotFound {
		t.Fatalf("activity as bob: %d", code)
	}

	// Emergency access: a reason, then an hour of owner rights, logged.
	if code, _ := call(t, "POST", api+"/1/emergency", root, json, strings.NewReader(`{"reason":"x"}`)); code != http.StatusBadRequest {
		t.Fatalf("emergency without a reason: %d", code)
	}
	if code, _ := call(t, "POST", api+"/1/emergency", alice, json, strings.NewReader(`{"reason":"I just want to see it"}`)); code != http.StatusForbidden {
		t.Fatalf("emergency as the owner: %d", code)
	}
	if code, body := call(t, "POST", api+"/1/emergency", root, json, strings.NewReader(`{"reason":"Legal hold requested by the DPO, ticket 42"}`)); code != http.StatusOK {
		t.Fatalf("emergency: %d %s", code, body)
	}
	if code, _ := call(t, "GET", api+"/1/source", root, "", nil); code != http.StatusOK {
		t.Fatalf("source during the emergency access: %d", code)
	}
	if log := e.audit.String(); !strings.Contains(log, `"action":"admin.deck.emergency"`) || !strings.Contains(log, "ticket 42") || !strings.Contains(log, `"actor":"root@example.com"`) {
		t.Fatalf("audit log: %s", log)
	}

	// Ownership: to someone else, never to the admin.
	if code, _ := call(t, "PUT", e.url+"/api/admin/decks/1/owner", root, json, strings.NewReader(`{"owner":"root@example.com"}`)); code != http.StatusForbidden {
		t.Fatalf("admin takes the deck: %d", code)
	}
	if code, _ := call(t, "PUT", e.url+"/api/admin/decks/1/owner", root, json, strings.NewReader(`{"owner":"mallory@evil.test"}`)); code != http.StatusBadRequest {
		t.Fatalf("deck given to an account not allowed: %d", code)
	}
	if code, body := call(t, "PUT", e.url+"/api/admin/decks/1/owner", root, json, strings.NewReader(`{"owner":"Carol@example.com"}`)); code != http.StatusOK || !strings.Contains(body, `"owner": "carol@example.com"`) {
		t.Fatalf("owner: %d %s", code, body)
	}
	if code, _ := call(t, "GET", api+"/1/source", carol, "", nil); code != http.StatusOK {
		t.Fatalf("new owner: %d", code)
	}

	// Sessions of a person: listed and revoked by the admin only.
	if code, _ := call(t, "DELETE", e.url+"/api/admin/users/carol@example.com/sessions", alice, "", nil); code != http.StatusForbidden {
		t.Fatalf("revoke as alice: %d", code)
	}
	if code, body := call(t, "GET", e.url+"/api/admin/users/carol@example.com/sessions", root, "", nil); code != http.StatusOK || !strings.Contains(body, `"kind": "cli"`) {
		t.Fatalf("sessions: %d %s", code, body)
	}
	if code, body := call(t, "DELETE", e.url+"/api/admin/users/carol@example.com/sessions", root, "", nil); code != http.StatusOK || !strings.Contains(body, `"revoked": 1`) {
		t.Fatalf("revoke: %d %s", code, body)
	}
	if code, _ := call(t, "GET", api, carol, "", nil); code != http.StatusUnauthorized {
		t.Fatalf("revoked token still works: %d", code)
	}
	if code, _ := call(t, "DELETE", e.url+"/api/admin/users/carol@example.com/identity", root, "", nil); code != http.StatusOK {
		t.Fatalf("unlink: %d", code)
	}
	if log := e.audit.String(); !strings.Contains(log, `"action":"admin.user.revoke"`) || !strings.Contains(log, `"target":"carol@example.com"`) {
		t.Fatalf("audit log: %s", log)
	}
}

func TestClientIP(t *testing.T) {
	s := &Server{TrustedProxies: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}}
	for _, c := range []struct{ remote, xff, want string }{
		{"203.0.113.9:4000", "", "203.0.113.9"},
		{"203.0.113.9:4000", "198.51.100.1", "203.0.113.9"},                  // not a proxy: header ignored
		{"10.0.0.2:4000", "198.51.100.1", "198.51.100.1"},                    // behind the proxy
		{"10.0.0.2:4000", "6.6.6.6, 198.51.100.1, 10.0.0.3", "198.51.100.1"}, // forged first hop ignored
		{"10.0.0.2:4000", "", "10.0.0.2"},
	} {
		r := httptest.NewRequest("GET", "/", nil)
		r.RemoteAddr = c.remote
		if c.xff != "" {
			r.Header.Set("X-Forwarded-For", c.xff)
		}
		if got := s.clientIP(r); got != c.want {
			t.Errorf("%s %q: %s, want %s", c.remote, c.xff, got, c.want)
		}
	}
}

func TestLimiter(t *testing.T) {
	l := newLimiter(60, 3)
	now := time.Now()
	for i := range 3 {
		if ok, _ := l.allow("a", now); !ok {
			t.Fatalf("request %d refused", i)
		}
	}
	ok, wait := l.allow("a", now)
	if ok || wait <= 0 || wait > time.Second {
		t.Fatalf("4th request: %v %s", ok, wait)
	}
	if ok, _ := l.allow("b", now); !ok {
		t.Fatal("another key is limited too")
	}
	if ok, _ := l.allow("a", now.Add(time.Second)); !ok {
		t.Fatal("no refill")
	}
}

func TestSignInIsRateLimited(t *testing.T) {
	e := newAuthServer(t)
	limited := false
	for range 70 {
		if code, _ := call(t, "GET", e.url+"/auth/login", "", "", nil); code == http.StatusTooManyRequests {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("no limit on /auth/login")
	}
}
