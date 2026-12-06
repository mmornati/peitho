package notify

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

type sink struct {
	mu     sync.Mutex
	bodies [][]byte
	sigs   []string
	fail   int // answer 500 to the first fail requests
}

func (s *sink) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fail > 0 {
		s.fail--
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	s.bodies = append(s.bodies, b)
	s.sigs = append(s.sigs, r.Header.Get("X-Peitho-Signature"))
}

func TestJSONWebhookIsSignedAndRetried(t *testing.T) {
	s := &sink{fail: 1}
	srv := httptest.NewServer(s)
	defer srv.Close()
	w, err := NewWebhooks(Options{BaseURL: "https://slides.example.com/", URLs: []string{srv.URL + "/hook"}, Secret: "k"})
	if err != nil {
		t.Fatal(err)
	}
	w.retry = time.Millisecond
	w.Notify(Event{Kind: KindReply, DeckID: 7, DeckTitle: "Q3", CommentID: 2, Author: "Claude for Alice", Agent: true, Body: "Done"})
	w.Close()
	if len(s.bodies) != 1 {
		t.Fatalf("%d deliveries, want 1", len(s.bodies))
	}
	var e Event
	if err := json.Unmarshal(s.bodies[0], &e); err != nil {
		t.Fatal(err)
	}
	if e.URL != "https://slides.example.com/d/7" || !e.Agent || e.CommentID != 2 || e.Time.IsZero() {
		t.Errorf("event = %+v", e)
	}
	if want := "sha256=" + Sign([]byte("k"), s.bodies[0]); s.sigs[0] != want {
		t.Errorf("signature %q, want %q", s.sigs[0], want)
	}
}

func TestGivesUpAfterThreeAttempts(t *testing.T) {
	s := &sink{fail: 10}
	srv := httptest.NewServer(s)
	defer srv.Close()
	w, err := NewWebhooks(Options{URLs: []string{srv.URL}})
	if err != nil {
		t.Fatal(err)
	}
	w.retry = time.Millisecond
	w.Notify(Event{Kind: KindComment, DeckID: 1})
	w.Close()
	if s.fail != 7 || len(s.bodies) != 0 {
		t.Errorf("fail left %d, deliveries %d", s.fail, len(s.bodies))
	}
}

func TestFormats(t *testing.T) {
	for raw, want := range map[string]string{
		"https://hooks.slack.com/services/T/B/x":           FormatSlack,
		"https://chat.googleapis.com/v1/spaces/A/messages": FormatGoogleChat,
		"https://ci.example.com/peitho":                    FormatJSON,
	} {
		u, _ := url.Parse(raw)
		if got := formatOf(u); got != want {
			t.Errorf("%s: %s, want %s", raw, got, want)
		}
	}
	b, err := payload(FormatSlack, Event{Kind: KindComment, URL: "https://s/d/1", DeckTitle: "A <b> & c", Slide: "cover", Author: "Bob", Body: "Too long\nsecond line"})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]string
	_ = json.Unmarshal(b, &m)
	want := "💬 *Bob* commented on slide cover of <https://s/d/1|A &lt;b&gt; &amp; c>\n> Too long\n> second line"
	if m["text"] != want {
		t.Errorf("text =\n%s\nwant\n%s", m["text"], want)
	}
}

func TestVersionLinksToItsDiff(t *testing.T) {
	s := &sink{}
	srv := httptest.NewServer(s)
	defer srv.Close()
	w, err := NewWebhooks(Options{BaseURL: "https://slides.example.com", URLs: []string{srv.URL}})
	if err != nil {
		t.Fatal(err)
	}
	w.Notify(Event{Kind: KindVersion, DeckID: 7, Version: 1})
	w.Notify(Event{Kind: KindVersion, DeckID: 7, Version: 3, Changes: "1 slide changed: intro"})
	w.Close()
	var got []Event
	for _, b := range s.bodies {
		var e Event
		if err := json.Unmarshal(b, &e); err != nil {
			t.Fatal(err)
		}
		got = append(got, e)
	}
	if len(got) != 2 || got[0].DiffURL != "" || got[1].DiffURL != "https://slides.example.com/d/7/diff?from=2&to=3" || got[1].Changes != "1 slide changed: intro" {
		t.Errorf("events = %+v", got)
	}
}

