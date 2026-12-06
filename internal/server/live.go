package server

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/mmornati/peitho/internal/access"
	"github.com/mmornati/peitho/internal/live"
)

// liveEvents streams what happens on a deck, and who is there, as
// Server-Sent Events: presence, comment, reply, status, edit and version.
func (s *Server) liveEvents(w http.ResponseWriter, r *http.Request) {
	d, u, ok := s.deckFor(w, r, access.Viewer, false)
	if !ok {
		return
	}
	events, cancel, ok := s.live.Subscribe(d.ID)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "too many people follow this deck live; the review panel still refreshes")
		return
	}
	defer cancel()
	rc := http.NewResponseController(w)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no") // nginx: do not buffer the stream
	w.WriteHeader(http.StatusOK)
	if _, err := fmt.Fprint(w, "retry: 3000\n\n"); err != nil || rc.Flush() != nil {
		return
	}
	ping := time.NewTicker(livePing)
	defer ping.Stop()
	for {
		var err error
		select {
		case <-r.Context().Done():
			return
		case m, open := <-events:
			if !open {
				return
			}
			// Data is JSON (one line) and the type one of ours: nothing to escape.
			_, err = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", m.Type, m.Data)
		case <-ping.C:
			// Access may have been taken away since the stream started.
			if !s.stillViewer(r, u, d.ID) {
				return
			}
			_, err = fmt.Fprint(w, ": ping\n\n")
		}
		if err != nil || rc.Flush() != nil {
			return
		}
	}
}

// livePing is how often a live stream is kept alive, and access checked again.
var livePing = 20 * time.Second

var tabID = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

// presence records which slide a browser tab is on (or that it left).
func (s *Server) presence(w http.ResponseWriter, r *http.Request) {
	d, u, ok := s.deckFor(w, r, access.Viewer, false)
	if !ok {
		return
	}
	var body struct {
		ID, Slide, Name string
		Leave           bool
	}
	if !readJSONBody(w, r, &body) {
		return
	}
	if !tabID.MatchString(body.ID) || utf8.RuneCountInString(body.Slide) > 200 {
		writeError(w, http.StatusBadRequest, "invalid presence")
		return
	}
	// The key never leaves the server: knowing someone's public id does
	// not let you move or remove them.
	sum := sha256.Sum256([]byte(emailOf(u) + "\x00" + body.ID))
	key := hex.EncodeToString(sum[:])
	public := key[:16]
	if body.Leave {
		s.live.Leave(d.ID, key)
		w.WriteHeader(http.StatusNoContent)
		return
	}
	name := strings.TrimSpace(truncate(body.Name, 60))
	if u != nil {
		name = u.Display()
	}
	if name == "" {
		name = "Anonymous"
	}
	if !s.live.Touch(d.ID, key, live.Presence{ID: public, Name: name, Slide: body.Slide}) {
		writeError(w, http.StatusServiceUnavailable, "too many people on this deck")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": public})
}

// stillViewer tells whether u may still see a deck: the deck was not
// unshared, and the account is still allowed on the server.
func (s *Server) stillViewer(r *http.Request, u *access.User, deckID int) bool {
	if s.auth == nil || u == nil {
		return true
	}
	// The session or token may have been revoked, the account removed
	// from the allowed list, an emergency access may have ended.
	if u = s.auth.UserFromRequest(r); u == nil {
		return false
	}
	d, err := s.svc.Store.Deck(deckID)
	return err == nil && access.RoleOf(u, d) >= access.Viewer
}
