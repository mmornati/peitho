package review

import (
	"reflect"
	"testing"

	"github.com/mmornati/peitho/internal/access"
	"github.com/mmornati/peitho/internal/notify"
	"github.com/mmornati/peitho/internal/store"
)

type recorder []notify.Event

func (r *recorder) Notify(e notify.Event) { *r = append(*r, e) }

func TestEventsAreNotified(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var got recorder
	s := &Service{Store: st, Notify: &got}
	files := map[string][]byte{"slides.md": []byte("---\ntitle: Q3\n---\n\n# Hello\n")}
	res, err := s.Publish(PublishRequest{Files: files, Author: "Ann", Message: "first"})
	if err != nil {
		t.Fatal(err)
	}
	id := res.Deck.ID
	c, err := s.AddComment(id, store.Comment{Version: 1, Slide: "s1", Body: "Typo", Author: "Bob"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reply(id, c.ID, store.Reply{Author: "Claude for Ann", Body: "Fixed", Agent: true}); err != nil {
		t.Fatal(err)
	}
	files2 := map[string][]byte{"slides.md": []byte("---\ntitle: Q3\n---\n\n# Hello\n\nWorld\n")}
	if _, err := s.Publish(PublishRequest{DeckID: id, Files: files2, Author: "Claude for Ann", Agent: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetCommentStatus(id, c.ID, store.StatusResolved, "Claude for Ann", "", true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddComment(id, store.Comment{Body: " "}); err == nil {
		t.Fatal("empty comment accepted")
	}
	want := []notify.Event{
		{Kind: notify.KindVersion, Version: 1, Author: "Ann", Body: "first"},
		{Kind: notify.KindComment, CommentID: c.ID, Version: 1, Slide: "s1", Author: "Bob", Body: "Typo"},
		{Kind: notify.KindReply, CommentID: c.ID, Slide: "s1", Author: "Claude for Ann", Agent: true, Body: "Fixed"},
		{Kind: notify.KindVersion, Version: 2, Author: "Claude for Ann", Agent: true, Changes: "1 slide changed: hello"},
		{Kind: notify.KindStatus, CommentID: c.ID, Slide: "s1", Author: "Claude for Ann", Agent: true, Status: store.StatusResolved, Version: 2},
	}
	if len(got) != len(want) {
		t.Fatalf("%d events, want %d: %+v", len(got), len(want), got)
	}
	for i, w := range want {
		w.DeckID, w.DeckTitle = id, "Q3"
		if !reflect.DeepEqual(got[i], w) {
			t.Errorf("event %d = %+v\nwant %+v", i, got[i], w)
		}
	}
}

func TestRecipients(t *testing.T) {
	d := &store.Deck{Owner: "Ann@example.com", Members: map[string]string{
		"ed@example.com": "editor", "carl@example.com": "commenter", "vic@example.com": "viewer",
	}}
	c := &store.Comment{By: "carl@example.com", Replies: []store.Reply{{By: "ann@example.com"}, {By: ""}, {By: "zoe@example.com"}}}
	for _, tc := range []struct {
		kind, by string
		c        *store.Comment
		want     []string
	}{
		{notify.KindComment, "carl@example.com", nil, []string{"ann@example.com", "ed@example.com"}},
		{notify.KindComment, "ann@example.com", nil, []string{"ed@example.com"}},
		{notify.KindReply, "ed@example.com", c, []string{"ann@example.com", "carl@example.com", "zoe@example.com"}},
		{notify.KindStatus, "ANN@example.com", c, []string{"carl@example.com", "zoe@example.com"}},
		{notify.KindVersion, "ed@example.com", nil, []string{"ann@example.com", "carl@example.com", "vic@example.com"}},
	} {
		if got := Recipients(d, tc.kind, tc.c, tc.by); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s by %s: %v, want %v", tc.kind, tc.by, got, tc.want)
		}
	}
	if got := Recipients(&store.Deck{}, notify.KindVersion, nil, ""); len(got) != 0 {
		t.Errorf("without sign-in: %v", got)
	}
}

func TestDiffTellsWhenStylesChanged(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &Service{Store: st}
	publish := func(id int, md string) int {
		t.Helper()
		res, err := s.Publish(PublishRequest{DeckID: id, Files: map[string][]byte{"slides.md": []byte(md)}})
		if err != nil {
			t.Fatal(err)
		}
		return res.Deck.ID
	}
	id := publish(0, "---\ntitle: Q3\n---\n\n# Hello\n")
	publish(id, "---\ntitle: Q3\n---\n\n# Hello there\n")
	publish(id, "---\ntitle: Q3\ntheme: nyx\n---\n\n# Hello there\n")
	for _, c := range []struct {
		from, to int
		want     bool
	}{{1, 2, false}, {2, 3, true}, {1, 3, true}} {
		d, err := s.Diff(id, c.from, c.to)
		if err != nil {
			t.Fatal(err)
		}
		if d.StylesChanged != c.want {
			t.Errorf("v%d → v%d: stylesChanged = %v", c.from, c.to, d.StylesChanged)
		}
		if c.from == 2 && d.SummaryText != "no text change, but the look changed (theme or styles)" {
			t.Errorf("theme only: %q", d.SummaryText)
		}
	}
}

func TestEmailsOnlyGoToPeopleWhoCanOpenTheDeck(t *testing.T) {
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var got recorder
	left := "gone@example.com" // left the company: no longer allowed
	s := &Service{Store: st, Notify: &got, Users: func(email string) *access.User {
		if email == left {
			return nil
		}
		return &access.User{Email: email}
	}}
	files := map[string][]byte{"slides.md": []byte("---\ntitle: Q3\n---\n\n# Hello\n")}
	res, err := s.Publish(PublishRequest{Files: files, Author: "Ann", Owner: "ann@example.com", By: "ann@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	id := res.Deck.ID
	c, err := s.AddComment(id, store.Comment{Version: 1, Body: "Typo", Author: "Bob", By: "bob@example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reply(id, c.ID, store.Reply{Author: "Gone", Body: "Agreed", By: left}); err != nil {
		t.Fatal(err)
	}
	// Bob was removed from the deck, the other one left the company.
	if _, err := st.SetSharing(id, map[string]string{left: "editor"}, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetNoChannels(id, true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Reply(id, c.ID, store.Reply{Author: "Ann", Body: "Fixed", By: "ann@example.com"}); err != nil {
		t.Fatal(err)
	}
	last := got[len(got)-1]
	if last.Kind != notify.KindReply || len(last.Recipients) != 0 || !last.NoChannels {
		t.Errorf("reply event = %+v, want no recipients and NoChannels", last)
	}
}
