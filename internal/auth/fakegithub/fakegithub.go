// Package fakegithub is a minimal stand-in for GitHub's OAuth App sign-in
// and the two REST calls Peitho makes (/user, /user/emails), for tests. It
// signs in whoever is named by the login parameter (an email address, or
// a default user) without asking. An address that starts with
// "unverified" has no verified email. Never use it outside tests.
package fakegithub

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

// Provider is a fake GitHub.
type Provider struct {
	ClientID, ClientSecret string
	DefaultUser            string
	// RedirectURIs are the callback URLs of the OAuth App: /authorize only
	// redirects to one of them, exactly.
	RedirectURIs []string

	mu     sync.Mutex
	codes  map[string]grant
	tokens map[string]string // access token -> email
}

type grant struct{ email, challenge, redirect string }

// New creates a fake GitHub with one OAuth App.
func New(clientID, clientSecret, defaultUser string) *Provider {
	return &Provider{ClientID: clientID, ClientSecret: clientSecret, DefaultUser: defaultUser,
		codes: map[string]grant{}, tokens: map[string]string{}}
}

// Handler serves both github.com and api.github.com: use the same URL for
// both in tests.
func (p *Provider) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("fake GitHub\n")) })
	m.HandleFunc("GET /login/oauth/authorize", p.authorize)
	m.HandleFunc("POST /login/oauth/access_token", p.token)
	m.HandleFunc("GET /user", p.user)
	m.HandleFunc("GET /user/emails", p.emails)
	return m
}

func random() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (p *Provider) authorize(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	redirect := ""
	for _, u := range p.RedirectURIs {
		if u == q.Get("redirect_uri") {
			redirect = u // the registered value, not the request's
		}
	}
	if q.Get("client_id") != p.ClientID || redirect == "" {
		http.Error(w, "unknown application or redirect_uri", http.StatusBadRequest)
		return
	}
	email := q.Get("login")
	if email == "" {
		email = p.DefaultUser
	}
	code := random()
	p.mu.Lock()
	p.codes[code] = grant{email: email, challenge: q.Get("code_challenge"), redirect: redirect}
	p.mu.Unlock()
	to, _ := url.Parse(redirect)
	v := to.Query()
	v.Set("code", code)
	v.Set("state", q.Get("state"))
	to.RawQuery = v.Encode()
	http.Redirect(w, r, to.String(), http.StatusFound) //nolint:gosec // G710: a registered redirect URI
}

func (p *Provider) token(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseForm()
	f := r.PostForm
	p.mu.Lock()
	g, found := p.codes[f.Get("code")]
	delete(p.codes, f.Get("code"))
	p.mu.Unlock()
	sum := sha256.Sum256([]byte(f.Get("code_verifier")))
	// Like GitHub, errors come back with status 200 and an error field.
	w.Header().Set("Content-Type", "application/x-www-form-urlencoded")
	switch {
	case f.Get("client_id") != p.ClientID || f.Get("client_secret") != p.ClientSecret:
		_, _ = w.Write([]byte("error=incorrect_client_credentials"))
	case !found || g.redirect != f.Get("redirect_uri"):
		_, _ = w.Write([]byte("error=bad_verification_code"))
	case g.challenge != "" && base64.RawURLEncoding.EncodeToString(sum[:]) != g.challenge:
		_, _ = w.Write([]byte("error=bad_verification_code"))
	default:
		tok := "gho_" + random()
		p.mu.Lock()
		p.tokens[tok] = g.email
		p.mu.Unlock()
		_, _ = w.Write([]byte(url.Values{"access_token": {tok}, "token_type": {"bearer"}, "scope": {"read:user,user:email"}}.Encode()))
	}
}

func (p *Provider) who(w http.ResponseWriter, r *http.Request) (string, bool) {
	tok, _ := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	p.mu.Lock()
	email, ok := p.tokens[tok]
	p.mu.Unlock()
	if !ok {
		http.Error(w, `{"message":"Bad credentials"}`, http.StatusUnauthorized)
	}
	return email, ok
}

func (p *Provider) user(w http.ResponseWriter, r *http.Request) {
	email, ok := p.who(w, r)
	if !ok {
		return
	}
	login, _, _ := strings.Cut(email, "@")
	name := strings.ToUpper(login[:1]) + login[1:] + " Octo"
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"login": login, "name": name})
}

func (p *Provider) emails(w http.ResponseWriter, r *http.Request) {
	email, ok := p.who(w, r)
	if !ok {
		return
	}
	login, _, _ := strings.Cut(email, "@")
	verified := !strings.HasPrefix(email, "unverified")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode([]map[string]any{
		{"email": login + "@users.noreply.github.com", "primary": false, "verified": true},
		{"email": email, "primary": true, "verified": verified},
	})
}
