package store

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"sync"
)

// fileBackend keeps everything in a data folder. Writes are serialized by a
// mutex, so one process at a time may use a folder.
type fileBackend struct {
	dir string
	mu  sync.RWMutex
}

// Open opens (and creates) a store in a data folder.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(dir, "decks"), 0o750); err != nil {
		return nil, err
	}
	return newStore(&fileBackend{dir: dir}), nil
}

func (b *fileBackend) update(fn func(tx) error) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return fn(fileTx{b})
}

func (b *fileBackend) view(fn func(tx) error) error {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return fn(fileTx{b})
}

func (b *fileBackend) Close() error { return nil }

type fileTx struct{ b *fileBackend }

func (t fileTx) deckDir(id int) string {
	return filepath.Join(t.b.dir, "decks", strconv.Itoa(id))
}

func (t fileTx) deck(id int) (*Deck, error) {
	var d Deck
	if err := readJSON(filepath.Join(t.deckDir(id), "deck.json"), &d); err != nil {
		return nil, err
	}
	return &d, nil
}

func (t fileTx) putDeck(d *Deck) error {
	if err := os.MkdirAll(t.deckDir(d.ID), 0o750); err != nil {
		return err
	}
	return writeJSON(filepath.Join(t.deckDir(d.ID), "deck.json"), d)
}

func (t fileTx) decks() ([]Deck, error) {
	entries, err := os.ReadDir(filepath.Join(t.b.dir, "decks"))
	if err != nil {
		return nil, err
	}
	out := []Deck{}
	for _, e := range entries {
		id, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		d, err := t.deck(id)
		if err != nil {
			continue
		}
		out = append(out, *d)
	}
	return out, nil
}

func (t fileTx) nextDeckID() (int, error) {
	entries, err := os.ReadDir(filepath.Join(t.b.dir, "decks"))
	if err != nil {
		return 0, err
	}
	maxID := 0
	for _, e := range entries {
		if n, err := strconv.Atoi(e.Name()); err == nil && n > maxID {
			maxID = n
		}
	}
	return maxID + 1, nil
}

func (t fileTx) review(deckID int) (*review, error) {
	r := &review{}
	err := readJSON(filepath.Join(t.deckDir(deckID), "review.json"), r)
	if errors.Is(err, ErrNotFound) {
		return r, nil
	}
	return r, err
}

func (t fileTx) putReview(deckID int, r *review) error {
	return writeJSON(filepath.Join(t.deckDir(deckID), "review.json"), r)
}

func (t fileTx) putVersion(deckID, n int, html, source []byte) error {
	vdir := filepath.Join(t.deckDir(deckID), "v"+strconv.Itoa(n))
	if err := os.MkdirAll(vdir, 0o750); err != nil {
		return err
	}
	if err := writeAtomic(filepath.Join(vdir, "index.html"), html); err != nil {
		return err
	}
	return writeAtomic(filepath.Join(vdir, "source.zip"), source)
}

func (t fileTx) versionFile(deckID, n int, name string) ([]byte, error) {
	return os.ReadFile(filepath.Join(t.deckDir(deckID), "v"+strconv.Itoa(n), name)) //nolint:gosec // path built from validated ints and constant names
}

func (t fileTx) blob(key string) ([]byte, error) {
	b, err := os.ReadFile(filepath.Join(t.b.dir, filepath.FromSlash(key))) //nolint:gosec // keys are checked by checkBlobKey
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	return b, err
}

func (t fileTx) putBlob(key string, data []byte) error {
	p := filepath.Join(t.b.dir, filepath.FromSlash(key))
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return writeAtomic(p, data)
}

func (t fileTx) deleteBlob(key string) error {
	err := os.Remove(filepath.Join(t.b.dir, filepath.FromSlash(key)))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func (t fileTx) deleteVersion(deckID, n int) error {
	return os.RemoveAll(filepath.Join(t.deckDir(deckID), "v"+strconv.Itoa(n)))
}

func (t fileTx) deleteDeck(id int) error {
	return os.RemoveAll(t.deckDir(id))
}

func writeJSON(p string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(p, b)
}

func readJSON(p string, v any) error {
	b, err := os.ReadFile(p) //nolint:gosec // paths are built by the store
	if errors.Is(err, os.ErrNotExist) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func writeAtomic(p string, data []byte) error {
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}
