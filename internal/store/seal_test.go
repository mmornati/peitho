package store

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var testKey = []byte(strings.Repeat("m", 32))

func TestEncryption(t *testing.T) { forEachBackend(t, testEncryption) }

func testEncryption(t *testing.T, s *Store) {
	secret := []byte("<html>Salaries 2027</html>")
	// A deck written in clear before the key was set.
	old, err := s.Publish(0, Publication{Title: "Old", Entry: "slides.md", HTML: secret, Source: []byte("zip-old")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddComment(old.ID, Comment{Version: 1, Body: "old comment"}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetMasterKey(testKey); err != nil {
		t.Fatal(err)
	}
	d, err := s.Publish(0, Publication{Title: "HR", Entry: "slides.md", HTML: secret, Source: []byte("zip")})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddComment(d.ID, Comment{Version: 1, Body: "secret comment"}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []int{old.ID, d.ID} {
		if b, _, err := s.HTML(id, 0); err != nil || !bytes.Equal(b, secret) {
			t.Fatalf("deck %d: %q %v", id, b, err)
		}
	}
	if cs, err := s.Comments(d.ID, ""); err != nil || len(cs) != 1 || cs[0].Body != "secret comment" {
		t.Fatalf("comments: %+v %v", cs, err)
	}
	// What the backend holds is sealed.
	err = s.b.view(func(t2 tx) error {
		raw, err := t2.versionFile(d.ID, 1, "index.html")
		if err != nil {
			return err
		}
		if !isSealed(raw) || bytes.Contains(raw, []byte("Salaries")) {
			t.Errorf("html in clear: %q", raw)
		}
		r, err := t2.review(d.ID)
		if err != nil {
			return err
		}
		if len(r.Sealed) == 0 || len(r.Comments) != 0 {
			t.Errorf("review in clear: %+v", r)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// The decks written before are sealed on request.
	if n, err := s.EncryptExisting(); err != nil || n != 1 {
		t.Fatalf("encrypt existing: %d %v", n, err)
	}
	if n, _ := s.EncryptExisting(); n != 0 {
		t.Fatalf("sealed twice: %d", n)
	}
	if cs, err := s.Comments(old.ID, ""); err != nil || len(cs) != 1 || cs[0].Body != "old comment" {
		t.Fatalf("old comments: %+v %v", cs, err)
	}
	if b, _, err := s.HTML(old.ID, 0); err != nil || !bytes.Equal(b, secret) {
		t.Fatalf("old deck: %q %v", b, err)
	}
	// Without the key, or with another one, nothing can be read.
	noKey := &Store{b: s.b, now: s.now}
	if _, _, err := noKey.HTML(d.ID, 0); !errors.Is(err, ErrNoMasterKey) {
		t.Fatalf("without the key: %v", err)
	}
	other := &Store{b: s.b, now: s.now}
	_ = other.SetMasterKey([]byte(strings.Repeat("x", 32)))
	if _, _, err := other.HTML(d.ID, 0); err == nil {
		t.Fatal("another key opened the deck")
	}
}

func TestDelete(t *testing.T) { forEachBackend(t, testDelete) }

func testDelete(t *testing.T, s *Store) {
	if err := s.SetMasterKey(testKey); err != nil {
		t.Fatal(err)
	}
	d := pub(t, s, 0)
	pub(t, s, d.ID)
	pub(t, s, d.ID)
	c, err := s.AddComment(d.ID, Comment{Version: 1, Body: "x"})
	if err != nil {
		t.Fatal(err)
	}
	// One version.
	out, err := s.DeleteVersion(d.ID, 3)
	if err != nil || out.Latest() != 2 {
		t.Fatalf("delete version: %v %+v", err, out)
	}
	if _, _, err := s.HTML(d.ID, 3); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted version: %v", err)
	}
	if next := pub(t, s, d.ID); next.Latest() != 4 {
		t.Fatalf("version number given again: %d", next.Latest())
	}
	// One comment.
	if err := s.DeleteComment(d.ID, c.ID); err != nil {
		t.Fatal(err)
	}
	if cs, _ := s.Comments(d.ID, ""); len(cs) != 0 {
		t.Fatalf("comments left: %+v", cs)
	}
	// The deck, and its key.
	if err := s.DeleteDeck(d.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Deck(d.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted deck: %v", err)
	}
	if _, err := s.Blob(deckKeyName(d.ID)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("key kept: %v", err)
	}
	if err := s.DeleteDeck(d.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted twice: %v", err)
	}
	if next := pub(t, s, 0); next.ID == d.ID {
		t.Fatal("deck number given again")
	}
	single := pub(t, s, 0)
	if _, err := s.DeleteVersion(single.ID, 1); err == nil {
		t.Fatal("deleted the only version")
	}
}

func TestDeletedDeckLeavesNothingOnDisk(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	d := pub(t, s, 0)
	if err := s.DeleteDeck(d.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "decks", "1")); !os.IsNotExist(err) {
		t.Fatalf("deck folder kept: %v", err)
	}
}
