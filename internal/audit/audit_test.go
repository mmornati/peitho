package audit

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/mmornati/peitho/internal/access"
)

type blobs struct {
	mu sync.Mutex
	m  map[string][]byte
}

func (b *blobs) Blob(key string) ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.m[key], nil
}

func (b *blobs) UpdateBlob(key string, fn func([]byte) ([]byte, error)) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	out, err := fn(b.m[key])
	if err == nil {
		b.m[key] = out
	}
	return err
}

func TestRecord(t *testing.T) {
	var out bytes.Buffer
	l := New(Options{Out: &out, Blobs: &blobs{m: map[string][]byte{}}})
	ctx := WithIP(access.WithUser(context.Background(), &access.User{Email: "ann@example.com", Via: "browser"}), "198.51.100.7")
	for i := range maxDeckActivity + 5 {
		l.Record(ctx, Event{Action: DeckView, Deck: 3, Version: i + 1})
	}
	l.Record(ctx, Event{Action: SignIn, Outcome: OutcomeDenied, Detail: "line\nbreak"})
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != maxDeckActivity+6 {
		t.Fatalf("%d lines", len(lines))
	}
	var e Event
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &e); err != nil {
		t.Fatal(err)
	}
	if e.Actor != "ann@example.com" || e.Via != "browser" || e.IP != "198.51.100.7" || e.Outcome != OutcomeDenied || e.Detail != "line break" || e.Time.IsZero() {
		t.Fatalf("event: %+v", e)
	}
	events, err := l.Activity(3)
	if err != nil || len(events) != maxDeckActivity || events[0].Version != maxDeckActivity+5 {
		t.Fatalf("activity: %v %d %+v", err, len(events), events[0])
	}
	if ev, _ := l.Activity(4); len(ev) != 0 {
		t.Fatal("activity of another deck")
	}
	var nilLog *Log
	nilLog.Record(ctx, Event{Action: DeckView}) // no-op
	if _, err := nilLog.Activity(3); !errors.Is(err, ErrNoActivity) {
		t.Fatal(err)
	}
}

func TestRecordToTheServerLog(t *testing.T) {
	var out bytes.Buffer
	l := New(Options{Log: slog.New(slog.NewTextHandler(&out, nil))})
	l.Record(context.Background(), Event{Action: SignIn, Target: "a@example.com\nlevel=ERROR msg=forged"})
	if s := out.String(); strings.Count(s, "\n") != 1 || !strings.Contains(s, "msg=audit") {
		t.Fatalf("log: %q", s)
	}
}
