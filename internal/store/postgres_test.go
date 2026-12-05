package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
)

// openTestPostgres opens a store in a fresh schema of the database named by
// PEITHO_TEST_POSTGRES, or skips the test.
func openTestPostgres(t *testing.T) *Store {
	t.Helper()
	s, err := OpenPostgres(context.Background(), testPostgresDSN(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// testPostgresDSN creates a fresh schema and returns a URL that uses it.
func testPostgresDSN(t *testing.T) string {
	t.Helper()
	dsn := os.Getenv("PEITHO_TEST_POSTGRES")
	if dsn == "" {
		t.Skip("PEITHO_TEST_POSTGRES not set")
	}
	ctx := context.Background()
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	schemaName := "test_" + hex.EncodeToString(b)
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := conn.Exec(ctx, "CREATE SCHEMA "+schemaName); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, _ = conn.Exec(context.Background(), "DROP SCHEMA "+schemaName+" CASCADE")
		_ = conn.Close(context.Background())
	})
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schemaName)
	u.RawQuery = q.Encode()
	return u.String()
}

// Two server instances on one database must not lose writes or hand out
// the same deck id.
func TestPostgresInstancesShareState(t *testing.T) {
	dsn := testPostgresDSN(t)
	var stores [2]*Store
	for i := range stores {
		s, err := OpenPostgres(context.Background(), dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		stores[i] = s
	}
	target := pub(t, stores[0], 0)
	const perInstance = 8
	var wg sync.WaitGroup
	ids := make(chan int, 2*perInstance)
	errs := make(chan error, 4*perInstance)
	for _, s := range stores {
		for range perInstance {
			wg.Go(func() {
				z, _ := Zip(map[string][]byte{"slides.md": []byte("# A\n")})
				d, err := s.Publish(0, Publication{Title: "T", Theme: "agora", Entry: "slides.md", HTML: []byte("<html></html>"), Source: z, Slides: 1})
				if err != nil {
					errs <- err
					return
				}
				ids <- d.ID
				if _, err := s.AddComment(target.ID, Comment{Slide: "s1", Body: "hello"}); err != nil {
					errs <- err
				}
			})
		}
	}
	wg.Wait()
	close(ids)
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	seen := map[int]bool{}
	for id := range ids {
		if seen[id] {
			t.Fatalf("deck id %d handed out twice", id)
		}
		seen[id] = true
	}
	cs, err := stores[1].Comments(target.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 2*perInstance {
		t.Fatalf("%d comments, want %d", len(cs), 2*perInstance)
	}
	if err := stores[0].UpdateBlob("auth/x", func([]byte) ([]byte, error) { return []byte("shared"), nil }); err != nil {
		t.Fatal(err)
	}
	if b, err := stores[1].Blob("auth/x"); err != nil || string(b) != "shared" {
		t.Fatalf("blob from the other instance: %q, %v", b, err)
	}
}
