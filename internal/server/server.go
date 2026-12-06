// Package server is the Peitho review server: it hosts published decks,
// injects the review widget, exposes a JSON API and mounts the MCP server.
package server

import (
	"bytes"
	"crypto/rand"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"

	"github.com/mmornati/peitho/internal/access"
	"github.com/mmornati/peitho/internal/audit"
	"github.com/mmornati/peitho/internal/auth"
	"github.com/mmornati/peitho/internal/live"
	"github.com/mmornati/peitho/internal/notify"
	"github.com/mmornati/peitho/internal/review"
	"github.com/mmornati/peitho/internal/store"
)

//go:embed assets/review.js
var reviewJS string

//go:embed assets/review.css
var reviewCSS string

//go:embed assets/deck.html
var deckPage string

//go:embed assets/bridge.js
var bridgeJS string

//go:embed assets/bridge.css
var bridgeCSS string

//go:embed assets/diff.html
var diffPage string

//go:embed assets/diff.js
var diffJS string

//go:embed assets/diff.css
var diffCSS string

//go:embed assets/dashboard.html.tmpl
var dashboardSrc string

var dashboardTmpl = template.Must(template.New("dashboard").Funcs(template.FuncMap{
	"date": func(t time.Time) string { return t.Local().Format("2006-01-02 15:04") },
}).Parse(dashboardSrc))

// MaxUpload bounds a publish request.
const MaxUpload = store.MaxSourceSize + (1 << 20)

// Server serves the review UI and API.
type Server struct {
	svc  *review.Service
	log  *slog.Logger
	mux  *http.ServeMux
	auth *auth.Auth // nil: no authentication (local, single user)
	live *live.Hub
	// DeckNetwork lets decks load resources from other sites (remote images,
	// web fonts, videos, API calls). Off: a deck reaches nothing outside its
	// own file, so its scripts cannot send what they show anywhere.
	DeckNetwork bool
	// Audit records who opened, downloaded, published or shared decks, and
	// what admins did (nil: no audit log).
	Audit *audit.Log
	// TrustedProxies are the reverse proxies whose X-Forwarded-For gives the
	// address of the client (audit log, rate limits).
	TrustedProxies []netip.Prefix
	// NoRateLimit turns the rate limits off.
	NoRateLimit bool
}

// New creates a server. mcp, when not nil, is mounted on /mcp. a, when not
// nil, turns on sign-in: every page and API call then needs a user with the
// right role on the deck, and /mcp needs an OAuth or CLI bearer token.
func New(svc *review.Service, log *slog.Logger, mcp http.Handler, a *auth.Auth) *Server {
	s := &Server{svc: svc, log: log, mux: http.NewServeMux(), auth: a, live: live.New()}
	// The review events of the service also go to the live streams.
	if svc.Notify != nil {
		svc.Notify = notify.Multi{svc.Notify, s.live}
	} else {
		svc.Notify = s.live
	}
	s.routes(mcp)
	return s
}

// Close ends the live streams, so that a graceful shutdown does not wait
// for them.
func (s *Server) Close() { s.live.Close() }

// Handler returns the HTTP handler, protected against cross-origin requests.
func (s *Server) Handler() http.Handler {
	h := s.rateLimit(s.mux)
	if s.auth != nil {
		h = s.auth.Middleware(h)
	}
	h = s.withClientIP(h)
	cop := http.NewCrossOriginProtection()
	// The SAML identity provider posts its answer from its own site; the
	// answer is signed and bound to the browser's pending request.
	cop.AddInsecureBypassPattern("POST /auth/saml/acs")
	return cop.Handler(s.logRequests(securityHeaders(h)))
}

// withClientIP puts the address of the client in the request context.
func (s *Server) withClientIP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(audit.WithIP(r.Context(), s.clientIP(r))))
	})
}

// bodyTimeout bounds the time a client has to send a request body (a
// publication is up to 65 MB): a slow client cannot hold a connection
// forever. Live streams and MCP sessions, which stay open, are left alone.
const bodyTimeout = 5 * time.Minute

