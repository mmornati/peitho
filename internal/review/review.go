// Package review is the application layer shared by the HTTP review server
// and the MCP server: publishing versions and handling comments and edits.
package review

import (
	"fmt"
	"sort"
	"strings"

	"github.com/mmornati/peitho/internal/access"
	"github.com/mmornati/peitho/internal/deck"
	"github.com/mmornati/peitho/internal/notify"
	"github.com/mmornati/peitho/internal/publish"
	"github.com/mmornati/peitho/internal/store"
)

// Service wraps a store. Comments, replies, status changes and versions go
// through it so that Notify hears about them.
type Service struct {
	Store  *store.Store
	Notify notify.Notifier // optional
	// Users, when set (sign-in on), returns the user known by an email, or
	// nil if the account may no longer use the server. Personal
	// notifications go only to people who may still open the deck.
	Users func(email string) *access.User
}

// emit notifies an event done by the person with email by (empty without
// authentication), on comment c if any.
func (s *Service) emit(deckID int, e notify.Event, by string, c *store.Comment) {
	if s.Notify == nil {
		return
	}
	e.DeckID = deckID
	if d, err := s.Store.Deck(deckID); err == nil {
		if e.DeckTitle == "" {
			e.DeckTitle = d.Title
		}
		e.Recipients = s.canOpen(d, Recipients(d, e.Kind, c, by))
		e.NoChannels = d.NoChannels || d.Confidential
		e.Confidential = d.Confidential
	}
	s.Notify.Notify(e)
}

// canOpen keeps the people who may still use the server and open the deck:
// someone removed from it, or who left the company, hears nothing more.
func (s *Service) canOpen(d *store.Deck, emails []string) []string {
	if s.Users == nil {
		return emails
	}
	out := emails[:0]
	for _, e := range emails {
		if u := s.Users(e); u != nil && access.RoleOf(u, d) >= access.Viewer {
			out = append(out, e)
		}
	}
	return out
}

// Recipients are the people to tell about an event, by email:
//   - a new comment: the owner and the editors, who act on comments;
//   - a reply or a status change: the people in the thread and the owner;
//   - a new version: the owner and every member.
//
// The person who acted is left out.
func Recipients(d *store.Deck, kind string, c *store.Comment, by string) []string {
	seen := map[string]bool{access.NormalizeEmail(by): true, "": true}
	var out []string
	add := func(email string) {
		email = access.NormalizeEmail(email)
		if !seen[email] {
			seen[email] = true
			out = append(out, email)
		}
	}
	add(d.Owner)
	members := make([]string, 0, len(d.Members))
	for m := range d.Members {
		members = append(members, m)
	}
	sort.Strings(members)
	switch kind {
	case notify.KindComment:
		for _, m := range members {
			if access.ParseRole(d.Members[m]) >= access.Editor {
				add(m)
			}
		}
	case notify.KindReply, notify.KindStatus:
		if c != nil {
			add(c.By)
			for _, r := range c.Replies {
				add(r.By)
			}
		}
	case notify.KindVersion:
		for _, m := range members {
			add(m)
		}
	}
	return out
}

// AddComment stores a comment and notifies.
func (s *Service) AddComment(deckID int, c store.Comment) (*store.Comment, error) {
	out, err := s.Store.AddComment(deckID, c)
	if err == nil {
		s.emit(deckID, notify.Event{Kind: notify.KindComment, CommentID: out.ID, Version: out.Version, Slide: out.Slide, Author: out.Author, Body: out.Body}, out.By, out)
	}
	return out, err
}

// Reply adds a reply to a comment and notifies.
func (s *Service) Reply(deckID, commentID int, r store.Reply) (*store.Comment, error) {
	out, err := s.Store.Reply(deckID, commentID, r)
	if err == nil {
		s.emit(deckID, notify.Event{Kind: notify.KindReply, CommentID: out.ID, Slide: out.Slide, Author: r.Author, Agent: r.Agent, Body: r.Body}, r.By, out)
	}
	return out, err
}

// SetCommentStatus resolves or reopens a comment and notifies. by is the
// name shown, email the signed-in user's address (empty without sign-in).
func (s *Service) SetCommentStatus(deckID, commentID int, status, by, email string, agent bool) (*store.Comment, error) {
	out, err := s.Store.SetCommentStatus(deckID, commentID, status, by)
	if err == nil {
		s.emit(deckID, notify.Event{Kind: notify.KindStatus, CommentID: out.ID, Slide: out.Slide, Author: by, Agent: agent, Status: out.Status, Version: out.ResolvedVersion}, email, out)
	}
	return out, err
}

