// Package store keeps published decks, their versions, review comments and
// reviewer edits, in a data folder (Open) or in PostgreSQL (OpenPostgres).
//
// Layout of the data folder:
//
//	decks/<id>/deck.json          deck metadata and version list
//	decks/<id>/v<n>/index.html    built HTML of version n
//	decks/<id>/v<n>/source.zip    source files of version n
//	decks/<id>/review.json        comments and edits
//	auth/...                      blobs of the auth package (tokens, keys)
//
// Both backends run the same logic below inside a transaction: the folder
// backend serializes writes with a mutex (one process per folder), the
// PostgreSQL one with an advisory lock (any number of server instances).
package store

import (
	"archive/zip"
	"bytes"
	"crypto/cipher"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ErrNotFound is returned for unknown decks, versions, comments or edits.
var ErrNotFound = errors.New("not found")

// Version is one published build of a deck.
type Version struct {
	Number    int       `json:"number"`
	CreatedAt time.Time `json:"createdAt"`
	Author    string    `json:"author,omitempty"`
	Message   string    `json:"message,omitempty"`
	Slides    int       `json:"slides"`
}

// Deck is a published presentation.
type Deck struct {
	ID        int       `json:"id"`
	Title     string    `json:"title"`
	Theme     string    `json:"theme"`
	Entry     string    `json:"entry"` // path of the Markdown file inside the source zip
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
	Versions  []Version `json:"versions"`
	// Owner is the email of the person who created the deck (empty when
	// the server ran without authentication).
	Owner string `json:"owner,omitempty"`
	// Members maps an email to a role name (viewer, commenter, editor).
	Members map[string]string `json:"members,omitempty"`
	// LinkAccess is the role of every signed-in user ("" = members only).
	LinkAccess string `json:"linkAccess,omitempty"`
	// NoChannels keeps the events of the deck out of the webhooks (Slack,
	// Google Chat): for confidential decks.
	NoChannels bool `json:"noChannels,omitempty"`
	// Emergency lists the temporary accesses that administrators opened on
	// the deck to read it (they manage decks without seeing their content).
	Emergency []Grant `json:"emergency,omitempty"`
	// Confidential decks cannot be shared with everyone signed in, never go
	// to chat channels, carry no excerpt in emails, and only their editors
	// download them.
	Confidential bool `json:"confidential,omitempty"`
	// MemberUntil ends the access of members at a date (email -> time).
	MemberUntil map[string]time.Time `json:"memberUntil,omitempty"`
	// ExpiresAt deletes the deck at that time (nil: kept).
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	// MaxVersion is the highest version number ever used, so that the
	// number of a deleted version is never given again.
	MaxVersion int `json:"maxVersion,omitempty"`
}

// Grant is a temporary access of an administrator to a deck's content,
// opened with a reason and logged.
type Grant struct {
	Email  string    `json:"email"`
	Reason string    `json:"reason"`
	At     time.Time `json:"at"`
	Until  time.Time `json:"until"`
}

// Latest returns the latest version number.
func (d *Deck) Latest() int {
	if len(d.Versions) == 0 {
		return 0
	}
	return d.Versions[len(d.Versions)-1].Number
}

// Reply is a message in a comment thread.
type Reply struct {
	Author    string    `json:"author"`
	Body      string    `json:"body"`
	Agent     bool      `json:"agent,omitempty"`
	By        string    `json:"by,omitempty"` // email of the signed-in user, when authentication is on
	CreatedAt time.Time `json:"createdAt"`
}

// Comment statuses.
const (
	StatusOpen     = "open"
	StatusResolved = "resolved"
)

// Comment is a review thread anchored to one element of one slide.
type Comment struct {
	ID              int       `json:"id"`
	Version         int       `json:"version"`
	Slide           string    `json:"slide"`
	SID             string    `json:"sid,omitempty"`
	Quote           string    `json:"quote,omitempty"`
	Body            string    `json:"body"`
	Author          string    `json:"author"`
	By              string    `json:"by,omitempty"` // email of the signed-in author, when authentication is on
	CreatedAt       time.Time `json:"createdAt"`
	Status          string    `json:"status"`
	ResolvedBy      string    `json:"resolvedBy,omitempty"`
	ResolvedVersion int       `json:"resolvedVersion,omitempty"`
	Replies         []Reply   `json:"replies"`
}

// Edit statuses.
const (
	EditPending  = "pending"
	EditApplied  = "applied"
	EditRejected = "rejected"
)

// Edit is a text change made by a reviewer directly on the rendered deck.
// It is not applied to the source until an agent (or the author) does it.
type Edit struct {
	ID             int       `json:"id"`
	Version        int       `json:"version"`
	Slide          string    `json:"slide"`
	SID            string    `json:"sid"`
	Before         string    `json:"before"`
	After          string    `json:"after"`
	Author         string    `json:"author"`
	By             string    `json:"by,omitempty"` // email of the signed-in author, when authentication is on
	CreatedAt      time.Time `json:"createdAt"`
	Status         string    `json:"status"`
	AppliedVersion int       `json:"appliedVersion,omitempty"`
	Note           string    `json:"note,omitempty"`
}

type review struct {
	// Sealed holds the whole review, encrypted, when encryption is on.
	Sealed      []byte    `json:"sealed,omitempty"`
	NextComment int       `json:"nextComment"`
	NextEdit    int       `json:"nextEdit"`
	Comments    []Comment `json:"comments"`
	Edits       []Edit    `json:"edits"`
}

// Store is the deck store.
type Store struct {
	b      backend
	now    func() time.Time
	master cipher.AEAD // nil: data in clear
}

func (s *Store) update(fn func(tx) error) error {
	return s.b.update(func(t tx) error { return fn(s.seal(t)) })
}

func (s *Store) view(fn func(tx) error) error {
	return s.b.view(func(t tx) error { return fn(s.seal(t)) })
}

// backend is where the store keeps its data.
type backend interface {
	// update runs fn with exclusive write access.
	update(fn func(tx) error) error
	// view runs fn with read access.
	view(fn func(tx) error) error
	Close() error
}

// tx is the view of the data inside update or view.
type tx interface {
	deck(id int) (*Deck, error) // ErrNotFound when missing
	putDeck(d *Deck) error
	decks() ([]Deck, error)
	nextDeckID() (int, error)
	review(deckID int) (*review, error) // empty review when missing
	putReview(deckID int, r *review) error
	putVersion(deckID, n int, html, source []byte) error
	versionFile(deckID, n int, name string) ([]byte, error)
	blob(key string) ([]byte, error) // ErrNotFound when missing
	putBlob(key string, data []byte) error
	deleteBlob(key string) error
	deleteVersion(deckID, n int) error
	deleteDeck(id int) error // the deck, its versions and its review
}

func newStore(b backend) *Store {
	return &Store{b: b, now: func() time.Time { return time.Now().UTC().Truncate(time.Second) }}
}

// Close releases the backend (database connections).
func (s *Store) Close() error { return s.b.Close() }

// Publication is what a new version needs.
type Publication struct {
	Title   string
	Theme   string
	Entry   string
	Author  string
	Message string
	Owner   string // owner of a new deck
	Slides  int
	HTML    []byte
	Source  []byte // zip archive
}

// Publish stores a new version. deckID 0 creates a new deck.
func (s *Store) Publish(deckID int, p Publication) (*Deck, error) {
	var out *Deck
	err := s.update(func(t tx) error {
		var d *Deck
		if deckID == 0 {
			id, err := t.nextDeckID()
			if err != nil {
				return err
			}
			// The number of a deleted deck is never given again.
			if b, err := t.blob(lastDeletedKey); err == nil {
				if last, _ := strconv.Atoi(string(b)); last >= id {
					id = last + 1
				}
			}
			d = &Deck{ID: id, CreatedAt: s.now(), Owner: p.Owner}
		} else {
			var err error
			if d, err = t.deck(deckID); err != nil {
				return err
			}
		}
		n := max(d.Latest(), d.MaxVersion) + 1
		d.MaxVersion = n
		if err := t.putVersion(d.ID, n, p.HTML, p.Source); err != nil {
			return err
		}
		d.Title, d.Theme, d.Entry = p.Title, p.Theme, p.Entry
		d.UpdatedAt = s.now()
		d.Versions = append(d.Versions, Version{Number: n, CreatedAt: s.now(), Author: p.Author, Message: p.Message, Slides: p.Slides})
		if err := t.putDeck(d); err != nil {
			return err
		}
		out = d
		return nil
	})
	return out, err
}

// SetSharing replaces the members and link access of a deck.
func (s *Store) SetSharing(id int, members map[string]string, linkAccess string) (*Deck, error) {
	var out *Deck
	err := s.update(func(t tx) error {
		d, err := t.deck(id)
		if err != nil {
			return err
		}
		d.Members, d.LinkAccess = members, linkAccess
		if len(d.Members) == 0 {
			d.Members = nil
		}
		out = d
		return t.putDeck(d)
	})
	return out, err
}

// SetNoChannels turns the webhook notifications of a deck off (true) or on.
func (s *Store) SetNoChannels(id int, off bool) (*Deck, error) {
	var out *Deck
	err := s.update(func(t tx) error {
		d, err := t.deck(id)
		if err != nil {
			return err
		}
		d.NoChannels = off
		out = d
		return t.putDeck(d)
	})
	return out, err
}

// UpdateDeck changes the metadata of a deck (owner, sharing, grants) in
// one transaction.
func (s *Store) UpdateDeck(id int, fn func(*Deck) error) (*Deck, error) {
	var out *Deck
	err := s.update(func(t tx) error {
		d, err := t.deck(id)
		if err != nil {
			return err
		}
		if err := fn(d); err != nil {
			return err
		}
		out = d
		return t.putDeck(d)
	})
	return out, err
}

const lastDeletedKey = "auth/deleted-decks/last"

// DeleteDeck deletes a deck for good: its versions, comments, edits, its
// activity and, when encryption is on, its key.
func (s *Store) DeleteDeck(id int) error {
	return s.update(func(t tx) error {
		if _, err := t.deck(id); err != nil {
			return err
		}
		if err := t.deleteDeck(id); err != nil {
			return err
		}
		if err := t.deleteBlob(fmt.Sprintf("auth/activity/deck-%d.json", id)); err != nil {
			return err
		}
		last := 0
		if b, err := t.blob(lastDeletedKey); err == nil {
			last, _ = strconv.Atoi(string(b))
		}
		return t.putBlob(lastDeletedKey, []byte(strconv.Itoa(max(last, id))))
	})
}

// DeleteVersion deletes one version of a deck (its HTML and source). The
// last remaining version cannot be deleted: delete the deck instead.
func (s *Store) DeleteVersion(id, n int) (*Deck, error) {
	var out *Deck
	err := s.update(func(t tx) error {
		d, err := t.deck(id)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(d.Versions, func(v Version) bool { return v.Number == n })
		if i < 0 {
			return fmt.Errorf("deck %d version %d: %w", id, n, ErrNotFound)
		}
		if len(d.Versions) == 1 {
			return errors.New("this is the only version of the deck: delete the deck instead")
		}
		if err := t.deleteVersion(id, n); err != nil {
			return err
		}
		d.MaxVersion = max(d.MaxVersion, d.Latest())
		d.Versions = slices.Delete(d.Versions, i, i+1)
		d.UpdatedAt = s.now()
		out = d
		return t.putDeck(d)
	})
	return out, err
}

// DeleteComment deletes a comment thread, replies included.
func (s *Store) DeleteComment(deckID, commentID int) error {
	return s.updateReview(deckID, func(_ *Deck, r *review) error {
		i := slices.IndexFunc(r.Comments, func(c Comment) bool { return c.ID == commentID })
		if i < 0 {
			return fmt.Errorf("comment %d: %w", commentID, ErrNotFound)
		}
		r.Comments = slices.Delete(r.Comments, i, i+1)
		return nil
	})
}

// Comment returns one comment of a deck.
func (s *Store) Comment(deckID, commentID int) (*Comment, error) {
	cs, err := s.Comments(deckID, "")
	if err != nil {
		return nil, err
	}
	for _, c := range cs {
		if c.ID == commentID {
			return &c, nil
		}
	}
	return nil, fmt.Errorf("comment %d: %w", commentID, ErrNotFound)
}

// Deck returns a deck by id.
func (s *Store) Deck(id int) (*Deck, error) {
	var out *Deck
	err := s.view(func(t tx) error {
		var err error
		out, err = t.deck(id)
		return err
	})
	return out, err
}

// Decks lists all decks, most recently updated first.
func (s *Store) Decks() ([]Deck, error) {
	var out []Deck
	err := s.view(func(t tx) error {
		var err error
		out, err = t.decks()
		return err
	})
	if out == nil {
		out = []Deck{}
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].UpdatedAt.After(out[j].UpdatedAt) || (out[i].UpdatedAt.Equal(out[j].UpdatedAt) && out[i].ID > out[j].ID)
	})
	return out, err
}