// securityHeaders sets the headers every answer needs; a handler may
// replace them (the sandboxed frames set their own policy).
func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		// Deck URLs do not leak to the sites a deck links to.
		h.Set("Referrer-Policy", "same-origin")
		// No other site may frame Peitho pages (clickjacking).
		h.Set("X-Frame-Options", "SAMEORIGIN")
		h.Set("Content-Security-Policy", "frame-ancestors 'self'")
		if !strings.HasSuffix(r.URL.Path, "/live") && r.URL.Path != "/mcp" {
			_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(bodyTimeout))
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) routes(mcp http.Handler) {
	m := s.mux
	m.HandleFunc("GET /{$}", s.dashboard)
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok\n") })
	m.HandleFunc("GET /d/{id}", s.viewDeck)
	m.HandleFunc("GET /d/{id}/v/{version}", s.viewDeck)
	m.HandleFunc("GET /d/{id}/frame", s.deckFrame)
	m.HandleFunc("GET /d/{id}/raw", s.rawDeck)
	m.HandleFunc("GET /d/{id}/diff", s.diffView)
	m.HandleFunc("GET /d/{id}/diff/frame", s.diffFrame)

	m.HandleFunc("GET /api/decks", s.listDecks)
	m.HandleFunc("POST /api/decks", s.publish)
	m.HandleFunc("GET /api/decks/{id}", s.getDeck)
	m.HandleFunc("POST /api/decks/{id}/versions", s.publish)
	m.HandleFunc("GET /api/decks/{id}/source", s.getSource)
	m.HandleFunc("GET /api/decks/{id}/diff", s.getDiff)
	m.HandleFunc("GET /api/decks/{id}/comments", s.listComments)
	m.HandleFunc("POST /api/decks/{id}/comments", s.addComment)
	m.HandleFunc("POST /api/decks/{id}/comments/{cid}/replies", s.addReply)
	m.HandleFunc("POST /api/decks/{id}/comments/{cid}/status", s.setCommentStatus)
	m.HandleFunc("GET /api/decks/{id}/edits", s.listEdits)
	m.HandleFunc("POST /api/decks/{id}/edits", s.addEdit)
	m.HandleFunc("POST /api/decks/{id}/edits/{eid}/status", s.setEditStatus)
	m.HandleFunc("GET /api/decks/{id}/live", s.liveEvents)
	m.HandleFunc("POST /api/decks/{id}/presence", s.presence)
	m.HandleFunc("DELETE /api/decks/{id}", s.deleteDeck)
	m.HandleFunc("DELETE /api/decks/{id}/versions/{version}", s.deleteVersion)
	m.HandleFunc("DELETE /api/decks/{id}/comments/{cid}", s.deleteComment)
	m.HandleFunc("GET /api/decks/{id}/sharing", s.getSharing)
	m.HandleFunc("PUT /api/decks/{id}/sharing", s.setSharing)
	s.adminRoutes()
	if s.auth != nil {
		s.auth.Routes(m)
		if mcp != nil {
			mcp = mcpauth.RequireBearerToken(s.auth.TokenVerifier(), &mcpauth.RequireBearerTokenOptions{
				ResourceMetadataURL: s.auth.ResourceMetadataURL(),
			})(mcp)
		}
	}
	if mcp != nil {
		m.Handle("/mcp", mcp)
	}
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(sw, r)
		if r.URL.Path != "/healthz" {
			s.log.Info("request", "method", logSafe(r.Method), "path", logSafe(r.URL.Path), "status", sw.status, "duration", time.Since(start).Round(time.Millisecond))
		}
	})
}

// ---- pages