// PublishRequest is a new version, given as source files.
type PublishRequest struct {
	DeckID  int // 0 creates a new deck
	Files   map[string][]byte
	Entry   string
	Author  string
	Message string
	Owner   string // email of the owner of a new deck
	By      string // email of the signed-in publisher (empty without sign-in)
	Agent   bool   // published by an agent (MCP)
}

// PublishResult describes the stored version.
type PublishResult struct {
	Deck     *store.Deck `json:"deck"`
	Version  int         `json:"version"`
	Warnings []string    `json:"warnings,omitempty"`
}

// Publish builds the source and stores it as a new version.
func (s *Service) Publish(req PublishRequest) (*PublishResult, error) {
	if req.Entry == "" {
		req.Entry = "slides.md"
	}
	built, err := publish.Build(req.Files, req.Entry)
	if err != nil {
		return nil, err
	}
	z, err := store.Zip(req.Files)
	if err != nil {
		return nil, err
	}
	entry, _ := store.CleanPath(req.Entry)
	d, err := s.Store.Publish(req.DeckID, store.Publication{
		Title: built.Title, Theme: built.Theme, Entry: entry,
		Author: req.Author, Message: req.Message, Owner: req.Owner, Slides: built.Slides,
		HTML: built.HTML, Source: z,
	})
	if err != nil {
		return nil, err
	}
	res := &PublishResult{Deck: d, Version: d.Latest()}
	if s.Notify != nil {
		s.emit(d.ID, notify.Event{Kind: notify.KindVersion, DeckTitle: d.Title, Version: res.Version, Author: req.Author, Agent: req.Agent, Body: req.Message, Changes: s.Changes(d.ID, res.Version)}, req.By, nil)
	}
	for _, i := range built.Issues {
		res.Warnings = append(res.Warnings, i.String())
	}
	return res, nil
}

// SlideContext is everything an agent needs to act on one slide.
type SlideContext struct {
	Notice   string          `json:"notice,omitempty"` // set by the MCP server
	DeckID   int             `json:"deckId"`
	Version  int             `json:"version"`
	Slide    string          `json:"slide"`
	Index    int             `json:"index"`
	Line     int             `json:"line"`
	Layout   string          `json:"layout"`
	Markdown string          `json:"markdown"`
	Notes    string          `json:"notes,omitempty"`
	Comments []store.Comment `json:"comments"`
	Edits    []store.Edit    `json:"edits"`
}

// Source returns the entry Markdown and the parsed deck of a version.
func (s *Service) Source(deckID, version int) (*store.Deck, map[string][]byte, *deck.Deck, int, error) {
	d, err := s.Store.Deck(deckID)
	if err != nil {
		return nil, nil, nil, 0, err
	}
	files, n, err := s.Store.SourceFiles(deckID, version)
	if err != nil {
		return nil, nil, nil, 0, err
	}
	parsed, err := deck.Parse(files[d.Entry])
	if err != nil {
		return nil, nil, nil, 0, err
	}
	return d, files, parsed, n, nil
}

// Slide returns the context of one slide of the latest version.
func (s *Service) Slide(deckID int, slideID string) (*SlideContext, error) {
	_, _, parsed, n, err := s.Source(deckID, 0)
	if err != nil {
		return nil, err
	}
	for _, sl := range parsed.Slides {
		if sl.ID != slideID {
			continue
		}
		ctx := &SlideContext{DeckID: deckID, Version: n, Slide: sl.ID, Index: sl.Index, Line: sl.Line, Layout: sl.Layout, Markdown: sl.Body, Notes: sl.Notes}
		comments, err := s.Store.Comments(deckID, "")
		if err != nil {
			return nil, err
		}
		ctx.Comments = []store.Comment{}
		for _, c := range comments {
			if c.Slide == slideID {
				ctx.Comments = append(ctx.Comments, c)
			}
		}
		edits, err := s.Store.Edits(deckID, "")
		if err != nil {
			return nil, err
		}
		ctx.Edits = []store.Edit{}
		for _, e := range edits {
			if e.Slide == slideID {
				ctx.Edits = append(ctx.Edits, e)
			}
		}
		return ctx, nil
	}
	ids := []string{}
	for _, sl := range parsed.Slides {
		ids = append(ids, sl.ID)
	}
	return nil, fmt.Errorf("slide %q not found in deck %d (slides: %s): %w", slideID, deckID, strings.Join(ids, ", "), store.ErrNotFound)
}
