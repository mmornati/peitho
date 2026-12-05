// Package server is the Peitho review server: it hosts published decks,
// injects the review widget, exposes a JSON API and mounts the MCP server.
package server

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/mmornati/peitho/internal/review"
	"github.com/mmornati/peitho/internal/store"
)

//go:embed assets/review.js
var reviewJS string

//go:embed assets/review.css
var reviewCSS string

//go:embed assets/dashboard.html.tmpl
var dashboardSrc string

var dashboardTmpl = template.Must(template.New("dashboard").Funcs(template.FuncMap{
	"date": func(t time.Time) string { return t.Local().Format("2006-01-02 15:04") },
}).Parse(dashboardSrc))

// MaxUpload bounds a publish request.
const MaxUpload = store.MaxSourceSize + (1 << 20)

// Server serves the review UI and API.
type Server struct {
	svc *review.Service
	log *slog.Logger
	mux *http.ServeMux
}

// New creates a server. mcp, when not nil, is mounted on /mcp.
func New(svc *review.Service, log *slog.Logger, mcp http.Handler) *Server {
	s := &Server{svc: svc, log: log, mux: http.NewServeMux()}
	s.routes(mcp)
	return s
}

// Handler returns the HTTP handler, protected against cross-origin requests.
func (s *Server) Handler() http.Handler {
	return http.NewCrossOriginProtection().Handler(s.logRequests(s.mux))
}

func (s *Server) routes(mcp http.Handler) {
	m := s.mux
	m.HandleFunc("GET /{$}", s.dashboard)
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, "ok\n") })
	m.HandleFunc("GET /d/{id}", s.viewDeck)
	m.HandleFunc("GET /d/{id}/v/{version}", s.viewDeck)
	m.HandleFunc("GET /d/{id}/raw", s.rawDeck)

	m.HandleFunc("GET /api/decks", s.listDecks)
	m.HandleFunc("POST /api/decks", s.publish)
	m.HandleFunc("GET /api/decks/{id}", s.getDeck)
	m.HandleFunc("POST /api/decks/{id}/versions", s.publish)
	m.HandleFunc("GET /api/decks/{id}/source", s.getSource)
	m.HandleFunc("GET /api/decks/{id}/comments", s.listComments)
	m.HandleFunc("POST /api/decks/{id}/comments", s.addComment)
	m.HandleFunc("POST /api/decks/{id}/comments/{cid}/replies", s.addReply)
	m.HandleFunc("POST /api/decks/{id}/comments/{cid}/status", s.setCommentStatus)
	m.HandleFunc("GET /api/decks/{id}/edits", s.listEdits)
	m.HandleFunc("POST /api/decks/{id}/edits", s.addEdit)
	m.HandleFunc("POST /api/decks/{id}/edits/{eid}/status", s.setEditStatus)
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

func (s *Server) dashboard(w http.ResponseWriter, _ *http.Request) {
	decks, err := s.svc.Store.Decks()
	if err != nil {
		s.fail(w, err)
		return
	}
	type row struct {
		store.Deck
		Open, Pending int
	}
	rows := []row{}
	for _, d := range decks {
		c, _ := s.svc.Store.Comments(d.ID, store.StatusOpen)
		e, _ := s.svc.Store.Edits(d.ID, store.EditPending)
		rows = append(rows, row{Deck: d, Open: len(c), Pending: len(e)})
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := dashboardTmpl.Execute(w, rows); err != nil {
		s.log.Error("dashboard", "err", err)
	}
}

func (s *Server) viewDeck(w http.ResponseWriter, r *http.Request) {
	id, ok := s.deckID(w, r)
	if !ok {
		return
	}
	version := 0
	if v := r.PathValue("version"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			http.Error(w, "invalid version", http.StatusBadRequest)
			return
		}
		version = n
	}
	d, err := s.svc.Store.Deck(id)
	if err != nil {
		s.fail(w, err)
		return
	}
	html, n, err := s.svc.Store.HTML(id, version)
	if err != nil {
		s.fail(w, err)
		return
	}
	cfg, _ := json.Marshal(map[string]any{
		"deck": id, "version": n, "latest": d.Latest(), "title": d.Title,
		"api": fmt.Sprintf("/api/decks/%d", id), "base": fmt.Sprintf("/d/%d", id),
	})
	inject := "<script>window.PEITHO_REVIEW=" + string(cfg) + ";</script>\n<style>" + reviewCSS + "</style>\n<script>" + reviewJS + "</script>\n</body>"
	out := bytes.Replace(html, []byte("</body>"), []byte(inject), 1)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// A deck is HTML and JavaScript written by its publisher: serving it as
	// is, is the point. Only publishers you trust should reach the server
	// until authentication lands (see SECURITY.md).
	_, _ = w.Write(out) //nolint:gosec // G705: deck HTML is served on purpose
}

