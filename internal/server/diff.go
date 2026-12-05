package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/mmornati/peitho/internal/access"
	"github.com/mmornati/peitho/internal/diff"
	"github.com/mmornati/peitho/internal/review"
)

// versionsParam reads ?from= and ?to= (0 when absent: the service picks).
func versionsParam(w http.ResponseWriter, r *http.Request) (from, to int, ok bool) {
	q := r.URL.Query()
	for _, p := range []struct {
		name string
		dst  *int
	}{{"from", &from}, {"to", &to}} {
		v := q.Get(p.name)
		if v == "" {
			continue
		}
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			writeError(w, http.StatusBadRequest, "invalid "+p.name+" version")
			return 0, 0, false
		}
		*p.dst = n
	}
	return from, to, true
}

func (s *Server) diffFor(w http.ResponseWriter, r *http.Request, page bool) (*review.Diff, bool) {
	d, _, ok := s.deckFor(w, r, access.Viewer, page)
	if !ok {
		return nil, false
	}
	from, to, ok := versionsParam(w, r)
	if !ok {
		return nil, false
	}
	if d.Latest() < 2 && from == 0 {
		writeError(w, http.StatusNotFound, fmt.Sprintf("deck %d has a single version: nothing to compare yet", d.ID))
		return nil, false
	}
	res, err := s.svc.Diff(d.ID, from, to)
	if err != nil {
		s.fail(w, err)
		return nil, false
	}
	return res, true
}

// getDiff answers what changed between two versions (default: the latest
// one and the one before).
func (s *Server) getDiff(w http.ResponseWriter, r *http.Request) {
	res, ok := s.diffFor(w, r, false)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// diffView is the page that shows a diff: slides side by side, text and
// Markdown.
func (s *Server) diffView(w http.ResponseWriter, r *http.Request) {
	d, u, ok := s.deckFor(w, r, access.Viewer, true)
	if !ok {
		return
	}
	cfg, _ := json.Marshal(map[string]any{
		"deck": d.ID, "title": d.Title, "latest": d.Latest(), "versions": d.Versions,
		"api": fmt.Sprintf("/api/decks/%d", d.ID), "base": fmt.Sprintf("/d/%d", d.ID),
		"user": u, "role": access.RoleOf(u, d).String(),
	})
	// The config goes in last, so that nothing in it (a deck title) can be
	// taken for the other placeholders.
	page := strings.Replace(diffPage, "/*CSS*/", diffCSS, 1)
	page = strings.Replace(page, "/*JS*/", diffJS, 1)
	page = strings.Replace(page, "/*CONFIG*/", "window.PEITHO_DIFF="+string(cfg)+";", 1)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	_, _ = w.Write([]byte(page)) //nolint:gosec // G705: embedded page; the config is JSON with HTML characters escaped
}

// diffFrame serves one side of a diff (?side=from or to) as the built deck,
// with the changed elements outlined and the slide controls hidden. Like the
// raw deck, it runs in a sandbox with an opaque origin.
func (s *Server) diffFrame(w http.ResponseWriter, r *http.Request) {
	res, ok := s.diffFor(w, r, true)
	if !ok {
		return
	}
	side := r.URL.Query().Get("side")
	if side != "from" && side != "to" {
		writeError(w, http.StatusBadRequest, "side must be from or to")
		return
	}
	version := res.To.Number
	if side == "from" {
		version = res.From.Number
	}
	html, _, err := s.svc.Store.HTML(res.DeckID, version)
	if err != nil {
		s.fail(w, err)
		return
	}
	style := frameCSS(res, side, r.URL.Query().Get("marks") != "0")
	out := bytes.Replace(html, []byte("</head>"), []byte("<style>"+style+"</style>\n</head>"), 1)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox allow-scripts; frame-ancestors 'self'")
	_, _ = w.Write(out) //nolint:gosec // G705: deck HTML is served on purpose, sandboxed
}

// Highlight colors: blue for added, terracotta for removed, ochre for changed.
// They differ in lightness as well as hue.
const (
	markAdded   = "outline:6px dashed #1d4ed8!important;outline-offset:10px;background-color:rgba(219,234,254,.6)!important;border-radius:6px"
	markRemoved = "outline:6px dashed #c2410c!important;outline-offset:10px;background-color:rgba(253,226,211,.7)!important;border-radius:6px;text-decoration:line-through"
	markFrom    = "outline:6px solid #c2410c!important;outline-offset:10px;background-color:rgba(253,226,211,.6)!important;border-radius:6px"
	markTo      = "outline:6px solid #b7791f!important;outline-offset:10px;background-color:rgba(253,243,220,.7)!important;border-radius:6px"
)

func frameCSS(res *review.Diff, side string, marks bool) string {
	var b strings.Builder
	b.WriteString(".pt-controls,.pt-progress,.pt-help,.pt-overview,.pt-notes-panel{display:none!important}")
	// Still frames: an animation caught at different moments would show up
	// as a change in the overlay.
	b.WriteString("*,*::before,*::after{animation:none!important;transition:none!important}")
	if !marks {
		return b.String()
	}
	for _, sl := range res.Slides {
		for _, e := range sl.Elements {
			var sid, rule string
			switch {
			case side == "to" && e.Status == diff.Added:
				sid, rule = e.ToSID, markAdded
			case side == "to" && e.Status == diff.Modified:
				sid, rule = e.ToSID, markTo
			case side == "from" && e.Status == diff.Removed:
				sid, rule = e.FromSID, markRemoved
			case side == "from" && e.Status == diff.Modified:
				sid, rule = e.FromSID, markFrom
			}
			if sid != "" {
				fmt.Fprintf(&b, "\n[data-sid=\"%s\"]{%s}", cssString(sid), rule)
			}
		}
	}
	return b.String()
}

// cssString escapes a value for a double-quoted CSS string: anything but
// letters, digits, '.', '_' and '-' becomes a CSS escape, so a sid cannot
// end the string, the rule or the style element.
func cssString(v string) string {
	var b strings.Builder
	for _, r := range v {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			fmt.Fprintf(&b, "\\%x ", r)
		}
	}
	return b.String()
}
