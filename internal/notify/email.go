package notify

import (
	"bytes"
	"crypto/rand"
	"crypto/tls"
	_ "embed"
	"encoding/hex"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// EmailOptions configures email notifications.
type EmailOptions struct {
	BaseURL string // public URL of the server, for links
	// SMTP is the mail server: smtp://user:password@host:587 (STARTTLS,
	// required except on a loopback address) or smtps://user:password@host:465.
	SMTP string
	// Password overrides the one in the SMTP URL.
	Password string
	From     string // sender address: "Peitho <peitho@example.com>"
	// Digest is how long events are gathered before one email goes to each
	// person (default 2 minutes; 0 keeps the default, negative sends at once).
	Digest time.Duration
	Log    *slog.Logger
	// Send replaces the SMTP delivery (tests).
	Send func(from string, to []string, msg []byte) error
}

// Emails sends each person a digest of the events that concern them: one
// email per person and per digest window, whatever the number of events.
type Emails struct {
	base   string
	from   *mail.Address
	digest time.Duration
	log    *slog.Logger
	send   func(from string, to []string, msg []byte) error

	mu      sync.Mutex
	pending map[string][]Event // by recipient
	timers  map[string]*time.Timer
	closed  bool
	wg      sync.WaitGroup
}

// NewEmails checks the configuration. Call Close to send what is pending.
func NewEmails(o EmailOptions) (*Emails, error) {
	from, err := mail.ParseAddress(o.From)
	if err != nil {
		return nil, fmt.Errorf("invalid sender address %q (--email-from): %w", o.From, err)
	}
	e := &Emails{
		base: strings.TrimRight(o.BaseURL, "/"), from: from, digest: o.Digest, log: o.Log, send: o.Send,
		pending: map[string][]Event{}, timers: map[string]*time.Timer{},
	}
	if e.digest == 0 {
		e.digest = 2 * time.Minute
	}
	if e.log == nil {
		e.log = slog.New(slog.DiscardHandler)
	}
	if e.send == nil {
		s, err := newSMTP(o.SMTP, o.Password)
		if err != nil {
			return nil, err
		}
		e.send = s.send
	}
	return e, nil
}

// Notify queues an event for its recipients.
func (e *Emails) Notify(ev Event) {
	if len(ev.Recipients) == 0 {
		return
	}
	if ev.URL == "" && ev.DeckID > 0 {
		ev.URL = e.base + "/d/" + strconv.Itoa(ev.DeckID)
	}
	if ev.Kind == KindVersion && ev.DiffURL == "" && ev.DeckID > 0 && ev.Version > 1 {
		ev.DiffURL = fmt.Sprintf("%s/d/%d/diff?from=%d&to=%d", e.base, ev.DeckID, ev.Version-1, ev.Version)
	}
	if ev.Time.IsZero() {
		ev.Time = time.Now().UTC()
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed {
		return
	}
	for _, to := range ev.Recipients {
		addr, err := mail.ParseAddress(to)
		if err != nil {
			continue
		}
		to = strings.ToLower(addr.Address)
		e.pending[to] = append(e.pending[to], ev)
		if e.digest < 0 {
			e.flushLocked(to)
			continue
		}
		if _, waiting := e.timers[to]; !waiting {
			e.timers[to] = time.AfterFunc(e.digest, func() {
				e.mu.Lock()
				defer e.mu.Unlock()
				e.flushLocked(to)
			})
		}
	}
}

// flushLocked sends the pending events of one recipient in the background.
func (e *Emails) flushLocked(to string) {
	events := e.pending[to]
	delete(e.pending, to)
	if t, ok := e.timers[to]; ok {
		t.Stop()
		delete(e.timers, to)
	}
	if len(events) == 0 {
		return
	}
	e.wg.Go(func() { e.deliver(to, events) })
}

// Close sends every pending digest and waits for them.
func (e *Emails) Close() {
	e.mu.Lock()
	e.closed = true
	for to := range e.pending {
		e.flushLocked(to)
	}
	e.mu.Unlock()
	e.wg.Wait()
}

func (e *Emails) deliver(to string, events []Event) {
	msg, err := e.Message(to, events)
	if err != nil {
		e.log.Error("email notification", "err", err)
		return
	}
	delay := 2 * time.Second
	for attempt := 1; ; attempt++ {
		if err = e.send(e.from.Address, []string{to}, msg); err == nil {
			return
		}
		if attempt == 3 {
			e.log.Warn("email notification failed", "to", to, "events", len(events), "err", err)
			return
		}
		time.Sleep(delay)
		delay *= 2
	}
}

//go:embed email.html.tmpl
var emailSrc string

var emailTmpl = template.Must(template.New("email").Parse(emailSrc))

// emailDeck groups the events of one deck in a digest.
type emailDeck struct {
	Title, URL string
	Items      []emailItem
}

type emailItem struct {
	Icon, Who, What, Body, Link, LinkText string
}

// Message builds the digest email of a recipient (RFC 5322, text and HTML).
func (e *Emails) Message(to string, events []Event) ([]byte, error) {
	var decks []*emailDeck
	byID := map[int]*emailDeck{}
	for _, ev := range events {
		d := byID[ev.DeckID]
		if d == nil {
			d = &emailDeck{Title: ev.DeckTitle, URL: ev.URL}
			byID[ev.DeckID] = d
			decks = append(decks, d)
		}
		d.Items = append(d.Items, item(ev))
	}
	subject := subjectOf(events, decks)

	var text strings.Builder
	for _, d := range decks {
		fmt.Fprintf(&text, "%s\n%s\n\n", d.Title, d.URL)
		for _, it := range d.Items {
			fmt.Fprintf(&text, "%s %s %s\n", it.Icon, it.Who, it.What)
			if it.Body != "" {
				fmt.Fprintf(&text, "    %s\n", strings.ReplaceAll(it.Body, "\n", "\n    "))
			}
			if it.Link != "" {
				fmt.Fprintf(&text, "    %s: %s\n", it.LinkText, it.Link)
			}
		}
		text.WriteString("\n")
	}
	text.WriteString("--\nYou get this email because you take part in these decks on Peitho.\n")
	var html bytes.Buffer
	if err := emailTmpl.Execute(&html, map[string]any{"Subject": subject, "Decks": decks, "Base": e.base}); err != nil {
		return nil, err
	}

	boundary := randomHex(12)
	var b bytes.Buffer
	header := func(k, v string) { fmt.Fprintf(&b, "%s: %s\r\n", k, v) }
	header("From", e.from.String())
	header("To", (&mail.Address{Address: to}).String())
	header("Subject", mime.QEncoding.Encode("utf-8", oneLine(subject)))
	header("Date", time.Now().Format(time.RFC1123Z))
	header("Message-ID", "<"+randomHex(16)+"@"+domainOf(e.from.Address)+">")
	header("MIME-Version", "1.0")
	header("Auto-Submitted", "auto-generated")
	header("X-Auto-Response-Suppress", "All")
	header("Content-Type", `multipart/alternative; boundary="`+boundary+`"`)
	b.WriteString("\r\n")
	for _, part := range []struct{ kind, body string }{{"text/plain", text.String()}, {"text/html", html.String()}} {
		fmt.Fprintf(&b, "--%s\r\nContent-Type: %s; charset=utf-8\r\nContent-Transfer-Encoding: quoted-printable\r\n\r\n", boundary, part.kind)
		qp := quotedprintable.NewWriter(&b)
		_, _ = qp.Write([]byte(strings.ReplaceAll(part.body, "\n", "\r\n")))
		_ = qp.Close()
		b.WriteString("\r\n")
	}
	fmt.Fprintf(&b, "--%s--\r\n", boundary)
	return b.Bytes(), nil
}

func item(ev Event) emailItem {
	who := ev.Author
	if ev.Agent {
		who += " (agent)"
	}
	on := ""
	if ev.Slide != "" {
		on = " on slide " + ev.Slide
	}
	it := emailItem{Who: who, Body: truncate(strings.TrimSpace(ev.Body), 500), Link: ev.URL, LinkText: "Open the deck"}
	if ev.Confidential {
		it.Body, ev.Changes = "", ""
	}
	switch ev.Kind {
	case KindComment:
		it.Icon, it.What = "💬", "commented"+on
	case KindReply:
		it.Icon, it.What = "↩️", fmt.Sprintf("replied to comment #%d%s", ev.CommentID, on)
	case KindStatus:
		verb := "resolved"
		if ev.Status != "resolved" {
			verb = "reopened"
		}
		it.Icon, it.What = "✅", fmt.Sprintf("%s comment #%d%s", verb, ev.CommentID, on)
	case KindVersion:
		it.Icon, it.What = "🆕", fmt.Sprintf("published version %d", ev.Version)
		if ev.Changes != "" {
			it.What += ": " + ev.Changes
		}
		if ev.DiffURL != "" {
			it.Link, it.LinkText = ev.DiffURL, "See the changes"
		}
	case KindEmergency:
		it.Icon, it.What = "🔓", "opened this deck with an emergency admin access (1 hour), giving the reason below"
	case KindOwner:
		it.Icon, it.What = "🔑", "gave this deck to "+ev.Body
		it.Body = ""
	default:
		it.Icon, it.What = "•", ev.Kind
	}
	if ev.Slide != "" && ev.Kind != KindVersion {
		it.Link = ev.URL + "#/" + url.PathEscape(ev.Slide)
		it.LinkText = "Open the slide"
	}
	return it
}

func subjectOf(events []Event, decks []*emailDeck) string {
	if len(events) == 1 {
		it := item(events[0])
		return fmt.Sprintf("%s %s on %s", it.Who, it.What, events[0].DeckTitle)
	}
	if len(decks) == 1 {
		return fmt.Sprintf("%d updates on %s", len(events), decks[0].Title)
	}
	return fmt.Sprintf("%d updates on %d decks", len(events), len(decks))
}

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

func domainOf(addr string) string {
	if _, d, ok := strings.Cut(addr, "@"); ok && d != "" {
		return d
	}
	return "peitho.invalid"
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// smtpServer sends mail through a server given as a URL.
type smtpServer struct {
	addr, host     string
	implicitTLS    bool
	user, password string
}

func newSMTP(raw, password string) (*smtpServer, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "smtp" && u.Scheme != "smtps") {
		return nil, errors.New("invalid SMTP URL (want smtp://user:password@host:587 or smtps://...:465)")
	}
	s := &smtpServer{host: u.Hostname(), implicitTLS: u.Scheme == "smtps", password: password}
	port := u.Port()
	if port == "" {
		port = "587"
		if s.implicitTLS {
			port = "465"
		}
	}
	s.addr = net.JoinHostPort(s.host, port)
	if u.User != nil {
		s.user = u.User.Username()
		if p, ok := u.User.Password(); ok && s.password == "" {
			s.password = p
		}
	}
	return s, nil
}

func (s *smtpServer) loopback() bool {
	if s.host == "localhost" {
		return true
	}
	ip := net.ParseIP(s.host)
	return ip != nil && ip.IsLoopback()
}

func (s *smtpServer) send(from string, to []string, msg []byte) error {
	tlsConf := &tls.Config{ServerName: s.host, MinVersion: tls.VersionTLS12}
	var conn net.Conn
	var err error
	d := &net.Dialer{Timeout: 15 * time.Second}
	if s.implicitTLS {
		conn, err = tls.DialWithDialer(d, "tcp", s.addr, tlsConf)
	} else {
		conn, err = d.Dial("tcp", s.addr)
	}
	if err != nil {
		return err
	}
	_ = conn.SetDeadline(time.Now().Add(time.Minute))
	c, err := smtp.NewClient(conn, s.host)
	if err != nil {
		_ = conn.Close()
		return err
	}
	defer func() { _ = c.Close() }()
	if err := c.Hello("localhost"); err != nil {
		return err
	}
	if !s.implicitTLS {
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(tlsConf); err != nil {
				return err
			}
		} else if !s.loopback() {
			return errors.New("the SMTP server does not offer STARTTLS: refusing to send in clear text")
		}
	}
	if s.user != "" {
		if err := c.Auth(smtp.PlainAuth("", s.user, s.password, s.host)); err != nil {
			return err
		}
	}
	if err := c.Mail(from); err != nil {
		return err
	}
	for _, r := range to {
		if err := c.Rcpt(r); err != nil {
			return err
		}
	}
	w, err := c.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return c.Quit()
}
