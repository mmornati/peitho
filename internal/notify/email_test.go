package notify

import (
	"io"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mmornati/peitho/internal/notify/fakesmtp"
)

type outbox struct {
	mu   sync.Mutex
	sent []sentMail
}

type sentMail struct {
	from string
	to   []string
	msg  []byte
}

func (o *outbox) send(from string, to []string, msg []byte) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.sent = append(o.sent, sentMail{from, to, msg})
	return nil
}

func (o *outbox) all() []sentMail {
	o.mu.Lock()
	defer o.mu.Unlock()
	return append([]sentMail(nil), o.sent...)
}

// parts reads a digest: its subject and its text and HTML bodies.
func parts(t *testing.T, raw []byte) (subject, text, html string) {
	t.Helper()
	m, err := mail.ReadMessage(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	subject, err = new(mime.WordDecoder).DecodeHeader(m.Header.Get("Subject"))
	if err != nil {
		t.Fatal(err)
	}
	_, params, err := mime.ParseMediaType(m.Header.Get("Content-Type"))
	if err != nil {
		t.Fatal(err)
	}
	r := multipart.NewReader(m.Body, params["boundary"])
	for {
		p, err := r.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(p)
		if strings.HasPrefix(p.Header.Get("Content-Type"), "text/html") {
			html = string(b)
		} else {
			text = string(b)
		}
	}
	return subject, text, html
}

func TestEmailDigest(t *testing.T) {
	var box outbox
	e, err := NewEmails(EmailOptions{BaseURL: "https://slides.example.com/", From: "Peitho <peitho@example.com>", Digest: 50 * time.Millisecond, Send: box.send})
	if err != nil {
		t.Fatal(err)
	}
	both := []string{"ann@example.com", "Bob@Example.com"}
	e.Notify(Event{Kind: KindComment, DeckID: 7, DeckTitle: "Q3 review", Slide: "chiffre", Author: "Carl", Body: "Source <b>?</b>", Recipients: both})
	e.Notify(Event{Kind: KindReply, DeckID: 7, DeckTitle: "Q3 review", CommentID: 1, Author: "Claude for Ann", Agent: true, Body: "Added", Recipients: []string{"bob@example.com"}})
	e.Notify(Event{Kind: KindVersion, DeckID: 7, DeckTitle: "Q3 review", Version: 2, Author: "Ann", Changes: "1 slide changed: chiffre", Recipients: []string{"bob@example.com"}})
	e.Notify(Event{Kind: KindComment, DeckID: 7, Author: "Nobody"}) // no recipient
	time.Sleep(300 * time.Millisecond)
	e.Close()

	sent := box.all()
	if len(sent) != 2 {
		t.Fatalf("%d emails, want one per person", len(sent))
	}
	byTo := map[string][]byte{}
	for _, s := range sent {
		if s.from != "peitho@example.com" || len(s.to) != 1 {
			t.Fatalf("envelope %s → %v", s.from, s.to)
		}
		byTo[s.to[0]] = s.msg
	}
	subject, text, html := parts(t, byTo["ann@example.com"])
	if subject != "Carl commented on slide chiffre on Q3 review" {
		t.Errorf("single-event subject: %q", subject)
	}
	if !strings.Contains(text, "https://slides.example.com/d/7#/chiffre") || !strings.Contains(text, "Source <b>?</b>") {
		t.Errorf("text part: %s", text)
	}
	if strings.Contains(html, "<b>?</b>") || !strings.Contains(html, "Source &lt;b&gt;?&lt;/b&gt;") {
		t.Errorf("HTML part is not escaped: %s", html)
	}
	subject, text, _ = parts(t, byTo["bob@example.com"])
	if subject != "3 updates on Q3 review" {
		t.Errorf("digest subject: %q", subject)
	}
	for _, want := range []string{"Claude for Ann (agent) replied to comment #1", "published version 2: 1 slide changed: chiffre", "See the changes: https://slides.example.com/d/7/diff?from=1&to=2"} {
		if !strings.Contains(text, want) {
			t.Errorf("digest misses %q:\n%s", want, text)
		}
	}
}

func TestEmailCloseSendsPendingDigests(t *testing.T) {
	var box outbox
	e, err := NewEmails(EmailOptions{From: "peitho@example.com", Digest: time.Hour, Send: box.send})
	if err != nil {
		t.Fatal(err)
	}
	e.Notify(Event{Kind: KindComment, DeckID: 1, DeckTitle: "A", Author: "x", Recipients: []string{"a@example.com"}})
	e.Notify(Event{Kind: KindComment, DeckID: 2, DeckTitle: "B", Author: "y", Recipients: []string{"a@example.com", "not an address"}})
	if len(box.all()) != 0 {
		t.Fatal("sent before the digest window")
	}
	e.Close()
	sent := box.all()
	if len(sent) != 1 {
		t.Fatalf("%d emails", len(sent))
	}
	if subject, _, _ := parts(t, sent[0].msg); subject != "2 updates on 2 decks" {
		t.Errorf("subject %q", subject)
	}
	e.Notify(Event{Kind: KindComment, DeckID: 1, Recipients: []string{"a@example.com"}}) // after Close: ignored
}

func TestEmailHeadersCannotBeInjected(t *testing.T) {
	var box outbox
	e, err := NewEmails(EmailOptions{From: "peitho@example.com", Digest: -1, Send: box.send})
	if err != nil {
		t.Fatal(err)
	}
	e.Notify(Event{Kind: KindComment, DeckID: 1, DeckTitle: "Evil\r\nBcc: victim@example.com", Author: "x\r\nX-Evil: 1", Recipients: []string{"a@example.com"}})
	e.Close()
	msg := string(box.all()[0].msg)
	head, _, _ := strings.Cut(msg, "\r\n\r\n")
	if strings.Contains(head, "\r\nBcc:") || strings.Contains(head, "\r\nX-Evil:") {
		t.Fatalf("header injection:\n%s", head)
	}
	if subject, _, _ := parts(t, []byte(msg)); subject != "x X-Evil: 1 commented on Evil Bcc: victim@example.com" {
		t.Errorf("subject %q", subject)
	}
}

func TestEmailOverSMTP(t *testing.T) {
	srv, err := fakesmtp.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	e, err := NewEmails(EmailOptions{SMTP: "smtp://peitho:secret@" + srv.Addr(), From: "Peitho <peitho@example.com>", Digest: -1})
	if err != nil {
		t.Fatal(err)
	}
	e.Notify(Event{Kind: KindVersion, DeckID: 3, DeckTitle: "Demo", Version: 1, Author: "Ann", Recipients: []string{"bob@example.com"}})
	e.Close()
	got := srv.Messages()
	if len(got) != 1 || got[0].From != "peitho@example.com" || got[0].To[0] != "bob@example.com" {
		t.Fatalf("received %+v", got)
	}
	if subject, _, _ := parts(t, []byte(got[0].Data)); subject != "Ann published version 1 on Demo" {
		t.Errorf("subject %q", subject)
	}
}

func TestSMTPConfig(t *testing.T) {
	for _, bad := range []string{"", "http://mail.example.com", "smtp://", "mail.example.com:587"} {
		if _, err := newSMTP(bad, ""); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	s, err := newSMTP("smtps://u:p%40ss@mail.example.com", "")
	if err != nil || s.addr != "mail.example.com:465" || !s.implicitTLS || s.user != "u" || s.password != "p@ss" || s.loopback() {
		t.Fatalf("%+v %v", s, err)
	}
	s, _ = newSMTP("smtp://u:p@localhost", "override")
	if s.addr != "localhost:587" || s.password != "override" || !s.loopback() {
		t.Fatalf("%+v", s)
	}
	// Without STARTTLS, a remote server is refused (the test server is
	// remote as far as the name goes).
	srv, err := fakesmtp.Start("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer srv.Close()
	remote := &smtpServer{addr: srv.Addr(), host: "mail.example.com"}
	if err := remote.send("a@example.com", []string{"b@example.com"}, []byte("x")); err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("clear text to a remote server: %v", err)
	}
	if _, err := NewEmails(EmailOptions{From: "not an address", SMTP: "smtp://localhost"}); err == nil {
		t.Fatal("bad sender accepted")
	}
}

func TestConfidentialEmailHasNoExcerpt(t *testing.T) {
	var box outbox
	e, err := NewEmails(EmailOptions{BaseURL: "https://slides.example.com", From: "peitho@example.com", Digest: -1, Send: box.send})
	if err != nil {
		t.Fatal(err)
	}
	e.Notify(Event{Kind: KindComment, DeckID: 9, DeckTitle: "Plan", Author: "Carl", Body: "Cut 40 jobs in Lyon", Confidential: true, Recipients: []string{"ann@example.com"}})
	e.Notify(Event{Kind: KindVersion, DeckID: 9, DeckTitle: "Plan", Version: 2, Author: "Ann", Changes: "1 slide changed: lyon", Confidential: true, Recipients: []string{"bob@example.com"}})
	e.Close()
	for _, s := range box.all() {
		_, text, html := parts(t, s.msg)
		if strings.Contains(text+html, "Lyon") || strings.Contains(text+html, "lyon") || !strings.Contains(text, "https://slides.example.com/d/9") {
			t.Errorf("email to %v: %s", s.to, text)
		}
	}
}