// resolveVersion maps 0 to the latest version and checks that n exists.
func resolveVersion(d *Deck, n int) (int, error) {
	if n == 0 {
		n = d.Latest()
	}
	for _, v := range d.Versions {
		if v.Number == n {
			return n, nil
		}
	}
	return 0, fmt.Errorf("deck %d version %d: %w", d.ID, n, ErrNotFound)
}

// HTML returns the built HTML of a version (0 = latest).
func (s *Store) HTML(id, version int) ([]byte, int, error) {
	return s.versionFile(id, version, "index.html")
}

// Source returns the source zip of a version (0 = latest).
func (s *Store) Source(id, version int) ([]byte, int, error) {
	return s.versionFile(id, version, "source.zip")
}

func (s *Store) versionFile(id, version int, name string) ([]byte, int, error) {
	var b []byte
	var n int
	err := s.view(func(t tx) error {
		d, err := t.deck(id)
		if err != nil {
			return err
		}
		if n, err = resolveVersion(d, version); err != nil {
			return err
		}
		b, err = t.versionFile(id, n, name)
		return err
	})
	return b, n, err
}

// SourceFiles returns the files of a version's source as a path -> content map.
func (s *Store) SourceFiles(id, version int) (map[string][]byte, int, error) {
	z, n, err := s.Source(id, version)
	if err != nil {
		return nil, 0, err
	}
	files, err := Unzip(z)
	return files, n, err
}

