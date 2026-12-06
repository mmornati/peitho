package store

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
)

// Encryption at rest. With a master key (SetMasterKey), every deck gets its
// own random AES-256 key; the deck's versions (HTML and source) and its
// review (comments, edits) are sealed with it (AES-GCM), and the deck key is
// itself sealed with the master key and kept apart from the data. Deleting a
// deck deletes its key: what is left in the database or in a copy of the
// data folder cannot be read. Deck metadata (title, owner, members) stays in
// clear, to list and share decks.

var sealMagic = []byte("PTE1")

// ErrNoMasterKey is returned when sealed data is read without the key.
var ErrNoMasterKey = errors.New("this data is encrypted: set PEITHO_MASTER_KEY (the key it was written with)")

// SetMasterKey turns encryption on. The key must be at least 32 bytes;
// what is written from then on is sealed, what was written before is
// read as it is (see EncryptExisting).
func (s *Store) SetMasterKey(key []byte) error {
	if len(key) < 32 {
		return errors.New("the master key must be at least 32 bytes")
	}
	// The master key is a random secret, not a password: HKDF turns it
	// into the AES-256 key that seals the deck keys.
	k, err := hkdf.Key(sha256.New, key, nil, "peitho master key v1", 32)
	if err != nil {
		return err
	}
	block, err := aes.NewCipher(k)
	if err != nil {
		return err
	}
	s.master, err = cipher.NewGCM(block)
	return err
}

// Encrypted tells whether a master key is set.
func (s *Store) Encrypted() bool { return s.master != nil }

func seal(aead cipher.AEAD, plain []byte, ad string) ([]byte, error) {
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	out := append(append([]byte{}, sealMagic...), nonce...)
	return aead.Seal(out, nonce, plain, []byte(ad)), nil
}

func isSealed(b []byte) bool { return bytes.HasPrefix(b, sealMagic) }

func open(aead cipher.AEAD, b []byte, ad string) ([]byte, error) {
	b = b[len(sealMagic):]
	if len(b) < aead.NonceSize() {
		return nil, errors.New("sealed data too short")
	}
	out, err := aead.Open(nil, b[:aead.NonceSize()], b[aead.NonceSize():], []byte(ad))
	if err != nil {
		return nil, fmt.Errorf("cannot decrypt %s (wrong PEITHO_MASTER_KEY?): %w", ad, err)
	}
	return out, nil
}

func deckKeyName(id int) string { return fmt.Sprintf("auth/deckkeys/%d.key", id) }

// sealTx seals and opens the content of decks around a backend transaction.
type sealTx struct {
	tx
	master cipher.AEAD
	keys   map[int]cipher.AEAD
}

func (s *Store) seal(t tx) tx { return &sealTx{tx: t, master: s.master, keys: map[int]cipher.AEAD{}} }

// deckKey returns the key of a deck, creating it when create is set. It
// returns nil when the deck has no key (its data is in clear).
func (t *sealTx) deckKey(id int, create bool) (cipher.AEAD, error) {
	if k := t.keys[id]; k != nil {
		return k, nil
	}
	wrapped, err := t.blob(deckKeyName(id))
	var raw []byte
	switch {
	case errors.Is(err, ErrNotFound):
		if !create {
			return nil, nil
		}
		raw = make([]byte, 32)
		if _, err := rand.Read(raw); err != nil {
			return nil, err
		}
		w, err := seal(t.master, raw, deckKeyName(id))
		if err != nil {
			return nil, err
		}
		if err := t.putBlob(deckKeyName(id), w); err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	case t.master == nil:
		return nil, ErrNoMasterKey
	default:
		if raw, err = open(t.master, wrapped, deckKeyName(id)); err != nil {
			return nil, err
		}
	}
	block, err := aes.NewCipher(raw)
	if err != nil {
		return nil, err
	}
	k, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	t.keys[id] = k
	return k, nil
}

