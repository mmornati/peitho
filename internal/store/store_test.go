package store

import (
	"archive/zip"
	"bytes"
	"errors"
	"testing"
)

// forEachBackend runs a test on the folder backend, and on PostgreSQL when
// PEITHO_TEST_POSTGRES holds a connection string (CI does).
func forEachBackend(t *testing.T, fn func(t *testing.T, s *Store)) {
	t.Run("files", func(t *testing.T) {
		s, err := Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		fn(t, s)
	})
	t.Run("postgres", func(t *testing.T) {
		fn(t, openTestPostgres(t))
	})
}

func pub(t *testing.T, s *Store, id int) *Deck {
	t.Helper()
	z, err := Zip(map[string][]byte{"slides.md": []byte("# A\n")})
	if err != nil {
		t.Fatal(err)
	}
	d, err := s.Publish(id, Publication{Title: "T", Theme: "agora", Entry: "slides.md", HTML: []byte("<html></html>"), Source: z, Slides: 1})
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestPublishVersions(t *testing.T) { forEachBackend(t, testPublishVersions) }

func testPublishVersions(t *testing.T, s *Store) {
	d := pub(t, s, 0)
	if d.ID != 1 || d.Latest() != 1 {
		t.Fatalf("first deck: %+v", d)
	}
	d = pub(t, s, 1)
	if d.Latest() != 2 {
		t.Fatalf("second version: %+v", d)
	}
	if d2 := pub(t, s, 0); d2.ID != 2 {
		t.Fatalf("second deck id = %d", d2.ID)
	}
	decks, err := s.Decks()
	if err != nil || len(decks) != 2 {
		t.Fatalf("decks: %v %v", decks, err)
	}
	html, n, err := s.HTML(1, 0)
	if err != nil || n != 2 || string(html) != "<html></html>" {
		t.Fatalf("html: %s %d %v", html, n, err)
	}
	if _, _, err := s.HTML(1, 9); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing version: %v", err)
	}
	if _, err := s.Publish(42, Publication{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing deck: %v", err)
	}
	files, _, err := s.SourceFiles(1, 1)
	if err != nil || string(files["slides.md"]) != "# A\n" {
		t.Fatalf("source: %v %v", files, err)
	}
}

func TestCommentsLifecycle(t *testing.T) { forEachBackend(t, testCommentsLifecycle) }

func testCommentsLifecycle(t *testing.T, s *Store) {
	pub(t, s, 0)
	c, err := s.AddComment(1, Comment{Slide: "a", SID: "a.h1", Body: "fix"})
	if err != nil {
		t.Fatal(err)
	}
	if c.ID != 1 || c.Version != 1 || c.Status != StatusOpen || c.Author != "Anonymous" {
		t.Fatalf("comment: %+v", c)
	}
	if _, err := s.AddComment(1, Comment{Body: " "}); err == nil {
		t.Error("empty comment accepted")
	}
	if _, err := s.AddComment(1, Comment{Body: "x", Version: 5}); !errors.Is(err, ErrNotFound) {
		t.Errorf("comment on a missing version: %v", err)
	}
	if _, err := s.Reply(1, 1, Reply{Author: "Claude", Body: "done", Agent: true}); err != nil {
		t.Fatal(err)
	}
	pub(t, s, 1)
	c, err = s.SetCommentStatus(1, 1, StatusResolved, "Claude")
	if err != nil || c.ResolvedVersion != 2 || len(c.Replies) != 1 || !c.Replies[0].Agent {
		t.Fatalf("resolve: %+v %v", c, err)
	}
	open, _ := s.Comments(1, StatusOpen)
	all, _ := s.Comments(1, "")
	if len(open) != 0 || len(all) != 1 {
		t.Fatalf("filters: %d %d", len(open), len(all))
	}
	if _, err := s.SetCommentStatus(1, 1, "bogus", ""); err == nil {
		t.Error("invalid status accepted")
	}
	if _, err := s.Reply(1, 99, Reply{Body: "x"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing comment: %v", err)
	}
	c, _ = s.SetCommentStatus(1, 1, StatusOpen, "")
	if c.ResolvedVersion != 0 || c.ResolvedBy != "" {
		t.Errorf("reopen kept resolution: %+v", c)
	}
}

func TestEdits(t *testing.T) { forEachBackend(t, testEdits) }

func testEdits(t *testing.T, s *Store) {
	pub(t, s, 0)
	if _, err := s.AddEdit(1, Edit{SID: "a.p1", Before: "x", After: "x"}); err == nil {
		t.Error("no-op edit accepted")
	}
	if _, err := s.AddEdit(1, Edit{Before: "x", After: "y"}); err == nil {
		t.Error("edit without sid accepted")
	}
	e, err := s.AddEdit(1, Edit{Slide: "a", SID: "a.p1", Before: "x", After: "y"})
	if err != nil || e.Status != EditPending {
		t.Fatalf("edit: %+v %v", e, err)
	}
	e, err = s.SetEditStatus(1, e.ID, EditApplied, "ok")
	if err != nil || e.AppliedVersion != 1 {
		t.Fatalf("applied: %+v %v", e, err)
	}
	pending, _ := s.Edits(1, EditPending)
	if len(pending) != 0 {
		t.Error("applied edit still pending")
	}
	if _, err := s.SetEditStatus(1, 9, EditApplied, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing edit: %v", err)
	}
	if _, err := s.Edits(7, ""); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing deck: %v", err)
	}
}

func TestCleanPath(t *testing.T) {
	ok := map[string]string{"a.md": "a.md", "assets/x.png": "assets/x.png", `assets\y.png`: "assets/y.png", "./a.md": "a.md", "a..b.png": "a..b.png"}
	for in, want := range ok {
		got, err := CleanPath(in)
		if err != nil || got != want {
			t.Errorf("CleanPath(%q) = %q, %v", in, got, err)
		}
	}
	for _, bad := range []string{"", ".", "/etc/passwd", "../x", "a/../../x", `..\x`} {
		if _, err := CleanPath(bad); err == nil {
			t.Errorf("CleanPath(%q) accepted", bad)
		}
	}
}

func TestZipRoundTrip(t *testing.T) {
	in := map[string][]byte{"slides.md": []byte("# A"), "assets/i.png": {0, 1, 2}}
	z, err := Zip(in)
	if err != nil {
		t.Fatal(err)
	}
	out, err := Unzip(z)
	if err != nil || len(out) != 2 || string(out["slides.md"]) != "# A" {
		t.Fatalf("round trip: %v %v", out, err)
	}
	if _, err := Zip(map[string][]byte{"../evil": nil}); err == nil {
		t.Error("unsafe zip path accepted")
	}
	if _, err := Unzip([]byte("not a zip")); err == nil {
		t.Error("garbage accepted")
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	if _, err := zw.Create("../evil.md"); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Unzip(buf.Bytes()); err == nil {
		t.Error("zip slip entry accepted")
	}
}

func TestBlobs(t *testing.T) {
	forEachBackend(t, func(t *testing.T, s *Store) {
		if _, err := s.Blob("auth/tokens.json"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("missing blob: %v", err)
		}
		for i := range 3 {
			err := s.UpdateBlob("auth/tokens.json", func(old []byte) ([]byte, error) {
				return append(old, byte('a'+i)), nil
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		b, err := s.Blob("auth/tokens.json")
		if err != nil || string(b) != "abc" {
			t.Fatalf("blob = %q, %v", b, err)
		}
		for _, bad := range []string{"tokens.json", "auth/../x", "/auth/x", "auth//x", "decks/1/deck.json"} {
			if _, err := s.Blob(bad); err == nil || errors.Is(err, ErrNotFound) {
				t.Errorf("Blob(%q) accepted", bad)
			}
		}
	})
}
