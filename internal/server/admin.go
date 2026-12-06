package server

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/mmornati/peitho/internal/access"
	"github.com/mmornati/peitho/internal/audit"
	"github.com/mmornati/peitho/internal/notify"
	"github.com/mmornati/peitho/internal/store"
)

// EmergencyTTL is how long an emergency access of an admin to a deck lasts.
const EmergencyTTL = time.Hour

func (s *Server) adminRoutes() {
	m := s.mux
	m.HandleFunc("GET /api/decks/{id}/activity", s.deckActivity)
	m.HandleFunc("POST /api/decks/{id}/emergency", s.emergencyAccess)
	m.HandleFunc("GET /api/admin/decks", s.adminDecks)
	m.HandleFunc("PUT /api/admin/decks/{id}/owner", s.setOwner)
	m.HandleFunc("GET /api/admin/users/{email}/sessions", s.userSessions)
	m.HandleFunc("DELETE /api/admin/users/{email}/sessions", s.revokeUser)
	m.HandleFunc("DELETE /api/admin/users/{email}/identity", s.unlinkUser)
}

// admin returns the signed-in admin, or answers 403. Without sign-in there
// is no admin: these endpoints are refused.
func (s *Server) admin(w http.ResponseWriter, r *http.Request) (*access.User, bool) {
	u, ok := s.signedIn(w, r, false)
	if !ok {
		return nil, false
	}
	if s.auth == nil || u == nil || !u.Admin {
		writeError(w, http.StatusForbidden, "this needs a server administrator (--admins)")
		return nil, false
	}
	return u, true
}

// managedDeck loads a deck that the user manages (its owner or an admin),
// whether or not they can read it. Others get the same 404 as for a deck
// that does not exist.
func (s *Server) managedDeck(w http.ResponseWriter, r *http.Request) (*store.Deck, *access.User, bool) {
	id, ok := s.deckID(w, r)
	if !ok {
		return nil, nil, false
	}
	u, ok := s.signedIn(w, r, false)
	if !ok {
		return nil, nil, false
	}
	d, err := s.svc.Store.Deck(id)
	if errors.Is(err, store.ErrNotFound) || err == nil && !access.CanManage(u, d) {
		writeError(w, http.StatusNotFound, fmt.Sprintf("deck %d: %v", id, store.ErrNotFound))
		return nil, nil, false
	}
	if err != nil {
		s.fail(w, err)
		return nil, nil, false
	}
	return d, u, true
}