// AddComment creates a comment thread.
func (s *Store) AddComment(deckID int, c Comment) (*Comment, error) {
	if strings.TrimSpace(c.Body) == "" {
		return nil, errors.New("comment body is empty")
	}
	var out Comment
	err := s.updateReview(deckID, func(d *Deck, r *review) error {
		n, err := resolveVersion(d, c.Version)
		if err != nil {
			return err
		}
		r.NextComment++
		c.ID = r.NextComment
		c.Version = n
		c.CreatedAt = s.now()
		c.Status = StatusOpen
		c.Author = orAnonymous(c.Author)
		if c.Replies == nil {
			c.Replies = []Reply{}
		}
		r.Comments = append(r.Comments, c)
		out = c
		return nil
	})
	return &out, err
}

// Reply adds a reply to a comment.
func (s *Store) Reply(deckID, commentID int, rep Reply) (*Comment, error) {
	if strings.TrimSpace(rep.Body) == "" {
		return nil, errors.New("reply body is empty")
	}
	return s.updateComment(deckID, commentID, func(c *Comment, _ *Deck) error {
		rep.Author = orAnonymous(rep.Author)
		rep.CreatedAt = s.now()
		c.Replies = append(c.Replies, rep)
		return nil
	})
}

// SetCommentStatus resolves or reopens a comment. A resolution records the
// latest version, which is the one that addressed it.
func (s *Store) SetCommentStatus(deckID, commentID int, status, by string) (*Comment, error) {
	if status != StatusOpen && status != StatusResolved {
		return nil, fmt.Errorf("invalid status %q", status)
	}
	return s.updateComment(deckID, commentID, func(c *Comment, d *Deck) error {
		c.Status = status
		if status == StatusResolved {
			c.ResolvedBy = orAnonymous(by)
			c.ResolvedVersion = d.Latest()
		} else {
			c.ResolvedBy, c.ResolvedVersion = "", 0
		}
		return nil
	})
}