func (s *Server) dashboard(w http.ResponseWriter, r *http.Request) {
	u, ok := s.signedIn(w, r, true)
	if !ok {
		return
	}
	decks, err := s.visibleDecks(u)
	if err != nil {
		s.fail(w, err)
		return
	}
	type row struct {
		store.Deck
		Open, Pending int
		Role          string
	}
	data := struct {
		Rows []row
		User *access.User
		Auth bool
	}{Rows: []row{}, User: u, Auth: s.auth != nil}
	for _, d := range decks {
		c, _ := s.svc.Store.Comments(d.ID, store.StatusOpen)
		e, _ := s.svc.Store.Edits(d.ID, store.EditPending)
		data.Rows = append(data.Rows, row{Deck: d, Open: len(c), Pending: len(e), Role: access.RoleOf(u, &d).String()})
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := dashboardTmpl.Execute(w, data); err != nil {
		s.log.Error("dashboard", "err", err)
	}
}

// viewDeck serves the review page of a deck: the review widget, on the
// server's origin, around a frame that shows the deck (deckFrame). The deck's
// HTML and JavaScript are written by its editors; in the frame they run in a
// sandbox with an opaque origin, so they cannot use the reader's session.
func (s *Server) viewDeck(w http.ResponseWriter, r *http.Request) {
	d, u, ok := s.deckFor(w, r, access.Viewer, true)
	if !ok {
		return
	}
	id := d.ID
	version := 0
	if v := r.PathValue("version"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || !slices.ContainsFunc(d.Versions, func(v store.Version) bool { return v.Number == n }) {
			http.Error(w, "no such version", http.StatusNotFound)
			return
		}
		version = n
	}
	n := version
	if n == 0 {
		n = d.Latest()
	}
	s.Audit.Record(r.Context(), audit.Event{Action: audit.DeckView, Deck: id, Version: n})
	cfg, _ := json.Marshal(map[string]any{
		"deck": id, "version": n, "latest": d.Latest(), "title": d.Title,
		"api": fmt.Sprintf("/api/decks/%d", id), "base": fmt.Sprintf("/d/%d", id),
		"auth": s.auth != nil, "user": u, "role": access.RoleOf(u, d).String(), "confidential": d.Confidential,
	})
	nonce := newNonce()
	// The config goes in last, so that nothing in it (a deck title) can be
	// taken for the other placeholders; json.Marshal escapes <, > and &.
	page := strings.ReplaceAll(deckPage, "/*TITLE*/", html.EscapeString(d.Title))
	page = strings.ReplaceAll(page, "/*NONCE*/", nonce)
	page = strings.Replace(page, "/*CSS*/", reviewCSS, 1)
	page = strings.Replace(page, "/*JS*/", reviewJS, 1)
	page = strings.Replace(page, "/*CONFIG*/", string(cfg), 1)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'nonce-"+nonce+"'; style-src 'nonce-"+nonce+"'; "+
		"connect-src 'self'; img-src 'self' data:; frame-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'self'")
	_, _ = w.Write([]byte(page)) //nolint:gosec // G705: embedded page; the title is escaped and the config is JSON with HTML characters escaped
}

// deckFrameCSP is the policy of a deck shown in the review page: a sandbox
// without allow-same-origin gives it an opaque origin (no cookies, no
// access to the API or to the page around it), and, unless DeckNetwork is
// on, nothing outside the deck's own file can be loaded or called.
func (s *Server) deckFrameCSP() string {
	csp := "sandbox allow-scripts allow-popups allow-popups-to-escape-sandbox; frame-ancestors 'self'; base-uri 'none'; form-action 'none'"
	if !s.DeckNetwork {
		csp += "; default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; img-src data: blob:; font-src data:; media-src data: blob:; connect-src 'none'; frame-src 'none'"
	}
	return csp
}

// deckFrame serves the deck of the review page, with the review bridge.
func (s *Server) deckFrame(w http.ResponseWriter, r *http.Request) {
	d, _, ok := s.deckFor(w, r, access.Viewer, true)
	if !ok {
		return
	}
	version := 0
	if v := r.URL.Query().Get("v"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			http.Error(w, "invalid version", http.StatusBadRequest)
			return
		}
		version = n
	}
	page, _, err := s.svc.Store.HTML(d.ID, version)
	if err != nil {
		s.fail(w, err)
		return
	}
	inject := "<style>" + bridgeCSS + "</style>\n<script>" + bridgeJS + "</script>\n</body>"
	out := bytes.Replace(page, []byte("</body>"), []byte(inject), 1)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", s.deckFrameCSP())
	_, _ = w.Write(out) //nolint:gosec // G705: deck HTML is served on purpose, sandboxed
}

func newNonce() string {
	b := make([]byte, 18)
	_, _ = rand.Read(b)
	return base64.StdEncoding.EncodeToString(b)
}

func (s *Server) rawDeck(w http.ResponseWriter, r *http.Request) {
	d, ok := s.downloadable(w, r, true)
	if !ok {
		return
	}
	id := d.ID
	html, n, err := s.svc.Store.HTML(id, 0)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.Audit.Record(r.Context(), audit.Event{Action: audit.DeckDownload, Deck: id, Version: n})
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("inline; filename=\"deck-%d-v%d.html\"", id, n))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// The raw deck has no review widget, so it can run in a sandbox with an
	// opaque origin: its scripts cannot call the review API.
	w.Header().Set("Content-Security-Policy", "sandbox allow-scripts allow-popups allow-popups-to-escape-sandbox")
	_, _ = w.Write(html) //nolint:gosec // G705: deck HTML is served on purpose, sandboxed
}

