// Package audit records who did what on the server: sign-ins, decks opened
// and downloaded, publications, sharing changes, administrator actions and
// tokens. Each event is one JSON line, for a SIEM (Splunk, Elastic,
// Sentinel...), and the events of a deck are also kept with the deck so that
// its owner can see its activity.
package audit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/mmornati/peitho/internal/access"
)

// Actions.
const (
	SignIn          = "auth.signin"           // a browser session opened (or refused)
	SignOut         = "auth.signout"          // a browser session closed
	TokenIssued     = "auth.token.issue"      //nolint:gosec // G101: an action name // a CLI token or an OAuth grant
	TokenRevoked    = "auth.token.revoke"     //nolint:gosec // G101: an action name // a token revoked by its holder
	UserRevoked     = "admin.user.revoke"     // every session and token of a person revoked
	IdentityUnlink  = "admin.identity.unlink" // the account bound to an email forgotten
	DeckView        = "deck.view"             // the deck opened in the review page
	DeckDownload    = "deck.download"         // the built HTML downloaded
	DeckSource      = "deck.source"           // the source downloaded
	DeckPublish     = "deck.publish"          // a new deck or version
	DeckShare       = "deck.share"            // sharing changed
	DeckOwner       = "admin.deck.owner"      // ownership moved by an administrator
	DeckEmergency   = "admin.deck.emergency"  // an administrator opened a deck's content
	ActivityViewed  = "deck.activity"         // the activity of a deck read
	DeckDelete      = "deck.delete"           // a deck deleted (by its owner, an admin or its expiry)
	VersionDelete   = "deck.version.delete"   // a version deleted
	CommentDelete   = "deck.comment.delete"   // a comment thread deleted
	OutcomeOK       = "ok"
	OutcomeDenied   = "denied"
	OutcomeFailed   = "failed"
	maxDeckActivity = 500
)

// Event is one line of the audit log.
type Event struct {
	Time    time.Time `json:"time"`
	Action  string    `json:"action"`
	Outcome string    `json:"outcome"`
	Actor   string    `json:"actor,omitempty"` // email of the person who acted
	Via     string    `json:"via,omitempty"`   // browser, cli or mcp
	IP      string    `json:"ip,omitempty"`
	Deck    int       `json:"deck,omitempty"`
	Version int       `json:"version,omitempty"`
	Target  string    `json:"target,omitempty"` // the other person concerned
	Detail  string    `json:"detail,omitempty"`
}

// BlobStore keeps the activity of each deck (the deck store implements it).
type BlobStore interface {
	Blob(key string) ([]byte, error)
	UpdateBlob(key string, fn func(old []byte) ([]byte, error)) error
}

// Options configures the audit log.
type Options struct {
	// Out receives one JSON line per event. Nil: events go to Log.
	Out io.Writer
	// Log receives the events when Out is nil.
	Log *slog.Logger
	// Blobs keeps the last events of each deck for its owner. Nil: none.
	Blobs BlobStore
}

// Log records events. A nil *Log records nothing.
type Log struct {
	out   io.Writer
	log   *slog.Logger
	blobs BlobStore
	now   func() time.Time
	mu    sync.Mutex
}

// New creates an audit log.
func New(o Options) *Log {
	l := &Log{out: o.Out, log: o.Log, blobs: o.Blobs, now: func() time.Time { return time.Now().UTC() }}
	if l.log == nil {
		l.log = slog.Default()
	}
	return l
}

// Record writes an event. The person, the channel and the address are taken
// from ctx when the event does not name them.
func (l *Log) Record(ctx context.Context, e Event) {
	if l == nil {
		return
	}
	if e.Time.IsZero() {
		e.Time = l.now()
	}
	if e.Outcome == "" {
		e.Outcome = OutcomeOK
	}
	if u := access.FromContext(ctx); u != nil {
		if e.Actor == "" {
			e.Actor = u.Email
		}
		if e.Via == "" {
			e.Via = u.Via
		}
	}
	if e.IP == "" {
		e.IP = IP(ctx)
	}
	e.Detail = clip(e.Detail, 300)
	l.write(e)
	if e.Deck > 0 && l.blobs != nil && e.Action != DeckDelete { // a deleted deck keeps no activity
		if err := l.keep(e); err != nil {
			l.log.Warn("audit: deck activity not kept", "deck", e.Deck, "err", err)
		}
	}
}

func (l *Log) write(e Event) {
	if l.out == nil {
		// Values come from requests: no line break may forge a log entry.
		l.log.Info("audit", "action", oneLine(e.Action), "outcome", oneLine(e.Outcome), "actor", oneLine(e.Actor), "via", oneLine(e.Via),
			"ip", oneLine(e.IP), "deck", e.Deck, "version", e.Version, "target", oneLine(e.Target), "detail", oneLine(e.Detail))
		return
	}
	b, err := json.Marshal(e)
	if err != nil {
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if _, err := l.out.Write(append(b, '\n')); err != nil {
		l.log.Error("audit log write failed", "err", err)
	}
}

func deckKey(id int) string { return fmt.Sprintf("auth/activity/deck-%d.json", id) }

func (l *Log) keep(e Event) error {
	return l.blobs.UpdateBlob(deckKey(e.Deck), func(old []byte) ([]byte, error) {
		var events []Event
		if len(old) > 0 {
			if err := json.Unmarshal(old, &events); err != nil {
				events = nil // start again rather than lose every new event
			}
		}
		events = append(events, e)
		if len(events) > maxDeckActivity {
			events = events[len(events)-maxDeckActivity:]
		}
		return json.Marshal(events)
	})
}

// ErrNoActivity tells that the activity of decks is not kept.
var ErrNoActivity = errors.New("deck activity is not kept on this server")

// Activity returns the last events of a deck, most recent first.
func (l *Log) Activity(deck int) ([]Event, error) {
	if l == nil || l.blobs == nil {
		return nil, ErrNoActivity
	}
	b, err := l.blobs.Blob(deckKey(deck))
	if err != nil || len(b) == 0 {
		return []Event{}, nil //nolint:nilerr // no activity yet
	}
	var events []Event
	if err := json.Unmarshal(b, &events); err != nil {
		return nil, err
	}
	for i, j := 0, len(events)-1; i < j; i, j = i+1, j-1 {
		events[i], events[j] = events[j], events[i]
	}
	return events, nil
}

type ipKey struct{}

// WithIP returns a context carrying the address of the client.
func WithIP(ctx context.Context, ip string) context.Context {
	return context.WithValue(ctx, ipKey{}, ip)
}

// IP returns the address of the client stored in ctx.
func IP(ctx context.Context) string {
	ip, _ := ctx.Value(ipKey{}).(string)
	return ip
}

// oneLine removes line breaks.
func oneLine(s string) string {
	s = strings.ReplaceAll(s, "\n", "")
	return strings.ReplaceAll(s, "\r", "")
}

func clip(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' {
			return ' '
		}
		return r
	}, s)
	if len(s) <= n {
		return s
	}
	return s[:n]
}
