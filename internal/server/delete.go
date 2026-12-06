package server

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/mmornati/peitho/internal/access"
	"github.com/mmornati/peitho/internal/audit"
)

// deleteDeck deletes a deck for good: its owner or an admin.
func (s *Server) deleteDeck(w http.ResponseWriter, r *http.Request) {
	d, ok := s.managedDeck(w, r)
	if !ok {
		return
	}
	if err := s.svc.Store.DeleteDeck(d.ID); err != nil {
		s.fail(w, err)
		return
	}
	s.Audit.Record(r.Context(), audit.Event{Action: audit.DeckDelete, Deck: d.ID, Target: d.Owner, Detail: "title: " + d.Title})
	s.log.Info("deck deleted", "deck", d.ID)
	writeJSON(w, http.StatusOK, map[string]any{"deck": d.ID, "deleted": true})
}

// deleteVersion deletes one version (a file published by mistake): the
// owner only.
func (s *Server) deleteVersion(w http.ResponseWriter, r *http.Request) {
	d, _, ok := s.deckFor(w, r, access.Owner, false)
	if !ok {
		return
	}
	n, ok := intParam(w, r, "version")
	if !ok {
		return
	}
	out, err := s.svc.Store.DeleteVersion(d.ID, n)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.Audit.Record(r.Context(), audit.Event{Action: audit.VersionDelete, Deck: d.ID, Version: n})
	writeJSON(w, http.StatusOK, out)
}

// deleteComment deletes a comment thread: its author or the deck's owner.
func (s *Server) deleteComment(w http.ResponseWriter, r *http.Request) {
	d, u, ok := s.deckFor(w, r, access.Commenter, false)
	if !ok {
		return
	}
	cid, ok := intParam(w, r, "cid")
	if !ok {
		return
	}
	c, err := s.svc.Store.Comment(d.ID, cid)
	if err != nil {
		s.fail(w, err)
		return
	}
	if access.RoleOf(u, d) < access.Owner && (u == nil || c.By == "" || access.NormalizeEmail(c.By) != u.Email) {
		writeError(w, http.StatusForbidden, "only the author of a comment or the deck's owner deletes it")
		return
	}
	if err := s.svc.Store.DeleteComment(d.ID, cid); err != nil {
		s.fail(w, err)
		return
	}
	s.Audit.Record(r.Context(), audit.Event{Action: audit.CommentDelete, Deck: d.ID, Detail: fmt.Sprintf("comment %d", cid)})
	writeJSON(w, http.StatusOK, map[string]any{"deck": d.ID, "comment": cid, "deleted": true})
}

// DeleteExpired deletes the decks whose expiry date has passed.
func (s *Server) DeleteExpired(ctx context.Context, now time.Time) int {
	decks, err := s.svc.Store.Decks()
	if err != nil {
		s.log.Warn("expired decks", "err", err)
		return 0
	}
	n := 0
	for _, d := range decks {
		if d.ExpiresAt == nil || now.Before(*d.ExpiresAt) {
			continue
		}
		if err := s.svc.Store.DeleteDeck(d.ID); err != nil {
			s.log.Warn("expired deck not deleted", "deck", d.ID, "err", err)
			continue
		}
		s.Audit.Record(ctx, audit.Event{Action: audit.DeckDelete, Deck: d.ID, Actor: "peitho", Target: d.Owner, Detail: "expired on " + d.ExpiresAt.Format(time.DateOnly)})
		s.log.Info("expired deck deleted", "deck", d.ID)
		n++
	}
	return n
}

// SweepExpired deletes expired decks every interval until ctx ends.
func (s *Server) SweepExpired(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		s.DeleteExpired(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}
