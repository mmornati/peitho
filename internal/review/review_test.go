package review

import (
	"testing"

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
	if _, err := s.SetCommentStatus(id, c.ID, store.StatusResolved, "Claude for Ann", true); err != nil {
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
		if got[i] != w {
			t.Errorf("event %d = %+v\nwant %+v", i, got[i], w)
		}
	}
}