// ---- API

func (s *Server) listDecks(w http.ResponseWriter, r *http.Request) {
	u, ok := s.signedIn(w, r, false)
	if !ok {
		return
	}
	decks, err := s.visibleDecks(u)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, decks)
}

func (s *Server) getDeck(w http.ResponseWriter, r *http.Request) {
	d, _, ok := s.deckFor(w, r, access.Viewer, false)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, d)
}

// downloadable loads a deck whose files the user may download: every
// viewer, or only its editors when it is confidential.
func (s *Server) downloadable(w http.ResponseWriter, r *http.Request, page bool) (*store.Deck, bool) {
	d, u, ok := s.deckFor(w, r, access.Viewer, page)
	if !ok {
		return nil, false
	}
	if d.Confidential && access.RoleOf(u, d) < access.Editor {
		writeError(w, http.StatusForbidden, fmt.Sprintf("deck %d is confidential: only its editors download it", d.ID))
		return nil, false
	}
	return d, true
}

func (s *Server) getSource(w http.ResponseWriter, r *http.Request) {
	d, ok := s.downloadable(w, r, false)
	if !ok {
		return
	}
	id := d.ID
	v, _ := strconv.Atoi(r.URL.Query().Get("version"))
	z, n, err := s.svc.Store.Source(id, v)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.Audit.Record(r.Context(), audit.Event{Action: audit.DeckSource, Deck: id, Version: n})
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"deck-%d-v%d.zip\"", id, n))
	_, _ = w.Write(z) //nolint:gosec // G705: a zip download, sent as an attachment with nosniff
}