func (s *Store) updateComment(deckID, commentID int, fn func(*Comment, *Deck) error) (*Comment, error) {
	var out Comment
	err := s.updateReview(deckID, func(d *Deck, r *review) error {
		for i := range r.Comments {
			if r.Comments[i].ID == commentID {
				if err := fn(&r.Comments[i], d); err != nil {
					return err
				}
				out = r.Comments[i]
				return nil
			}
		}
		return fmt.Errorf("comment %d: %w", commentID, ErrNotFound)
	})
	return &out, err
}

// Comments lists the comments of a deck; status "" returns all.
func (s *Store) Comments(deckID int, status string) ([]Comment, error) {
	r, err := s.viewReview(deckID)
	if err != nil {
		return nil, err
	}
	out := []Comment{}
	for _, c := range r.Comments {
		if status == "" || c.Status == status {
			out = append(out, c)
		}
	}
	return out, nil
}

// AddEdit records a reviewer's inline text edit.
func (s *Store) AddEdit(deckID int, e Edit) (*Edit, error) {
	if e.SID == "" {
		return nil, errors.New("edit needs an element id (sid)")
	}
	if e.Before == e.After {
		return nil, errors.New("edit does not change the text")
	}
	var out Edit
	err := s.updateReview(deckID, func(d *Deck, r *review) error {
		n, err := resolveVersion(d, e.Version)
		if err != nil {
			return err
		}
		r.NextEdit++
		e.ID = r.NextEdit
		e.Version = n
		e.CreatedAt = s.now()
		e.Status = EditPending
		e.Author = orAnonymous(e.Author)
		r.Edits = append(r.Edits, e)
		out = e
		return nil
	})
	return &out, err
}

