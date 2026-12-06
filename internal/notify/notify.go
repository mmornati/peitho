// Package notify tells people what happens on decks: new comments, replies
// (from reviewers or agents), resolved comments and new versions. Events go
// to webhooks set by the server's administrator: Slack, Google Chat, or any
// endpoint that takes JSON.
package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// Event kinds.
const (
	KindComment = "comment" // a new comment
	KindReply   = "reply"   // a reply on a comment thread
	KindStatus  = "status"  // a comment resolved or reopened
	KindVersion = "version" // a new version of a deck
	// KindEmergency: an admin opened the deck's content (emails to its owner only).
	KindEmergency = "emergency"
	// KindOwner: an admin gave the deck to someone else (emails only).
	KindOwner = "owner"
)

// Event is something that happened on a deck.
type Event struct {
	Kind      string `json:"kind"`
	DeckID    int    `json:"deckId"`
	DeckTitle string `json:"deckTitle"`
	URL       string `json:"url"`
	Version   int    `json:"version,omitempty"`
	CommentID int    `json:"commentId,omitempty"`
	Slide     string `json:"slide,omitempty"`
	Author    string `json:"author"`
	Agent     bool   `json:"agent,omitempty"`
	Body      string `json:"body,omitempty"`
	Status    string `json:"status,omitempty"`
	// Changes sums up a new version ("3 slides changed: cover, chiffre, fin").
	Changes string `json:"changes,omitempty"`
	// DiffURL opens the changes of a new version against the previous one.
	DiffURL string    `json:"diffUrl,omitempty"`
	Time    time.Time `json:"time"`
	// Recipients are the emails of the people concerned (never the one who
	// acted), for personal notifications such as emails.
	Recipients []string `json:"-"`
	// NoChannels keeps the event out of webhooks: the owner of the deck
	// turned channel notifications off (emails and live streams still get it).
	NoChannels bool `json:"-"`
	// Confidential: emails tell what happened and link to the deck, without
	// the text of comments or the summary of changes.
	Confidential bool `json:"-"`
}

// What webhooks carry.
const (
	// ContentFull sends deck titles, authors, comment text and the summary
	// of changes.
	ContentFull = "full"
	// ContentMinimal sends only the kind of event, the deck number and links:
	// nothing of the deck reaches the chat service or the people in the
	// channel who cannot open it.
	ContentMinimal = "minimal"
)

// Multi sends every event to several notifiers.
type Multi []Notifier

// Notify implements Notifier.
func (m Multi) Notify(e Event) {
	for _, n := range m {
		n.Notify(e)
	}
}

// Notifier receives events. Notify must not block.
type Notifier interface {
	Notify(Event)
}

// Format of a webhook payload.
const (
	FormatSlack      = "slack"
	FormatGoogleChat = "googlechat"
	FormatJSON       = "json"
)

type target struct {
	url    string
	format string
}

// Webhooks posts events to webhook URLs, in the background, with retries.
type Webhooks struct {
	base    string
	targets []target
	secret  []byte
	minimal bool
	client  *http.Client
	log     *slog.Logger
	queue   chan Event
	wg      sync.WaitGroup
	retry   time.Duration
}

// Options configures webhooks.
type Options struct {
	BaseURL string   // public URL of the server, for links
	URLs    []string // webhook URLs; the format is guessed from the host
	Secret  string   // signs JSON payloads (X-Peitho-Signature)
	Content string   // ContentFull (default) or ContentMinimal
	// RequireSignature refuses JSON webhooks without a Secret: their
	// receivers could not tell Peitho's calls from forged ones.
	RequireSignature bool
	Client           *http.Client
	Log              *slog.Logger
}

// NewWebhooks checks the URLs and starts the sender. Call Close to flush.
func NewWebhooks(o Options) (*Webhooks, error) {
	w := &Webhooks{
		base: strings.TrimRight(o.BaseURL, "/"), secret: []byte(o.Secret), minimal: o.Content == ContentMinimal,
		client: o.Client, log: o.Log, queue: make(chan Event, 256), retry: 2 * time.Second,
	}
	if w.client == nil {
		w.client = &http.Client{Timeout: 10 * time.Second}
	}
	if w.log == nil {
		w.log = slog.New(slog.DiscardHandler)
	}
	for _, raw := range o.URLs {
		u, err := url.Parse(raw)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return nil, fmt.Errorf("invalid webhook URL (want http or https): %s", redact(raw))
		}
		t := target{url: raw, format: formatOf(u)}
		if t.format == FormatJSON && o.RequireSignature && o.Secret == "" {
			return nil, fmt.Errorf("the JSON webhook %s needs $PEITHO_WEBHOOK_SECRET, to sign its payloads (X-Peitho-Signature) so the receiver can reject forged calls; or pass --insecure-unsigned-webhooks", redact(raw))
		}
		w.targets = append(w.targets, t)
	}
	if len(w.targets) == 0 {
		return nil, errors.New("no webhook URL")
	}
	w.wg.Go(w.run)
	return w, nil
}

func formatOf(u *url.URL) string {
	switch strings.ToLower(u.Hostname()) {
	case "hooks.slack.com":
		return FormatSlack
	case "chat.googleapis.com":
		return FormatGoogleChat
	default:
		return FormatJSON
	}
}

// redact keeps the host of a webhook URL: the rest is a secret.
func redact(raw string) string {
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		return u.Scheme + "://" + u.Host + "/…"
	}
	return "(unparsable)"
}