// publish accepts multipart/form-data with fields source (zip file), entry,
// author and message.
func (s *Server) publish(w http.ResponseWriter, r *http.Request) {
	deckID, owner, by := 0, "", ""
	author := r.FormValue("author")
	if r.PathValue("id") != "" {
		d, u, ok := s.deckFor(w, r, access.Editor, false)
		if !ok {
			return
		}
		deckID = d.ID
		if u != nil {
			author, by = u.Display(), u.Email
		}
	} else {
		u, ok := s.signedIn(w, r, false)
		if !ok {
			return
		}
		if u != nil {
			owner, author, by = u.Email, u.Display(), u.Email
		}
	}
	r.Body = http.MaxBytesReader(w, r.Body, MaxUpload)
	// The body is already capped by MaxBytesReader above.
	if err := r.ParseMultipartForm(8 << 20); err != nil { //nolint:gosec // G120: bounded by MaxBytesReader
		writeError(w, http.StatusBadRequest, "expected a multipart form with a 'source' zip file: "+err.Error())
		return
	}
	f, _, err := r.FormFile("source")
	if err != nil {
		writeError(w, http.StatusBadRequest, "missing 'source' zip file")
		return
	}
	defer func() { _ = f.Close() }()
	z, err := io.ReadAll(f)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	files, err := store.Unzip(z)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid source zip: "+err.Error())
		return
	}
	res, err := s.svc.Publish(review.PublishRequest{
		DeckID: deckID, Files: files, Entry: r.FormValue("entry"),
		Author: author, Message: r.FormValue("message"), Owner: owner, By: by,
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	s.log.Info("published", "deck", res.Deck.ID, "version", res.Version, "title", logSafe(res.Deck.Title))
	s.Audit.Record(r.Context(), audit.Event{Action: audit.DeckPublish, Deck: res.Deck.ID, Version: res.Version})
	writeJSON(w, http.StatusCreated, res)
}

func (s *Server) listComments(w http.ResponseWriter, r *http.Request) {
	d, _, ok := s.deckFor(w, r, access.Viewer, false)
	if !ok {
		return
	}
	id := d.ID
	c, err := s.svc.Store.Comments(id, r.URL.Query().Get("status"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) addComment(w http.ResponseWriter, r *http.Request) {
	d, u, ok := s.deckFor(w, r, access.Commenter, false)
	if !ok {
		return
	}
	var c store.Comment
	if !readJSONBody(w, r, &c) {
		return
	}
	out, err := s.svc.AddComment(d.ID, store.Comment{Version: c.Version, Slide: c.Slide, SID: c.SID, Quote: truncate(c.Quote, 500), Body: c.Body, Author: authorOf(u, c.Author), By: emailOf(u)})
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) addReply(w http.ResponseWriter, r *http.Request) {
	d, u, ok := s.deckFor(w, r, access.Commenter, false)
	if !ok {
		return
	}
	id := d.ID
	cid, ok := intParam(w, r, "cid")
	if !ok {
		return
	}
	var rep store.Reply
	if !readJSONBody(w, r, &rep) {
		return
	}
	out, err := s.svc.Reply(id, cid, store.Reply{Author: authorOf(u, rep.Author), Body: rep.Body, By: emailOf(u)})
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) setCommentStatus(w http.ResponseWriter, r *http.Request) {
	d, u, ok := s.deckFor(w, r, access.Commenter, false)
	if !ok {
		return
	}
	id := d.ID
	cid, ok := intParam(w, r, "cid")
	if !ok {
		return
	}
	var body struct{ Status, By string }
	if !readJSONBody(w, r, &body) {
		return
	}
	out, err := s.svc.SetCommentStatus(id, cid, body.Status, authorOf(u, body.By), emailOf(u), false)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) listEdits(w http.ResponseWriter, r *http.Request) {
	d, _, ok := s.deckFor(w, r, access.Viewer, false)
	if !ok {
		return
	}
	id := d.ID
	e, err := s.svc.Store.Edits(id, r.URL.Query().Get("status"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, e)
}

func (s *Server) addEdit(w http.ResponseWriter, r *http.Request) {
	d, u, ok := s.deckFor(w, r, access.Commenter, false)
	if !ok {
		return
	}
	id := d.ID
	var e store.Edit
	if !readJSONBody(w, r, &e) {
		return
	}
	out, err := s.svc.Store.AddEdit(id, store.Edit{Version: e.Version, Slide: e.Slide, SID: e.SID, Before: truncate(e.Before, 5000), After: truncate(e.After, 5000), Author: authorOf(u, e.Author), By: emailOf(u)})
	if err != nil {
		s.fail(w, err)
		return
	}
	s.live.Publish(id, "edit", out)
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) setEditStatus(w http.ResponseWriter, r *http.Request) {
	d, _, ok := s.deckFor(w, r, access.Editor, false)
	if !ok {
		return
	}
	id := d.ID
	eid, ok := intParam(w, r, "eid")
	if !ok {
		return
	}
	var body struct{ Status, Note string }
	if !readJSONBody(w, r, &body) {
		return
	}
	out, err := s.svc.Store.SetEditStatus(id, eid, body.Status, body.Note)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.live.Publish(id, "edit", out)
	writeJSON(w, http.StatusOK, out)
}

// sharing is the body of the sharing API. In a PUT, the fields left out
// (null) keep their value, except members and linkAccess.
type sharing struct {
	Owner      string            `json:"owner,omitempty"`
	Members    map[string]string `json:"members"`
	LinkAccess string            `json:"linkAccess"`
	// NoChannels keeps the deck's events out of the webhooks (Slack, Google
	// Chat).
	NoChannels *bool `json:"noChannels,omitempty"`
	// Confidential: named people only, no chat channels, no excerpt in
	// emails, downloads for editors only.
	Confidential *bool `json:"confidential,omitempty"`
	// MemberUntil ends the access of members at a date (email -> date,
	// 2027-01-31 or RFC 3339). Members left out have no end.
	MemberUntil map[string]string `json:"memberUntil,omitempty"`
	// ExpiresAt deletes the deck at that date; "" keeps it for good.
	ExpiresAt *string `json:"expiresAt,omitempty"`
	Role      string  `json:"role,omitempty"` // role of the caller (read only)
}

func sharingOf(d *store.Deck, role access.Role) sharing {
	out := sharing{Owner: d.Owner, Members: d.Members, LinkAccess: d.LinkAccess, NoChannels: &d.NoChannels,
		Confidential: &d.Confidential, Role: role.String()}
	if d.ExpiresAt != nil {
		v := d.ExpiresAt.UTC().Format(time.RFC3339)
		out.ExpiresAt = &v
	}
	if out.Members == nil || role < access.Editor {
		// Who else is in the loop is itself sensitive on some decks:
		// viewers and commenters only see the owner.
		out.Members = map[string]string{}
		return out
	}
	for email, until := range d.MemberUntil {
		if out.MemberUntil == nil {
			out.MemberUntil = map[string]string{}
		}
		out.MemberUntil[email] = until.UTC().Format(time.RFC3339)
	}
	return out
}

func (s *Server) getSharing(w http.ResponseWriter, r *http.Request) {
	d, u, ok := s.deckFor(w, r, access.Viewer, false)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, sharingOf(d, access.RoleOf(u, d)))
}

// parseDate reads 2027-01-31 (the end of that day, UTC) or an RFC 3339 time.
func parseDate(v string) (time.Time, error) {
	if t, err := time.Parse(time.DateOnly, v); err == nil {
		return t.Add(24*time.Hour - time.Second), nil
	}
	return time.Parse(time.RFC3339, v)
}

func (s *Server) setSharing(w http.ResponseWriter, r *http.Request) {
	d, _, ok := s.deckFor(w, r, access.Owner, false)
	if !ok {
		return
	}
	var in sharing
	if !readJSONBody(w, r, &in) {
		return
	}
	members := map[string]string{}
	for email, role := range in.Members {
		email = access.NormalizeEmail(email)
		rl := access.ParseRole(role)
		if !strings.Contains(email, "@") || len(email) > 254 || rl == access.None || rl == access.Owner {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("invalid member %q with role %q (roles: viewer, commenter, editor)", email, role))
			return
		}
		if email == access.NormalizeEmail(d.Owner) {
			continue
		}
		members[email] = rl.String()
	}
	if len(members) > 500 {
		writeError(w, http.StatusBadRequest, "too many members")
		return
	}
	until := map[string]time.Time{}
	for email, v := range in.MemberUntil {
		email = access.NormalizeEmail(email)
		if _, ok := members[email]; !ok || v == "" {
			continue
		}
		t, err := parseDate(v)
		if err != nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("memberUntil of %s: want a date such as 2027-01-31", email))
			return
		}
		until[email] = t.UTC()
	}
	confidential := d.Confidential
	if in.Confidential != nil {
		confidential = *in.Confidential
	}
	link := ""
	if in.LinkAccess != "" {
		rl := access.ParseRole(in.LinkAccess)
		switch {
		case rl == access.None || rl > access.MaxLinkAccess:
			writeError(w, http.StatusBadRequest, "linkAccess must be empty, viewer or commenter: the editor role goes to named people only, since editors publish code that runs in every reader's browser")
			return
		case confidential:
			writeError(w, http.StatusBadRequest, "a confidential deck is for named people only: linkAccess must be empty")
			return
		}
		link = rl.String()
	}
	var expires *time.Time
	switch {
	case in.ExpiresAt == nil:
		expires = d.ExpiresAt
	case *in.ExpiresAt != "":
		t, err := parseDate(*in.ExpiresAt)
		if err != nil || !t.After(time.Now()) {
			writeError(w, http.StatusBadRequest, "expiresAt: want a date in the future, such as 2027-01-31 (the deck is deleted then), or empty")
			return
		}
		t = t.UTC()
		expires = &t
	}
	out, err := s.svc.Store.UpdateDeck(d.ID, func(d *store.Deck) error {
		d.Members, d.LinkAccess, d.MemberUntil, d.Confidential, d.ExpiresAt = members, link, until, confidential, expires
		if len(d.Members) == 0 {
			d.Members = nil
		}
		if len(d.MemberUntil) == 0 {
			d.MemberUntil = nil
		}
		if in.NoChannels != nil {
			d.NoChannels = *in.NoChannels
		}
		if confidential {
			d.NoChannels = true
		}
		return nil
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	s.log.Info("sharing changed", "deck", d.ID, "by", logSafe(emailOf(access.FromContext(r.Context()))), "members", len(members))
	s.Audit.Record(r.Context(), audit.Event{Action: audit.DeckShare, Deck: d.ID, Detail: sharingSummary(out)})
	writeJSON(w, http.StatusOK, sharingOf(out, access.Owner))
}

// sharingSummary describes a sharing for the audit log.
func sharingSummary(d *store.Deck) string {
	names := make([]string, 0, len(d.Members))
	for e, r := range d.Members {
		if until, ok := d.MemberUntil[e]; ok {
			r += " until " + until.Format(time.DateOnly)
		}
		names = append(names, e+"="+r)
	}
	sort.Strings(names)
	out := "members: " + strings.Join(names, ", ")
	if d.LinkAccess != "" {
		out += "; everyone signed in: " + d.LinkAccess
	}
	if d.Confidential {
		out += "; confidential"
	}
	if d.NoChannels {
		out += "; no chat notifications"
	}
	if d.ExpiresAt != nil {
		out += "; deleted on " + d.ExpiresAt.Format(time.DateOnly)
	}
	return out
}

// ---- helpers

// signedIn returns the current user. With authentication on, a request
// without a user is sent to sign-in (pages) or refused (API). Without
// authentication, the user is nil and everything is allowed.
func (s *Server) signedIn(w http.ResponseWriter, r *http.Request, page bool) (*access.User, bool) {
	u := access.FromContext(r.Context())
	if s.auth == nil || u != nil {
		return u, true
	}
	if page {
		http.Redirect(w, r, auth.LoginURL(r.URL.RequestURI()), http.StatusFound) //nolint:gosec // G710: LoginURL is always a local path
	} else {
		writeError(w, http.StatusUnauthorized, "sign in first (peitho login, or open the server in a browser)")
	}
	return nil, false
}

// deckFor loads the deck of the request and checks that the user holds at
// least role min on it. A deck the user cannot see answers 404.
func (s *Server) deckFor(w http.ResponseWriter, r *http.Request, minRole access.Role, page bool) (*store.Deck, *access.User, bool) {
	id, ok := s.deckID(w, r)
	if !ok {
		return nil, nil, false
	}
	u, ok := s.signedIn(w, r, page)
	if !ok {
		return nil, nil, false
	}
	// A deck the user cannot see and a deck that does not exist get the
	// same answer, so that ids do not tell which decks exist.
	hidden := func() { writeError(w, http.StatusNotFound, fmt.Sprintf("deck %d: %v", id, store.ErrNotFound)) }
	d, err := s.svc.Store.Deck(id)
	if errors.Is(err, store.ErrNotFound) {
		hidden()
		return nil, nil, false
	}
	if err != nil {
		s.fail(w, err)
		return nil, nil, false
	}
	switch role := access.RoleOf(u, d); {
	case role == access.None:
		hidden()
		return nil, nil, false
	case role < minRole:
		writeError(w, http.StatusForbidden, fmt.Sprintf("you are %s on deck %d; this needs %s", role, id, minRole))
		return nil, nil, false
	}
	return d, u, true
}

func (s *Server) visibleDecks(u *access.User) ([]store.Deck, error) {
	decks, err := s.svc.Store.Decks()
	if err != nil {
		return nil, err
	}
	out := decks[:0]
	for _, d := range decks {
		if access.RoleOf(u, &d) >= access.Viewer {
			out = append(out, d)
		}
	}
	return out, nil
}

// authorOf is the name stored on comments: the signed-in user, or the name
// typed in the widget when authentication is off.
func authorOf(u *access.User, typed string) string {
	if u != nil {
		return u.Display()
	}
	return typed
}

func emailOf(u *access.User) string {
	if u == nil {
		return ""
	}
	return u.Email
}

func (s *Server) deckID(w http.ResponseWriter, r *http.Request) (int, bool) {
	return intParam(w, r, "id")
}

func intParam(w http.ResponseWriter, r *http.Request, name string) (int, bool) {
	n, err := strconv.Atoi(r.PathValue(name))
	if err != nil || n < 1 {
		writeError(w, http.StatusBadRequest, "invalid "+name)
		return 0, false
	}
	return n, true
}

func readJSONBody(w http.ResponseWriter, r *http.Request, v any) bool {
	if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		writeError(w, http.StatusUnsupportedMediaType, "expected application/json")
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := dec.Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
		return false
	}
	return true
}

func (s *Server) fail(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		writeError(w, http.StatusRequestEntityTooLarge, err.Error())
		return
	}
	s.log.Warn("request failed", "err", logSafe(err.Error()))
	writeError(w, http.StatusUnprocessableEntity, err.Error())
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n]
}

// logSafe neutralizes line breaks so request data cannot forge log entries.
func logSafe(v string) string {
	return strings.NewReplacer("\n", `\n`, "\r", `\r`).Replace(v)
}
