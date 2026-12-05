// Package store keeps published decks, their versions, review comments and
// reviewer edits on the local file system.
//
// Layout of the data folder:
//
//	decks/<id>/deck.json          deck metadata and version list
//	decks/<id>/v<n>/index.html    built HTML of version n
//	decks/<id>/v<n>/source.zip    source files of version n
//	decks/<id>/review.json        comments and edits
//
// The store is safe for concurrent use by one process.
package store

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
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
	CreatedAt      time.Time `json:"createdAt"`
	Status         string    `json:"status"`
	AppliedVersion int       `json:"appliedVersion,omitempty"`
	Note           string    `json:"note,omitempty"`
}

type review struct {
	NextComment int       `json:"nextComment"`
	NextEdit    int       `json:"nextEdit"`
	Comments    []Comment `json:"comments"`
	Edits       []Edit    `json:"edits"`
}

// Store is a file-system store.
type Store struct {
	dir string
	mu  sync.Mutex
	now func() time.Time
}

// Open opens (and creates) a store in dir.
func Open(dir string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(dir, "decks"), 0o750); err != nil {
		return nil, err
	}
	return &Store{dir: dir, now: func() time.Time { return time.Now().UTC().Truncate(time.Second) }}, nil
}

func (s *Store) deckDir(id int) string {
	return filepath.Join(s.dir, "decks", strconv.Itoa(id))
}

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
	s.mu.Lock()
	defer s.mu.Unlock()

	var d *Deck
	if deckID == 0 {
		id, err := s.nextDeckID()
		if err != nil {
			return nil, err
		}
		d = &Deck{ID: id, CreatedAt: s.now(), Owner: p.Owner}
	} else {
		var err error
		if d, err = s.readDeck(deckID); err != nil {
			return nil, err
		}
	}
	n := d.Latest() + 1
	vdir := filepath.Join(s.deckDir(d.ID), "v"+strconv.Itoa(n))
	if err := os.MkdirAll(vdir, 0o750); err != nil {
		return nil, err
	}
	if err := writeAtomic(filepath.Join(vdir, "index.html"), p.HTML); err != nil {
		return nil, err
	}
	if err := writeAtomic(filepath.Join(vdir, "source.zip"), p.Source); err != nil {
		return nil, err
	}
	d.Title, d.Theme, d.Entry = p.Title, p.Theme, p.Entry
	d.UpdatedAt = s.now()
	d.Versions = append(d.Versions, Version{Number: n, CreatedAt: s.now(), Author: p.Author, Message: p.Message, Slides: p.Slides})
	if err := s.writeJSON(filepath.Join(s.deckDir(d.ID), "deck.json"), d); err != nil {
		return nil, err
	}
	return d, nil
}

func (s *Store) nextDeckID() (int, error) {
	entries, err := os.ReadDir(filepath.Join(s.dir, "decks"))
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

// SetSharing replaces the members and link access of a deck.
func (s *Store) SetSharing(id int, members map[string]string, linkAccess string) (*Deck, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.readDeck(id)
	if err != nil {
		return nil, err
	}
	d.Members, d.LinkAccess = members, linkAccess
	if len(d.Members) == 0 {
		d.Members = nil
	}
	if err := s.writeJSON(filepath.Join(s.deckDir(d.ID), "deck.json"), d); err != nil {
		return nil, err
	}
	return d, nil
}

// Deck returns a deck by id.
func (s *Store) Deck(id int) (*Deck, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readDeck(id)
}

func (s *Store) readDeck(id int) (*Deck, error) {
	var d Deck
	if err := readJSON(filepath.Join(s.deckDir(id), "deck.json"), &d); err != nil {
		return nil, err
	}
	return &d, nil
}

// Decks lists all decks, most recently updated first.
func (s *Store) Decks() ([]Deck, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries, err := os.ReadDir(filepath.Join(s.dir, "decks"))
	if err != nil {
		return nil, err
	}
	out := []Deck{}
	for _, e := range entries {
		id, err := strconv.Atoi(e.Name())
		if err != nil {
			continue
		}
		d, err := s.readDeck(id)
		if err != nil {
			continue
		}
		out = append(out, *d)
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].UpdatedAt.After(out[j].UpdatedAt) || (out[i].UpdatedAt.Equal(out[j].UpdatedAt) && out[i].ID > out[j].ID)
	})
	return out, nil
}

// resolveVersion maps 0 to the latest version and checks that n exists.
func (s *Store) resolveVersion(d *Deck, n int) (int, error) {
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
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.readDeck(id)
	if err != nil {
		return nil, 0, err
	}
	n, err := s.resolveVersion(d, version)
	if err != nil {
		return nil, 0, err
	}
	b, err := os.ReadFile(filepath.Join(s.deckDir(id), "v"+strconv.Itoa(n), name)) //nolint:gosec // path built from validated ints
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
		n, err := s.resolveVersion(d, c.Version)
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
	r, err := s.readReviewLocked(deckID)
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
		n, err := s.resolveVersion(d, e.Version)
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
	r, err := s.readReviewLocked(deckID)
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

func (s *Store) readReviewLocked(deckID int) (*review, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.readDeck(deckID); err != nil {
		return nil, err
	}
	return s.readReview(deckID)
}

func (s *Store) readReview(deckID int) (*review, error) {
	r := &review{}
	err := readJSON(filepath.Join(s.deckDir(deckID), "review.json"), r)
	if errors.Is(err, ErrNotFound) {
		return r, nil
	}
	return r, err
}

func (s *Store) updateReview(deckID int, fn func(*Deck, *review) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.readDeck(deckID)
	if err != nil {
		return err
	}
	r, err := s.readReview(deckID)
	if err != nil {
		return err
	}
	if err := fn(d, r); err != nil {
		return err
	}
	return s.writeJSON(filepath.Join(s.deckDir(deckID), "review.json"), r)
}

func (s *Store) writeJSON(p string, v any) error {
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
