package live

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/mmornati/peitho/internal/notify"
)

func next(t *testing.T, c <-chan Message) Message {
	t.Helper()
	select {
	case m := <-c:
		return m
	case <-time.After(time.Second):
		t.Fatal("no message")
		return Message{}
	}
}

func names(t *testing.T, m Message) []string {
	t.Helper()
	if m.Type != "presence" {
		t.Fatalf("got %s, want presence", m.Type)
	}
	var ps []Presence
	if err := json.Unmarshal(m.Data, &ps); err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, p := range ps {
		out = append(out, p.Name+"@"+p.Slide)
	}
	return out
}

func TestHub(t *testing.T) {
	h := New()
	defer h.Close()
	now := time.Unix(1000, 0)
	h.now = func() time.Time { return now }

	a, cancelA, ok := h.Subscribe(1)
	if !ok {
		t.Fatal("subscribe")
	}
	if got := names(t, next(t, a)); len(got) != 0 {
		t.Fatalf("empty deck: %v", got)
	}
	other, cancelOther, _ := h.Subscribe(2)
	defer cancelOther()
	next(t, other)

	h.Touch(1, "k-ann", Presence{ID: "ann", Name: "Ann", Slide: "intro"})
	if got := names(t, next(t, a)); len(got) != 1 || got[0] != "Ann@intro" {
		t.Fatalf("after touch: %v", got)
	}
	// The same slide again changes nothing: no message.
	h.Touch(1, "k-ann", Presence{ID: "ann", Name: "Ann", Slide: "intro"})
	h.Touch(1, "k-bob", Presence{ID: "bob", Name: "Bob", Slide: "next"})
	if got := names(t, next(t, a)); len(got) != 2 || got[1] != "Bob@next" {
		t.Fatalf("after bob: %v", got)
	}

	h.Notify(notify.Event{Kind: notify.KindComment, DeckID: 1, Author: "Bob", Body: "Typo", Recipients: []string{"ann@example.com"}})
	m := next(t, a)
	var e map[string]any
	_ = json.Unmarshal(m.Data, &e)
	if m.Type != "comment" || e["body"] != "Typo" || e["recipients"] != nil {
		t.Fatalf("event %s %s", m.Type, m.Data)
	}

	// Ann's tab goes quiet; Bob's keeps touching.
	now = now.Add(PresenceTTL - time.Second)
	h.Touch(1, "k-bob", Presence{ID: "bob", Name: "Bob", Slide: "next"})
	now = now.Add(2 * time.Second)
	h.Expire()
	if got := names(t, next(t, a)); len(got) != 1 || got[0] != "Bob@next" {
		t.Fatalf("after expiry: %v", got)
	}
	h.Leave(1, "k-bob")
	if got := names(t, next(t, a)); len(got) != 0 {
		t.Fatalf("after leave: %v", got)
	}
	h.Leave(1, "unknown")

	select {
	case m := <-other:
		t.Fatalf("deck 2 heard %s", m.Type)
	default:
	}
	cancelA()
	cancelA()
	h.Close()
	if _, open := <-other; open {
		t.Fatal("Close left a stream open")
	}
	if _, _, ok := h.Subscribe(1); ok {
		t.Fatal("subscribed after Close")
	}
}

func TestHubLimits(t *testing.T) {
	h := New()
	defer h.Close()
	for i := range MaxSubscribers {
		if _, _, ok := h.Subscribe(1); !ok {
			t.Fatalf("subscriber %d refused", i)
		}
	}
	if _, _, ok := h.Subscribe(1); ok {
		t.Fatal("too many subscribers accepted")
	}
	for i := range MaxPresent {
		if !h.Touch(3, string(rune('a'+i%26))+string(rune('a'+i/26)), Presence{Name: "x"}) {
			t.Fatalf("presence %d refused", i)
		}
	}
	if h.Touch(3, "one-more", Presence{Name: "x"}) {
		t.Fatal("too many present accepted")
	}
	if len(h.Present(3)) != MaxPresent {
		t.Fatal("count")
	}
	// A slow subscriber misses messages instead of blocking everyone.
	for range queueSize * 2 {
		h.Publish(1, "edit", map[string]int{"id": 1})
	}
}