// deckActivity lists who opened, downloaded, published or shared a deck,
// for its owner and the admins.
func (s *Server) deckActivity(w http.ResponseWriter, r *http.Request) {
	d, _, ok := s.managedDeck(w, r)
	if !ok {
		return
	}
	events, err := s.Audit.Activity(d.ID)
	if err != nil {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deck": d.ID, "events": events})
}

// emergencyAccess lets an admin read a deck for an hour, with a reason that
// goes to the audit log and to the deck's owner.
func (s *Server) emergencyAccess(w http.ResponseWriter, r *http.Request) {
	u, ok := s.admin(w, r)
	if !ok {
		return
	}
	d, _, ok := s.managedDeck(w, r)
	if !ok {
		return
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if !readJSONBody(w, r, &in) {
		return
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if len(in.Reason) < 10 {
		writeError(w, http.StatusBadRequest, "give a reason (at least 10 characters): it is logged and sent to the deck's owner")
		return
	}
	now := time.Now().UTC()
	g := store.Grant{Email: u.Email, Reason: truncate(in.Reason, 500), At: now, Until: now.Add(EmergencyTTL)}
	out, err := s.svc.Store.UpdateDeck(d.ID, func(d *store.Deck) error {
		kept := d.Emergency[:0]
		for _, old := range d.Emergency {
			if old.Until.After(now) && access.NormalizeEmail(old.Email) != u.Email {
				kept = append(kept, old)
			}
		}
		d.Emergency = append(kept, g)
		return nil
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	s.Audit.Record(r.Context(), audit.Event{Action: audit.DeckEmergency, Deck: d.ID, Target: d.Owner, Detail: g.Reason})
	s.log.Warn("emergency access to a deck", "deck", d.ID, "admin", u.Email)
	if out.Owner != "" && access.NormalizeEmail(out.Owner) != u.Email {
		s.svc.Notify.Notify(notify.Event{Kind: notify.KindEmergency, DeckID: d.ID, DeckTitle: out.Title, Author: u.Display(),
			Body: g.Reason, Recipients: []string{out.Owner}, NoChannels: true})
	}
	writeJSON(w, http.StatusOK, map[string]any{"deck": d.ID, "until": g.Until, "url": fmt.Sprintf("/d/%d", d.ID)})
}

type adminDeck struct {
	ID        int       `json:"id"`
	Title     string    `json:"title"`
	Owner     string    `json:"owner"`
	Members   int       `json:"members"`
	Link      string    `json:"linkAccess,omitempty"`
	Versions  int       `json:"versions"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// adminDecks lists every deck for the admins, without content.
func (s *Server) adminDecks(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.admin(w, r); !ok {
		return
	}
	decks, err := s.svc.Store.Decks()
	if err != nil {
		s.fail(w, err)
		return
	}
	out := []adminDeck{}
	for _, d := range decks {
		out = append(out, adminDeck{d.ID, d.Title, d.Owner, len(d.Members), d.LinkAccess, len(d.Versions), d.UpdatedAt})
	}
	writeJSON(w, http.StatusOK, out)
}

// setOwner gives a deck to someone else: when its owner leaves, or for decks
// published before sign-in. An admin cannot give a deck to themselves (that
// is what an emergency access is for, with a reason and a notice).
func (s *Server) setOwner(w http.ResponseWriter, r *http.Request) {
	u, ok := s.admin(w, r)
	if !ok {
		return
	}
	d, _, ok := s.managedDeck(w, r)
	if !ok {
		return
	}
	var in struct {
		Owner string `json:"owner"`
	}
	if !readJSONBody(w, r, &in) {
		return
	}
	owner := access.NormalizeEmail(in.Owner)
	switch {
	case !strings.Contains(owner, "@") || len(owner) > 254:
		writeError(w, http.StatusBadRequest, "owner must be an email address")
		return
	case owner == u.Email && d.Owner != "" && access.NormalizeEmail(d.Owner) != u.Email:
		writeError(w, http.StatusForbidden, "an admin cannot take a deck that belongs to someone else: open an emergency access instead (it is logged and the owner is told)")
		return
	case s.auth != nil && !s.auth.Allowed(owner):
		writeError(w, http.StatusBadRequest, owner+" is not allowed on this server")
		return
	}
	previous := d.Owner
	out, err := s.svc.Store.UpdateDeck(d.ID, func(d *store.Deck) error {
		d.Owner = owner
		delete(d.Members, owner)
		return nil
	})
	if err != nil {
		s.fail(w, err)
		return
	}
	s.Audit.Record(r.Context(), audit.Event{Action: audit.DeckOwner, Deck: d.ID, Target: owner, Detail: "previous owner: " + previous})
	var to []string
	for _, e := range []string{previous, owner} {
		if e != "" && access.NormalizeEmail(e) != u.Email {
			to = append(to, e)
		}
	}
	if len(to) > 0 {
		s.svc.Notify.Notify(notify.Event{Kind: notify.KindOwner, DeckID: d.ID, DeckTitle: out.Title, Author: u.Display(),
			Body: owner, Recipients: to, NoChannels: true})
	}
	writeJSON(w, http.StatusOK, adminDeck{out.ID, out.Title, out.Owner, len(out.Members), out.LinkAccess, len(out.Versions), out.UpdatedAt})
}

func (s *Server) userSessions(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.admin(w, r); !ok {
		return
	}
	email := access.NormalizeEmail(r.PathValue("email"))
	list, err := s.auth.Sessions(email)
	if err != nil {
		s.fail(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"email": email, "sessions": list})
}

// revokeUser ends every session and revokes every token of a person.
func (s *Server) revokeUser(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.admin(w, r); !ok {
		return
	}
	email := access.NormalizeEmail(r.PathValue("email"))
	n, err := s.auth.RevokeUser(email)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.Audit.Record(r.Context(), audit.Event{Action: audit.UserRevoked, Target: email, Detail: fmt.Sprintf("%d sessions and tokens", n)})
	writeJSON(w, http.StatusOK, map[string]any{"email": email, "revoked": n})
}

// unlinkUser forgets the account bound to an email (its account changed at
// the identity provider).
func (s *Server) unlinkUser(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.admin(w, r); !ok {
		return
	}
	email := access.NormalizeEmail(r.PathValue("email"))
	found, err := s.auth.Unlink(email)
	if err != nil {
		s.fail(w, err)
		return
	}
	s.Audit.Record(r.Context(), audit.Event{Action: audit.IdentityUnlink, Target: email})
	writeJSON(w, http.StatusOK, map[string]any{"email": email, "unlinked": found})
}

// ---- client address and rate limits

// clientIP is the address of the client: the peer, or, when the peer is a
// trusted reverse proxy, the last address it added to X-Forwarded-For.
func (s *Server) clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	ip = ip.Unmap()
	if !s.trusted(ip) {
		return ip.String()
	}
	hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
	for i := len(hops) - 1; i >= 0; i-- {
		h, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
		if err != nil {
			break
		}
		h = h.Unmap()
		if !s.trusted(h) {
			return h.String()
		}
		ip = h
	}
	return ip.String()
}

func (s *Server) trusted(ip netip.Addr) bool {
	for _, p := range s.TrustedProxies {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// bucket is a token bucket.
type bucket struct {
	tokens float64
	last   time.Time
}

// limiter allows burst requests per key, refilled at rate per second.
type limiter struct {
	rate, burst float64
	mu          sync.Mutex
	buckets     map[string]*bucket
}

func newLimiter(perMinute, burst float64) *limiter {
	return &limiter{rate: perMinute / 60, burst: burst, buckets: map[string]*bucket{}}
}

// allow takes a token for key; when there is none, it tells how long to wait.
func (l *limiter) allow(key string, now time.Time) (bool, time.Duration) {
	l.mu.Lock()
	defer l.mu.Unlock()
	b := l.buckets[key]
	if b == nil {
		if len(l.buckets) > 50000 {
			// Forget the buckets that are full again.
			for k, o := range l.buckets {
				if o.tokens+now.Sub(o.last).Seconds()*l.rate >= l.burst {
					delete(l.buckets, k)
				}
			}
		}
		b = &bucket{tokens: l.burst, last: now}
		l.buckets[key] = b
	}
	b.tokens = min(l.burst, b.tokens+now.Sub(b.last).Seconds()*l.rate)
	b.last = now
	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	return false, time.Duration((1 - b.tokens) / l.rate * float64(time.Second))
}

type limits struct {
	signIn, register, write *limiter
}

func newLimits() *limits {
	return &limits{
		signIn:   newLimiter(60, 60),   // sign-in and OAuth, per address
		register: newLimiter(1, 20),    // OAuth client registrations, per address
		write:    newLimiter(300, 300), // changes (comments, edits, publications), per person
	}
}

// rateLimit refuses requests beyond the limits with 429 and Retry-After.
func (s *Server) rateLimit(next http.Handler) http.Handler {
	if s.NoRateLimit {
		return next
	}
	l := newLimits()
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ip := audit.IP(r.Context())
		var lim *limiter
		key := "ip " + ip
		switch p := r.URL.Path; {
		case r.Method == http.MethodPost && p == "/oauth/register":
			lim = l.register
		case strings.HasPrefix(p, "/auth/") && p != "/auth/me", strings.HasPrefix(p, "/oauth/"):
			lim = l.signIn
		case r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions &&
			(strings.HasPrefix(p, "/api/") || p == "/mcp") && !strings.HasSuffix(p, "/presence"):
			lim = l.write
			if u := access.FromContext(r.Context()); u != nil {
				key = "user " + u.Email
			}
		}
		if lim != nil {
			if ok, wait := lim.allow(key, time.Now()); !ok {
				w.Header().Set("Retry-After", fmt.Sprint(int(wait.Seconds())+1))
				writeError(w, http.StatusTooManyRequests, "too many requests, try again later")
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