// SetEditStatus marks an edit as applied, rejected or pending again.
func (s *Store) SetEditStatus(deckID, editID int, status, note string) (*Edit, error) {
	if status != EditPending && status != EditApplied && status != EditRejected {
		return nil, fmt.Errorf("invalid status %q", status)
	}
	var out Edit
	err := s.updateReview(deckID, func(d *Deck, r *review) error {
		for i := range r.Edits {
			if r.Edits[i].ID == editID {
				r.Edits[i].Status = status
				r.Edits[i].Note = note
				r.Edits[i].AppliedVersion = 0
				if status == EditApplied {
					r.Edits[i].AppliedVersion = d.Latest()
				}
				out = r.Edits[i]
				return nil
			}
		}
		return fmt.Errorf("edit %d: %w", editID, ErrNotFound)
	})
	return &out, err
}

// Edits lists the edits of a deck; status "" returns all.
func (s *Store) Edits(deckID int, status string) ([]Edit, error) {
	r, err := s.viewReview(deckID)
	if err != nil {
		return nil, err
	}
	out := []Edit{}
	for _, e := range r.Edits {
		if status == "" || e.Status == status {
			out = append(out, e)
		}
	}
	return out, nil
}

func (s *Store) viewReview(deckID int) (*review, error) {
	var r *review
	err := s.view(func(t tx) error {
		if _, err := t.deck(deckID); err != nil {
			return err
		}
		var err error
		r, err = t.review(deckID)
		return err
	})
	return r, err
}