// Notify queues an event; it drops it if the queue is full.
func (w *Webhooks) Notify(e Event) {
	if e.NoChannels {
		return
	}
	if w.minimal {
		e = Minimal(e)
	}
	if e.URL == "" && e.DeckID > 0 {
		e.URL = w.base + "/d/" + strconv.Itoa(e.DeckID)
	}
	if e.Kind == KindVersion && e.DiffURL == "" && e.DeckID > 0 && e.Version > 1 {
		e.DiffURL = fmt.Sprintf("%s/d/%d/diff?from=%d&to=%d", w.base, e.DeckID, e.Version-1, e.Version)
	}
	if e.Time.IsZero() {
		e.Time = time.Now().UTC()
	}
	select {
	case w.queue <- e:
	default:
		w.log.Warn("notification queue full, event dropped", "kind", e.Kind, "deck", e.DeckID)
	}
}

// Close sends what is queued and stops.
func (w *Webhooks) Close() {
	close(w.queue)
	w.wg.Wait()
}

func (w *Webhooks) run() {
	for e := range w.queue {
		for _, t := range w.targets {
			w.send(t, e)
		}
	}
}

func (w *Webhooks) send(t target, e Event) {
	body, err := payload(t.format, e)
	if err != nil {
		w.log.Error("notification payload", "err", err)
		return
	}
	delay := w.retry
	for attempt := 1; ; attempt++ {
		err = w.post(t, body)
		if err == nil {
			return
		}
		if attempt == 3 {
			w.log.Warn("webhook failed", "webhook", redact(t.url), "kind", e.Kind, "deck", e.DeckID, "err", err)
			return
		}
		time.Sleep(delay)
		delay *= 2
	}
}

func (w *Webhooks) post(t target, body []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	req.Header.Set("User-Agent", "peitho-webhooks")
	if t.format == FormatJSON && len(w.secret) > 0 {
		req.Header.Set("X-Peitho-Signature", "sha256="+Sign(w.secret, body))
	}
	res, err := w.client.Do(req) //nolint:gosec // G704: URLs come from the administrator's configuration
	if err != nil {
		// The error text holds the URL, which is a secret.
		var ue *url.Error
		if errors.As(err, &ue) {
			return ue.Err
		}
		return err
	}
	_ = res.Body.Close()
	if res.StatusCode >= 300 {
		return fmt.Errorf("status %d", res.StatusCode)
	}
	return nil
}

// Sign returns the hex HMAC-SHA256 of a payload, as sent in
// X-Peitho-Signature (prefixed with "sha256=").
func Sign(secret, body []byte) string {
	m := hmac.New(sha256.New, secret)
	m.Write(body)
	return hex.EncodeToString(m.Sum(nil))
}

func payload(format string, e Event) ([]byte, error) {
	switch format {
	case FormatSlack, FormatGoogleChat:
		// Both read <url|label> links and *bold* in "text".
		return json.Marshal(map[string]string{"text": Text(e)})
	default:
		return json.Marshal(e)
	}
}

// Minimal strips an event down to what says that something happened and
// where: no title, author, slide, text or summary of changes.
func Minimal(e Event) Event {
	return Event{
		Kind: e.Kind, DeckID: e.DeckID, URL: e.URL, Version: e.Version, CommentID: e.CommentID,
		Status: e.Status, DiffURL: e.DiffURL, Time: e.Time, Agent: e.Agent,
	}
}

// Text is the one-message summary of an event, in Slack/Google Chat markup.
func Text(e Event) string {
	who := esc(e.Author)
	if who == "" {
		who = "Someone"
	}
	if e.Agent {
		who += " (agent)"
	}
	title := e.DeckTitle
	if title == "" {
		title = "deck " + strconv.Itoa(e.DeckID)
	}
	deck := "<" + e.URL + "|" + esc(title) + ">"
	on := ""
	if e.Slide != "" {
		on = " on slide " + esc(e.Slide)
	}
	var b strings.Builder
	switch e.Kind {
	case KindComment:
		fmt.Fprintf(&b, "💬 *%s* commented%s of %s", who, on, deck)
	case KindReply:
		fmt.Fprintf(&b, "↩️ *%s* replied to comment #%d%s of %s", who, e.CommentID, on, deck)
	case KindStatus:
		verb := "resolved"
		if e.Status != "resolved" {
			verb = "reopened"
		}
		fmt.Fprintf(&b, "✅ *%s* %s comment #%d%s of %s", who, verb, e.CommentID, on, deck)
	case KindVersion:
		fmt.Fprintf(&b, "🆕 *%s* published version %d of %s", who, e.Version, deck)
		switch {
		case e.Changes != "" && e.DiffURL != "":
			fmt.Fprintf(&b, "\n%s · <%s|see the changes>", esc(e.Changes), e.DiffURL)
		case e.DiffURL != "":
			fmt.Fprintf(&b, "\n<%s|See the changes>", e.DiffURL)
		}
	default:
		fmt.Fprintf(&b, "%s: %s on %s", e.Kind, who, deck)
	}
	if body := strings.TrimSpace(e.Body); body != "" {
		b.WriteString("\n> ")
		b.WriteString(strings.ReplaceAll(esc(truncate(body, 300)), "\n", "\n> "))
	}
	return b.String()
}

// esc escapes the characters Slack and Google Chat treat as markup.
func esc(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + "…"
}
