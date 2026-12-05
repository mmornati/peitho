package server

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

// sse reads Server-Sent Events from a stream.
type sse struct {
	r *bufio.Reader
}

func (s *sse) next(t *testing.T, want string) string {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	typ := ""
	for time.Now().Before(deadline) {
		line, err := s.r.ReadString('\n')
		if err != nil {
			t.Fatalf("stream ended waiting for %s: %v", want, err)
		}
		line = strings.TrimRight(line, "\n")
		switch {
		case strings.HasPrefix(line, "event: "):
			typ = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: ") && typ == want:
			return strings.TrimPrefix(line, "data: ")
		}
	}
	t.Fatalf("no %s event", want)
	return ""
}

func TestLiveEvents(t *testing.T) {
	ts := newServer(t)
	publishZip(t, ts.URL+"/api/decks", map[string][]byte{"slides.md": []byte(deckMD)}).Body.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/decks/1/live", nil)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if ct := res.Header.Get("Content-Type"); res.StatusCode != 200 || ct != "text/event-stream" {
		t.Fatalf("%d %s", res.StatusCode, ct)
	}
	s := &sse{bufio.NewReader(res.Body)}
	if got := s.next(t, "presence"); got != "[]" {
		t.Fatalf("first presence: %s", got)
	}

	post := func(path, body string) map[string]any {
		t.Helper()
		r, err := http.Post(ts.URL+"/api/decks/1"+path, "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Body.Close() }()
		var out map[string]any
		_ = json.NewDecoder(r.Body).Decode(&out)
		if r.StatusCode >= 300 {
			t.Fatalf("%s: %d %v", path, r.StatusCode, out)
		}
		return out
	}

	me := post("/presence", `{"id":"tab-0001-abcd","slide":"next","name":"Ann"}`)
	got := s.next(t, "presence")
	if !strings.Contains(got, `"name":"Ann"`) || !strings.Contains(got, `"slide":"next"`) || !strings.Contains(got, `"id":"`+me["id"].(string)+`"`) || strings.Contains(got, "tab-0001") {
		t.Fatalf("presence %s (mine %v)", got, me)
	}

	post("/comments", `{"version":1,"slide":"intro","sid":"intro.h1","body":"Live typo","author":"Bob"}`)
	if got := s.next(t, "comment"); !strings.Contains(got, `"body":"Live typo"`) || !strings.Contains(got, `"author":"Bob"`) {
		t.Fatalf("comment %s", got)
	}
	post("/edits", `{"version":1,"slide":"intro","sid":"intro.h1","before":"Hello","after":"Hi","author":"Bob"}`)
	if got := s.next(t, "edit"); !strings.Contains(got, `"after":"Hi"`) {
		t.Fatalf("edit %s", got)
	}
	publishZip(t, ts.URL+"/api/decks/1/versions", map[string][]byte{"slides.md": []byte(deckMD + "\nMore\n")}).Body.Close()
	if got := s.next(t, "version"); !strings.Contains(got, `"version":2`) {
		t.Fatalf("version %s", got)
	}

	r, _ := http.Post(ts.URL+"/api/decks/1/presence", "application/json", strings.NewReader(`{"id":"tab-0001-abcd","leave":true}`))
	_ = r.Body.Close()
	if got := s.next(t, "presence"); got != "[]" {
		t.Fatalf("after leave: %s", got)
	}
	for _, bad := range []string{`{"id":"x","slide":"a"}`, `{"id":"../../etc","slide":"a"}`, `{"id":"tab-0001-abcd","slide":"` + strings.Repeat("s", 201) + `"}`} {
		r, _ := http.Post(ts.URL+"/api/decks/1/presence", "application/json", strings.NewReader(bad))
		_ = r.Body.Close()
		if r.StatusCode != http.StatusBadRequest {
			t.Errorf("%s: %d", bad, r.StatusCode)
		}
	}
	r, _ = http.Get(ts.URL + "/api/decks/9/live")
	_ = r.Body.Close()
	if r.StatusCode != http.StatusNotFound {
		t.Fatalf("unknown deck: %d", r.StatusCode)
	}
}