func (s *Store) updateReview(deckID int, fn func(*Deck, *review) error) error {
	return s.update(func(t tx) error {
		d, err := t.deck(deckID)
		if err != nil {
			return err
		}
		r, err := t.review(deckID)
		if err != nil {
			return err
		}
		if err := fn(d, r); err != nil {
			return err
		}
		return t.putReview(deckID, r)
	})
}

// Blob returns a small document kept for another package (the auth package
// keeps its tokens and keys here). Keys are paths such as "auth/tokens.json".
func (s *Store) Blob(key string) ([]byte, error) {
	if err := checkBlobKey(key); err != nil {
		return nil, err
	}
	var out []byte
	err := s.view(func(t tx) error {
		var err error
		out, err = t.blob(key)
		return err
	})
	return out, err
}

// UpdateBlob replaces a blob with fn(old) atomically; old is nil when the
// blob does not exist yet.
func (s *Store) UpdateBlob(key string, fn func(old []byte) ([]byte, error)) error {
	if err := checkBlobKey(key); err != nil {
		return err
	}
	return s.update(func(t tx) error {
		old, err := t.blob(key)
		if err != nil && !errors.Is(err, ErrNotFound) {
			return err
		}
		data, err := fn(old)
		if err != nil {
			return err
		}
		return t.putBlob(key, data)
	})
}

func checkBlobKey(key string) error {
	c, err := CleanPath(key)
	if err != nil || c != key || !strings.HasPrefix(key, "auth/") || strings.Contains(key, "..") {
		return fmt.Errorf("invalid blob key %q", key)
	}
	return nil
}

func orAnonymous(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "Anonymous"
	}
	return s
}

// MaxSourceSize bounds the uncompressed size of a source archive.
const MaxSourceSize = 64 << 20

// Unzip reads a zip archive into memory, rejecting unsafe paths.
func Unzip(z []byte) (map[string][]byte, error) {
	r, err := zip.NewReader(bytes.NewReader(z), int64(len(z)))
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{}
	var total int64
	for _, f := range r.File {
		if f.FileInfo().IsDir() {
			continue
		}
		// Stricter than CleanPath: no ".." anywhere in an entry name, even
		// inside a file name, so no entry can ever point outside the deck.
		if strings.Contains(f.Name, "..") {
			return nil, fmt.Errorf("unsafe path %q", f.Name)
		}
		name, err := CleanPath(f.Name)
		if err != nil {
			return nil, err
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		b, err := io.ReadAll(io.LimitReader(rc, MaxSourceSize-total+1))
		_ = rc.Close()
		if err != nil {
			return nil, err
		}
		total += int64(len(b))
		if total > MaxSourceSize {
			return nil, errors.New("source archive is too large")
		}
		files[name] = b
	}
	return files, nil
}

// Zip writes files into a zip archive, sorted by path.
func Zip(files map[string][]byte) ([]byte, error) {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	var buf bytes.Buffer
	w := zip.NewWriter(&buf)
	for _, n := range names {
		clean, err := CleanPath(n)
		if err != nil {
			return nil, err
		}
		fw, err := w.Create(clean)
		if err != nil {
			return nil, err
		}
		if _, err := fw.Write(files[n]); err != nil {
			return nil, err
		}
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// CleanPath normalizes a relative slash path and rejects escapes.
func CleanPath(p string) (string, error) {
	p = strings.ReplaceAll(p, `\`, "/")
	c := path.Clean("/" + p)[1:]
	if c == "" || c == "." || strings.HasPrefix(p, "/") {
		return "", fmt.Errorf("unsafe path %q", p)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return "", fmt.Errorf("unsafe path %q", p)
		}
	}
	return c, nil
}
