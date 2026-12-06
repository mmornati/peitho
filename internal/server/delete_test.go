package server

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestConfidentialDeck(t *testing.T) {
	e := newAuthServer(t)
	api := e.url + "/api/decks"
	alice, bob, carol, dan := e.token(t, "alice@example.com", "Alice"), e.token(t, "bob@example.com", "Bob"), e.token(t, "carol@example.com", "Carol"), e.token(t, "dan@example.com", "Dan")
	if code, body := publishAs(t, api, alice); code != http.StatusCreated {
		t.Fatalf("publish: %d %s", code, body)
	}
	share := func(body string) (int, string) {
		return call(t, "PUT", api+"/1/sharing", alice, "application/json", strings.NewReader(body))
	}
	if code, _ := share(`{"members":{"bob@example.com":"viewer"},"linkAccess":"viewer","confidential":true}`); code != http.StatusBadRequest {
		t.Fatalf("confidential shared with everyone: %d", code)
	}
	code, body := share(`{"members":{"bob@example.com":"viewer","carol@example.com":"editor","dan@example.com":"viewer"},"confidential":true,"noChannels":false,"memberUntil":{"dan@example.com":"2020-01-31"}}`)
	if code != http.StatusOK || !strings.Contains(body, `"confidential": true`) || !strings.Contains(body, `"noChannels": true`) || !strings.Contains(body, `"dan@example.com": "2020-01-31T23:59:59Z"`) {
		t.Fatalf("share: %d %s", code, body)
	}
	// Bob reads it in the browser but does not download it; Carol, an editor, does.
	if code, body := call(t, "GET", e.url+"/d/1", bob, "", nil); code != http.StatusOK || !strings.Contains(body, `"confidential":true`) {
		t.Fatalf("bob opens: %d", code)
	}
	for _, p := range []string{"/d/1/raw", "/api/decks/1/source"} {
		if code, _ := call(t, "GET", e.url+p, bob, "", nil); code != http.StatusForbidden {
			t.Errorf("bob downloads %s: %d", p, code)
		}
		if code, _ := call(t, "GET", e.url+p, carol, "", nil); code != http.StatusOK {
			t.Errorf("carol downloads %s: %d", p, code)
		}
	}
	// Dan's access has ended.
	if code, _ := call(t, "GET", api+"/1", dan, "", nil); code != http.StatusNotFound {
		t.Fatalf("expired member: %d", code)
	}
	// Viewers do not see the end dates of others.
	if _, body := call(t, "GET", api+"/1/sharing", bob, "", nil); strings.Contains(body, "memberUntil") {
		t.Fatalf("bob sees the sharing: %s", body)
	}
}

func TestDeleteAndExpiry(t *testing.T) {
	e := newAuthServer(t)
	api := e.url + "/api/decks"
	alice, bob, root := e.token(t, "alice@example.com", "Alice"), e.token(t, "bob@example.com", "Bob"), e.token(t, "root@example.com", "Root")
	for _, url := range []string{api, api + "/1/versions", api + "/1/versions", api} {
		if code, body := publishAs(t, url, alice); code != http.StatusCreated {
			t.Fatalf("publish: %d %s", code, body)
		}
	}
	if code, _ := call(t, "PUT", api+"/1/sharing", alice, "application/json", strings.NewReader(`{"members":{"bob@example.com":"commenter"}}`)); code != http.StatusOK {
		t.Fatal("share")
	}
	json := "application/json"
	_, _ = call(t, "POST", api+"/1/comments", bob, json, strings.NewReader(`{"version":1,"slide":"intro","body":"bob's"}`))
	_, _ = call(t, "POST", api+"/1/comments", alice, json, strings.NewReader(`{"version":1,"slide":"intro","body":"alice's"}`))

	// Comments: their author or the owner.
	if code, _ := call(t, "DELETE", api+"/1/comments/2", bob, "", nil); code != http.StatusForbidden {
		t.Fatalf("bob deletes alice's comment: %d", code)
	}
	if code, _ := call(t, "DELETE", api+"/1/comments/1", bob, "", nil); code != http.StatusOK {
		t.Fatalf("bob deletes his comment: %d", code)
	}
	if code, _ := call(t, "DELETE", api+"/1/comments/2", alice, "", nil); code != http.StatusOK {
		t.Fatalf("owner deletes a comment: %d", code)
	}
	// Versions: the owner.
	if code, _ := call(t, "DELETE", api+"/1/versions/2", bob, "", nil); code != http.StatusForbidden {
		t.Fatalf("bob deletes a version: %d", code)
	}
	if code, body := call(t, "DELETE", api+"/1/versions/2", alice, "", nil); code != http.StatusOK || strings.Contains(body, `"number": 2`) {
		t.Fatalf("delete version: %d %s", code, body)
	}
	if code, _ := call(t, "GET", e.url+"/d/1/v/2", alice, "", nil); code == http.StatusOK {
		t.Fatal("deleted version still served")
	}
	// The deck: its owner or an admin, never a member.
	if code, _ := call(t, "DELETE", api+"/1", bob, "", nil); code != http.StatusNotFound {
		t.Fatalf("bob deletes the deck: %d", code)
	}
	if code, _ := call(t, "DELETE", api+"/1", alice, "", nil); code != http.StatusOK {
		t.Fatalf("delete deck: %d", code)
	}
	if code, _ := call(t, "GET", api+"/1", alice, "", nil); code != http.StatusNotFound {
		t.Fatalf("deleted deck: %d", code)
	}
	if code, _ := call(t, "DELETE", api+"/2", root, "", nil); code != http.StatusOK {
		t.Fatalf("admin deletes a deck: %d", code)
	}
	if log := e.audit.String(); strings.Count(log, `"action":"deck.delete"`) != 2 || !strings.Contains(log, `"action":"deck.version.delete"`) || !strings.Contains(log, `"action":"deck.comment.delete"`) {
		t.Fatalf("audit log: %s", log)
	}

	// Expiry.
	if code, _ := publishAs(t, api, alice); code != http.StatusCreated {
		t.Fatal("publish")
	}
	if code, _ := call(t, "PUT", api+"/3/sharing", alice, json, strings.NewReader(`{"members":{},"expiresAt":"2020-01-01"}`)); code != http.StatusBadRequest {
		t.Fatalf("expiry in the past: %d", code)
	}
	day := time.Now().AddDate(0, 0, 2).Format(time.DateOnly)
	if code, body := call(t, "PUT", api+"/3/sharing", alice, json, strings.NewReader(`{"members":{},"expiresAt":"`+day+`"}`)); code != http.StatusOK || !strings.Contains(body, day) {
		t.Fatalf("expiry: %d %s", code, body)
	}
	if n := e.srv.DeleteExpired(context.Background(), time.Now()); n != 0 {
		t.Fatalf("deleted before its day: %d", n)
	}
	if n := e.srv.DeleteExpired(context.Background(), time.Now().AddDate(0, 0, 3)); n != 1 {
		t.Fatalf("expired: %d", n)
	}
	if code, _ := call(t, "GET", api+"/3", alice, "", nil); code != http.StatusNotFound {
		t.Fatalf("expired deck: %d", code)
	}
}
