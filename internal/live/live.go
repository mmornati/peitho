// Package live keeps the people looking at a deck in sync: what happens on
// the deck (comments, replies, edits, versions) and who is there, on which
// slide. The review server streams it to the review widget with
// Server-Sent Events. The state lives in memory: with several instances
// behind a load balancer, people only see those on the same instance (the
// widget still polls, so comments always arrive).
package live

import (
	"encoding/json"
	"sort"
	"sync"
	"time"

	"github.com/mmornati/peitho/internal/notify"
)

// Limits that keep a misbehaving client from exhausting the server.
const (
	MaxSubscribers = 200 // per deck
	MaxPresent     = 100 // per deck
	PresenceTTL    = 45 * time.Second
	queueSize      = 32
)

// Message is one Server-Sent Event: a type and a JSON payload.
type Message struct {
	Type string
	Data json.RawMessage
}

// Presence is someone looking at a deck, in one browser tab.
type Presence struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Slide string `json:"slide"`
	seen  time.Time
}

// Hub fans events out to the subscribers of each deck.
type Hub struct {
	mu       sync.Mutex
	subs     map[int]map[chan Message]struct{}
	presence map[int]map[string]*Presence
	now      func() time.Time
	stop     chan struct{}
	once     sync.Once
	closed   bool
}

// New starts a hub. Close stops its sweeper.
func New() *Hub {
	h := &Hub{
		subs: map[int]map[chan Message]struct{}{}, presence: map[int]map[string]*Presence{},
		now: time.Now, stop: make(chan struct{}),
	}
	go h.sweep()
	return h
}

// Close stops the hub and ends every subscription, so that streams end
// when the server shuts down.
func (h *Hub) Close() {
	h.once.Do(func() {
		close(h.stop)
		h.mu.Lock()
		defer h.mu.Unlock()
		for deck, subs := range h.subs {
			for c := range subs {
				close(c)
			}
			delete(h.subs, deck)
		}
		h.closed = true
	})
}

// Subscribe returns the events of a deck, starting with who is there. Call
// cancel when done. ok is false when the deck has too many subscribers.
func (h *Hub) Subscribe(deck int) (events <-chan Message, cancel func(), ok bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed || len(h.subs[deck]) >= MaxSubscribers {
		return nil, nil, false
	}
	c := make(chan Message, queueSize)
	if h.subs[deck] == nil {
		h.subs[deck] = map[chan Message]struct{}{}
	}
	h.subs[deck][c] = struct{}{}
	c <- h.presenceLocked(deck)
	return c, func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		if _, ok := h.subs[deck][c]; ok {
			delete(h.subs[deck], c)
			close(c)
			if len(h.subs[deck]) == 0 {
				delete(h.subs, deck)
			}
		}
	}, true
}

// Publish sends a message to every subscriber of a deck. A subscriber that
// does not keep up misses it (the widget catches up by polling).
func (h *Hub) Publish(deck int, typ string, data any) {
	b, err := json.Marshal(data)
	if err != nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.publishLocked(deck, Message{Type: typ, Data: b})
}

func (h *Hub) publishLocked(deck int, m Message) {
	for c := range h.subs[deck] {
		select {
		case c <- m:
		default:
		}
	}
}

// Notify implements notify.Notifier: review events go to the deck's
// subscribers, without the recipients' addresses.
func (h *Hub) Notify(e notify.Event) {
	if e.Kind == notify.KindEmergency || e.Kind == notify.KindOwner {
		return // for the owner only, by email
	}
	e.Recipients = nil
	if e.Time.IsZero() {
		e.Time = h.now().UTC()
	}
	h.Publish(e.DeckID, e.Kind, e)
}

// Touch records that someone is on a slide of a deck, and tells the others
// when it changes. key identifies the browser tab and is never shown;
// p.ID is the public identifier the others see. It returns false when the
// deck is full.
func (h *Hub) Touch(deck int, key string, p Presence) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	m := h.presence[deck]
	if m == nil {
		m = map[string]*Presence{}
		h.presence[deck] = m
	}
	old, known := m[key]
	if !known && len(m) >= MaxPresent {
		return false
	}
	p.seen = h.now()
	m[key] = &p
	if !known || old.Slide != p.Slide || old.Name != p.Name {
		h.publishLocked(deck, h.presenceLocked(deck))
	}
	return true
}

// Leave forgets a browser tab.
func (h *Hub) Leave(deck int, key string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, ok := h.presence[deck][key]; ok {
		delete(h.presence[deck], key)
		if len(h.presence[deck]) == 0 {
			delete(h.presence, deck)
		}
		h.publishLocked(deck, h.presenceLocked(deck))
	}
}

// Present lists who is on a deck, by name.
func (h *Hub) Present(deck int) []Presence {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.listLocked(deck)
}

func (h *Hub) listLocked(deck int) []Presence {
	out := make([]Presence, 0, len(h.presence[deck]))
	for _, p := range h.presence[deck] {
		out = append(out, *p)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].ID < out[j].ID
	})
	return out
}

func (h *Hub) presenceLocked(deck int) Message {
	b, _ := json.Marshal(h.listLocked(deck))
	return Message{Type: "presence", Data: b}
}

// Expire forgets the tabs not seen for PresenceTTL (closed without saying
// goodbye, computer asleep).
func (h *Hub) Expire() {
	h.mu.Lock()
	defer h.mu.Unlock()
	limit := h.now().Add(-PresenceTTL)
	for deck, m := range h.presence {
		changed := false
		for id, p := range m {
			if p.seen.Before(limit) {
				delete(m, id)
				changed = true
			}
		}
		if len(m) == 0 {
			delete(h.presence, deck)
		}
		if changed {
			h.publishLocked(deck, h.presenceLocked(deck))
		}
	}
}

func (h *Hub) sweep() {
	t := time.NewTicker(10 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-h.stop:
			return
		case <-t.C:
			h.Expire()
		}
	}
}