func TestTexts(t *testing.T) {
	for _, c := range []struct {
		e    Event
		want string
	}{
		{Event{Kind: KindReply, CommentID: 3, Author: "Claude", Agent: true, URL: "u", DeckTitle: "D"}, "↩️ *Claude (agent)* replied to comment #3 of <u|D>"},
		{Event{Kind: KindStatus, CommentID: 3, Author: "Ann", Status: "resolved", URL: "u", DeckTitle: "D"}, "✅ *Ann* resolved comment #3 of <u|D>"},
		{Event{Kind: KindStatus, CommentID: 3, Author: "Ann", Status: "open", URL: "u", DeckTitle: "D"}, "✅ *Ann* reopened comment #3 of <u|D>"},
		{Event{Kind: KindVersion, Version: 4, Author: "Ann", URL: "u", DeckTitle: "D"}, "🆕 *Ann* published version 4 of <u|D>"},
		{Event{Kind: KindVersion, Version: 4, Author: "Ann", URL: "u", DeckTitle: "D", DiffURL: "x"}, "🆕 *Ann* published version 4 of <u|D>\n<x|See the changes>"},
		{Event{Kind: KindVersion, Version: 4, Author: "Ann", URL: "u", DeckTitle: "D", DiffURL: "x", Changes: "1 slide changed: a<b", Body: "Fix"}, "🆕 *Ann* published version 4 of <u|D>\n1 slide changed: a&lt;b · <x|see the changes>\n> Fix"},
	} {
		if got := Text(c.e); got != c.want {
			t.Errorf("Text = %q, want %q", got, c.want)
		}
	}
	long := strings.Repeat("é", 400)
	if got := Text(Event{Kind: KindComment, Body: long}); !strings.HasSuffix(got, strings.Repeat("é", 300)+"…") {
		t.Error("long bodies are not truncated")
	}
}

func TestRejectsBadURLs(t *testing.T) {
	for _, raw := range []string{"ftp://x/y", "hooks.slack.com/x", "", "https://"} {
		if _, err := NewWebhooks(Options{URLs: []string{raw}}); err == nil {
			t.Errorf("%q accepted", raw)
		}
	}
	_, err := NewWebhooks(Options{URLs: []string{"ftp://x/secret-token"}})
	if err == nil || strings.Contains(err.Error(), "secret-token") {
		t.Errorf("error leaks the URL: %v", err)
	}
}

func TestMinimalWebhooksAndQuietDecks(t *testing.T) {
	s := &sink{}
	srv := httptest.NewServer(s)
	defer srv.Close()
	w, err := NewWebhooks(Options{BaseURL: "https://slides.example.com", URLs: []string{srv.URL + "/hook"}, Content: ContentMinimal})
	if err != nil {
		t.Fatal(err)
	}
	w.Notify(Event{Kind: KindComment, DeckID: 7, DeckTitle: "Layoffs 2027", CommentID: 2, Slide: "names", Author: "Dana HR", Body: "Move Bob to the list"})
	w.Notify(Event{Kind: KindComment, DeckID: 8, DeckTitle: "Quiet", Body: "secret", NoChannels: true})
	w.Close()
	if len(s.bodies) != 1 {
		t.Fatalf("%d deliveries, want 1 (the quiet deck sends nothing)", len(s.bodies))
	}
	body := string(s.bodies[0])
	for _, leak := range []string{"Layoffs", "names", "Dana", "Bob"} {
		if strings.Contains(body, leak) {
			t.Errorf("minimal payload carries %q: %s", leak, body)
		}
	}
	var e Event
	if err := json.Unmarshal(s.bodies[0], &e); err != nil || e.URL != "https://slides.example.com/d/7" || e.CommentID != 2 {
		t.Errorf("event = %+v, %v", e, err)
	}
	if got := Text(Minimal(Event{Kind: KindComment, DeckID: 7, URL: "https://s/d/7", DeckTitle: "Layoffs", Author: "Dana", Body: "x"})); got != "💬 *Someone* commented of <https://s/d/7|deck 7>" {
		t.Errorf("minimal text = %q", got)
	}
}

func TestJSONWebhooksMustBeSigned(t *testing.T) {
	o := Options{URLs: []string{"https://hooks.slack.com/services/x", "https://receiver.example/peitho"}, RequireSignature: true}
	if _, err := NewWebhooks(o); err == nil || !strings.Contains(err.Error(), "PEITHO_WEBHOOK_SECRET") || strings.Contains(err.Error(), "/peitho") {
		t.Fatalf("unsigned JSON webhook: %v", err)
	}
	o.Secret = "s3cret"
	w, err := NewWebhooks(o)
	if err != nil {
		t.Fatal(err)
	}
	w.Close()
	// Slack and Google Chat check their own URLs: no secret needed.
	w, err = NewWebhooks(Options{URLs: []string{"https://hooks.slack.com/services/x"}, RequireSignature: true})
	if err != nil {
		t.Fatal(err)
	}
	w.Close()
}