// sealFor seals b for a deck when encryption is on.
func (t *sealTx) sealFor(id int, b []byte, ad string) ([]byte, error) {
	if t.master == nil {
		return b, nil
	}
	k, err := t.deckKey(id, true)
	if err != nil {
		return nil, err
	}
	return seal(k, b, fmt.Sprintf("deck:%d:%s", id, ad))
}

// openFor opens b if it is sealed.
func (t *sealTx) openFor(id int, b []byte, ad string) ([]byte, error) {
	if !isSealed(b) {
		return b, nil
	}
	if t.master == nil {
		return nil, ErrNoMasterKey
	}
	k, err := t.deckKey(id, false)
	if err != nil {
		return nil, err
	}
	if k == nil {
		return nil, fmt.Errorf("deck %d: its key is gone (deleted deck)", id)
	}
	return open(k, b, fmt.Sprintf("deck:%d:%s", id, ad))
}

func (t *sealTx) putVersion(deckID, n int, html, source []byte) error {
	h, err := t.sealFor(deckID, html, fmt.Sprintf("v%d/index.html", n))
	if err != nil {
		return err
	}
	src, err := t.sealFor(deckID, source, fmt.Sprintf("v%d/source.zip", n))
	if err != nil {
		return err
	}
	return t.tx.putVersion(deckID, n, h, src)
}

func (t *sealTx) versionFile(deckID, n int, name string) ([]byte, error) {
	b, err := t.tx.versionFile(deckID, n, name)
	if err != nil {
		return nil, err
	}
	return t.openFor(deckID, b, fmt.Sprintf("v%d/%s", n, name))
}

func (t *sealTx) review(deckID int) (*review, error) {
	r, err := t.tx.review(deckID)
	if err != nil || len(r.Sealed) == 0 {
		return r, err
	}
	b, err := t.openFor(deckID, r.Sealed, "review")
	if err != nil {
		return nil, err
	}
	var out review
	return &out, json.Unmarshal(b, &out)
}

func (t *sealTx) putReview(deckID int, r *review) error {
	if t.master == nil {
		return t.tx.putReview(deckID, r)
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	sealed, err := t.sealFor(deckID, b, "review")
	if err != nil {
		return err
	}
	return t.tx.putReview(deckID, &review{Sealed: sealed})
}

// deleteDeck deletes the deck and its key.
func (t *sealTx) deleteDeck(id int) error {
	if err := t.tx.deleteDeck(id); err != nil {
		return err
	}
	delete(t.keys, id)
	return t.deleteBlob(deckKeyName(id))
}

// EncryptExisting seals the decks written before the master key was set.
// It returns how many decks it sealed.
func (s *Store) EncryptExisting() (int, error) {
	if s.master == nil {
		return 0, errors.New("no master key")
	}
	decks, err := s.Decks()
	if err != nil {
		return 0, err
	}
	n := 0
	for _, d := range decks {
		err := s.update(func(t tx) error {
			st := t.(*sealTx)
			if _, err := st.blob(deckKeyName(d.ID)); err == nil {
				return nil // already sealed
			}
			r, err := st.review(d.ID)
			if err != nil {
				return err
			}
			files := map[int][2][]byte{}
			for _, v := range d.Versions {
				h, err := st.versionFile(d.ID, v.Number, "index.html")
				if err != nil {
					return err
				}
				src, err := st.versionFile(d.ID, v.Number, "source.zip")
				if err != nil {
					return err
				}
				files[v.Number] = [2][]byte{h, src}
			}
			for num, f := range files {
				if err := st.deleteVersion(d.ID, num); err != nil {
					return err
				}
				if err := st.putVersion(d.ID, num, f[0], f[1]); err != nil {
					return err
				}
			}
			n++
			return st.putReview(d.ID, r)
		})
		if err != nil {
			return n, fmt.Errorf("deck %d: %w", d.ID, err)
		}
	}
	return n, nil
}