func (s *Server) rawDeck(w http.ResponseWriter, r *http.Request) {
	id, ok := s.deckID(w, r)
	if !ok {
		return
	}
	html, n, err := s.svc.Store.HTML(id, 0)
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf("inline; filename=\"deck-%d-v%d.html\"", id, n))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	// The raw deck has no review widget, so it can run in a sandbox with an
	// opaque origin: its scripts cannot call the review API.
	w.Header().Set("Content-Security-Policy", "sandbox allow-scripts allow-popups allow-popups-to-escape-sandbox")
	_, _ = w.Write(html) //nolint:gosec // G705: deck HTML is served on purpose, sandboxed
}

// ---- API

func (s *Server) listDecks(w http.ResponseWriter, _ *http.Request) {
	decks, err := s.svc.Store.Decks()
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, decks)
}

func (s *Server) getDeck(w http.ResponseWriter, r *http.Request) {
	id, ok := s.deckID(w, r)
	if !ok {
		return
	}
	d, err := s.svc.Store.Deck(id)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, d)
}

func (s *Server) getSource(w http.ResponseWriter, r *http.Request) {
	id, ok := s.deckID(w, r)
	if !ok {
		return
	}
	v, _ := strconv.Atoi(r.URL.Query().Get("version"))
	z, n, err := s.svc.Store.Source(id, v)
	if err != nil {
		s.fail(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"deck-%d-v%d.zip\"", id, n))
	_, _ = w.Write(z) //nolint:gosec // G705: a zip download, sent as an attachment with nosniff
}

// publish accepts multipart/form-data with fields source (zip file), entry,
// author and message.
func (s *Server) publish(w http.ResponseWriter, r *http.Request) {
	deckID := 0
	if r.PathValue("id") != "" {
		id, ok := s.deckID(w, r)
		if !ok {
			return
		}
		deckID = id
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
		Author: r.FormValue("author"), Message: r.FormValue("message"),
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	s.log.Info("published", "deck", res.Deck.ID, "version", res.Version, "title", logSafe(res.Deck.Title))
	writeJSON(w, http.StatusCreated, res)
}

func (s *Server) listComments(w http.ResponseWriter, r *http.Request) {
	id, ok := s.deckID(w, r)
	if !ok {
		return
	}
	c, err := s.svc.Store.Comments(id, r.URL.Query().Get("status"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

func (s *Server) addComment(w http.ResponseWriter, r *http.Request) {
	id, ok := s.deckID(w, r)
	if !ok {
		return
	}
	var c store.Comment
	if !readJSONBody(w, r, &c) {
		return
	}
	out, err := s.svc.Store.AddComment(id, store.Comment{Version: c.Version, Slide: c.Slide, SID: c.SID, Quote: truncate(c.Quote, 500), Body: c.Body, Author: c.Author})
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) addReply(w http.ResponseWriter, r *http.Request) {
	id, ok := s.deckID(w, r)
	if !ok {
		return
	}
	cid, ok := intParam(w, r, "cid")
	if !ok {
		return
	}
	var rep store.Reply
	if !readJSONBody(w, r, &rep) {
		return
	}
	out, err := s.svc.Store.Reply(id, cid, store.Reply{Author: rep.Author, Body: rep.Body})
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) setCommentStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := s.deckID(w, r)
	if !ok {
		return
	}
	cid, ok := intParam(w, r, "cid")
	if !ok {
		return
	}
	var body struct{ Status, By string }
	if !readJSONBody(w, r, &body) {
		return
	}
	out, err := s.svc.Store.SetCommentStatus(id, cid, body.Status, body.By)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) listEdits(w http.ResponseWriter, r *http.Request) {
	id, ok := s.deckID(w, r)
	if !ok {
		return
	}
	e, err := s.svc.Store.Edits(id, r.URL.Query().Get("status"))
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, e)
}

func (s *Server) addEdit(w http.ResponseWriter, r *http.Request) {
	id, ok := s.deckID(w, r)
	if !ok {
		return
	}
	var e store.Edit
	if !readJSONBody(w, r, &e) {
		return
	}
	out, err := s.svc.Store.AddEdit(id, store.Edit{Version: e.Version, Slide: e.Slide, SID: e.SID, Before: truncate(e.Before, 5000), After: truncate(e.After, 5000), Author: e.Author})
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, out)
}

func (s *Server) setEditStatus(w http.ResponseWriter, r *http.Request) {
	id, ok := s.deckID(w, r)
	if !ok {
		return
	}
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
	writeJSON(w, http.StatusOK, out)
}

// ---- helpers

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
