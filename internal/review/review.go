// Package review is the application layer shared by the HTTP review server
// and the MCP server: publishing versions and handling comments and edits.
package review

import (
	"fmt"
	"strings"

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
}

func (s *Service) emit(deckID int, e notify.Event) {
	if s.Notify == nil {
		return
	}
	e.DeckID = deckID
	if e.DeckTitle == "" {
		if d, err := s.Store.Deck(deckID); err == nil {
			e.DeckTitle = d.Title
		}
	}
	s.Notify.Notify(e)
}

// AddComment stores a comment and notifies.
func (s *Service) AddComment(deckID int, c store.Comment) (*store.Comment, error) {
	out, err := s.Store.AddComment(deckID, c)
	if err == nil {
		s.emit(deckID, notify.Event{Kind: notify.KindComment, CommentID: out.ID, Version: out.Version, Slide: out.Slide, Author: out.Author, Body: out.Body})
	}
	return out, err
}

// Reply adds a reply to a comment and notifies.
func (s *Service) Reply(deckID, commentID int, r store.Reply) (*store.Comment, error) {
	out, err := s.Store.Reply(deckID, commentID, r)
	if err == nil {
		s.emit(deckID, notify.Event{Kind: notify.KindReply, CommentID: out.ID, Slide: out.Slide, Author: r.Author, Agent: r.Agent, Body: r.Body})
	}
	return out, err
}

// SetCommentStatus resolves or reopens a comment and notifies.
func (s *Service) SetCommentStatus(deckID, commentID int, status, by string, agent bool) (*store.Comment, error) {
	out, err := s.Store.SetCommentStatus(deckID, commentID, status, by)
	if err == nil {
		s.emit(deckID, notify.Event{Kind: notify.KindStatus, CommentID: out.ID, Slide: out.Slide, Author: by, Agent: agent, Status: out.Status, Version: out.ResolvedVersion})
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
		s.emit(d.ID, notify.Event{Kind: notify.KindVersion, DeckTitle: d.Title, Version: res.Version, Author: req.Author, Agent: req.Agent, Body: req.Message, Changes: s.Changes(d.ID, res.Version)})
	}
	for _, i := range built.Issues {
		res.Warnings = append(res.Warnings, i.String())
	}
	return res, nil
}

// SlideContext is everything an agent needs to act on one slide.
type SlideContext struct {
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
