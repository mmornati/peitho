package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// pgBackend keeps everything in PostgreSQL. Writes take a transaction-level
// advisory lock, so any number of server instances can share a database.
type pgBackend struct {
	pool *pgxpool.Pool
}

// lockID is the advisory lock taken by every write (any constant works;
// this one spells "peitho").
const lockID = 0x706569746f

const schema = `
CREATE TABLE IF NOT EXISTS peitho_decks (
	id         integer PRIMARY KEY,
	doc        jsonb NOT NULL,
	updated_at timestamptz NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS peitho_versions (
	deck_id integer NOT NULL REFERENCES peitho_decks(id) DEFERRABLE INITIALLY DEFERRED,
	number  integer NOT NULL,
	html    bytea NOT NULL,
	source  bytea NOT NULL,
	PRIMARY KEY (deck_id, number)
);
CREATE TABLE IF NOT EXISTS peitho_reviews (
	deck_id integer PRIMARY KEY REFERENCES peitho_decks(id),
	doc     jsonb NOT NULL
);
CREATE TABLE IF NOT EXISTS peitho_blobs (
	key  text PRIMARY KEY,
	data bytea NOT NULL
);`

// OpenPostgres opens a store in a PostgreSQL database and creates its tables
// (all prefixed with peitho_) if needed. dsn is a connection string such as
// postgres://user:pass@host:5432/peitho?sslmode=require.
func OpenPostgres(ctx context.Context, dsn string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("invalid database URL: %w", err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	// The database may still be starting (docker compose): retry for a while.
	for delay := 500 * time.Millisecond; ; delay *= 2 {
		if err = pool.Ping(ctx); err == nil {
			break
		}
		if delay > 8*time.Second {
			pool.Close()
			return nil, fmt.Errorf("cannot reach the database: %w", err)
		}
		select {
		case <-ctx.Done():
			pool.Close()
			return nil, ctx.Err()
		case <-time.After(delay):
		}
	}
	b := &pgBackend{pool: pool}
	if err := b.update(func(t tx) error {
		_, err := t.(pgTx).tx.Exec(t.(pgTx).ctx, schema)
		return err
	}); err != nil {
		pool.Close()
		return nil, fmt.Errorf("creating tables: %w", err)
	}
	return newStore(b), nil
}

func (b *pgBackend) run(opts pgx.TxOptions, lock bool, fn func(tx) error) error {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	t, err := b.pool.BeginTx(ctx, opts)
	if err != nil {
		return err
	}
	defer func() { _ = t.Rollback(ctx) }()
	if lock {
		if _, err := t.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", int64(lockID)); err != nil {
			return err
		}
	}
	if err := fn(pgTx{ctx: ctx, tx: t}); err != nil {
		return err
	}
	return t.Commit(ctx)
}

func (b *pgBackend) update(fn func(tx) error) error {
	return b.run(pgx.TxOptions{}, true, fn)
}

func (b *pgBackend) view(fn func(tx) error) error {
	return b.run(pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly}, false, fn)
}

func (b *pgBackend) Close() error {
	b.pool.Close()
	return nil
}

type pgTx struct {
	ctx context.Context
	tx  pgx.Tx
}

func (t pgTx) deck(id int) (*Deck, error) {
	var raw []byte
	err := t.tx.QueryRow(t.ctx, "SELECT doc FROM peitho_decks WHERE id = $1", id).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("deck %d: %w", id, ErrNotFound)
	}
	if err != nil {
		return nil, err
	}
	var d Deck
	return &d, json.Unmarshal(raw, &d)
}

func (t pgTx) putDeck(d *Deck) error {
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	_, err = t.tx.Exec(t.ctx, `INSERT INTO peitho_decks (id, doc, updated_at) VALUES ($1, $2, $3)
		ON CONFLICT (id) DO UPDATE SET doc = EXCLUDED.doc, updated_at = EXCLUDED.updated_at`, d.ID, raw, d.UpdatedAt)
	return err
}

func (t pgTx) decks() ([]Deck, error) {
	rows, err := t.tx.Query(t.ctx, "SELECT doc FROM peitho_decks")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Deck{}
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var d Deck
		if err := json.Unmarshal(raw, &d); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (t pgTx) nextDeckID() (int, error) {
	var n int
	err := t.tx.QueryRow(t.ctx, "SELECT COALESCE(MAX(id), 0) + 1 FROM peitho_decks").Scan(&n)
	return n, err
}

func (t pgTx) review(deckID int) (*review, error) {
	var raw []byte
	err := t.tx.QueryRow(t.ctx, "SELECT doc FROM peitho_reviews WHERE deck_id = $1", deckID).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return &review{}, nil
	}
	if err != nil {
		return nil, err
	}
	var r review
	return &r, json.Unmarshal(raw, &r)
}

func (t pgTx) putReview(deckID int, r *review) error {
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = t.tx.Exec(t.ctx, `INSERT INTO peitho_reviews (deck_id, doc) VALUES ($1, $2)
		ON CONFLICT (deck_id) DO UPDATE SET doc = EXCLUDED.doc`, deckID, raw)
	return err
}

func (t pgTx) putVersion(deckID, n int, html, source []byte) error {
	_, err := t.tx.Exec(t.ctx, "INSERT INTO peitho_versions (deck_id, number, html, source) VALUES ($1, $2, $3, $4)", deckID, n, html, source)
	return err
}

func (t pgTx) versionFile(deckID, n int, name string) ([]byte, error) {
	q := "SELECT html FROM peitho_versions WHERE deck_id = $1 AND number = $2"
	if name == "source.zip" {
		q = "SELECT source FROM peitho_versions WHERE deck_id = $1 AND number = $2"
	}
	var b []byte
	err := t.tx.QueryRow(t.ctx, q, deckID, n).Scan(&b)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, fmt.Errorf("deck %d version %d: %w", deckID, n, ErrNotFound)
	}
	return b, err
}

func (t pgTx) deleteBlob(key string) error {
	_, err := t.tx.Exec(t.ctx, "DELETE FROM peitho_blobs WHERE key = $1", key)
	return err
}

func (t pgTx) deleteVersion(deckID, n int) error {
	_, err := t.tx.Exec(t.ctx, "DELETE FROM peitho_versions WHERE deck_id = $1 AND number = $2", deckID, n)
	return err
}

func (t pgTx) deleteDeck(id int) error {
	for _, q := range []string{
		"DELETE FROM peitho_versions WHERE deck_id = $1",
		"DELETE FROM peitho_reviews WHERE deck_id = $1",
		"DELETE FROM peitho_decks WHERE id = $1",
	} {
		if _, err := t.tx.Exec(t.ctx, q, id); err != nil {
			return err
		}
	}
	return nil
}

func (t pgTx) blob(key string) ([]byte, error) {
	var b []byte
	err := t.tx.QueryRow(t.ctx, "SELECT data FROM peitho_blobs WHERE key = $1", key).Scan(&b)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return b, err
}

func (t pgTx) putBlob(key string, data []byte) error {
	_, err := t.tx.Exec(t.ctx, `INSERT INTO peitho_blobs (key, data) VALUES ($1, $2)
		ON CONFLICT (key) DO UPDATE SET data = EXCLUDED.data`, key, data)
	return err
}
