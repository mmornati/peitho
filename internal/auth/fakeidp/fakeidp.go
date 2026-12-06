// Package fakeidp is a minimal OpenID Connect provider for tests. It signs
// in whoever is named by the login_hint parameter (or a default user)
// without asking anything. Never use it outside tests.
package fakeidp

import (
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

// Provider is a fake identity provider.
type Provider struct {
	Issuer      string // set by the caller once the listener is known
	ClientID    string
	DefaultUser string
	// RedirectURIs are the registered callback URLs of the client. Like a
	// real provider, /authorize only redirects to one of them, exactly.
	RedirectURIs []string
	// Subjects overrides the subject ("sub") of an email (default
	// "sub-<email>"): another account that uses the same address.
	Subjects map[string]string

	key   *rsa.PrivateKey
	mu    sync.Mutex
	codes map[string]grant
}

type grant struct{ email, nonce string }

// New creates a provider. Set Issuer to the URL it is served on.
func New(clientID, defaultUser string) (*Provider, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	return &Provider{ClientID: clientID, DefaultUser: defaultUser, key: key, codes: map[string]grant{}}, nil
}

// SetSubject makes another account sign in with this email.
func (p *Provider) SetSubject(email, sub string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.Subjects == nil {
		p.Subjects = map[string]string{}
	}
	p.Subjects[email] = sub
}

// Handler serves discovery, keys, authorization and token endpoints.
func (p *Provider) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, map[string]any{
			"issuer": p.Issuer, "authorization_endpoint": p.Issuer + "/authorize", "token_endpoint": p.Issuer + "/token",
			"jwks_uri": p.Issuer + "/jwks", "response_types_supported": []string{"code"},
			"subject_types_supported": []string{"public"}, "id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	m.HandleFunc("GET /jwks", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &p.key.PublicKey, KeyID: "k1", Algorithm: "RS256", Use: "sig"}}})
	})
	m.HandleFunc("GET /authorize", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("client_id") != p.ClientID {
			http.Error(w, "unknown client", http.StatusBadRequest)
			return
		}
		email := q.Get("login_hint")
		if email == "" {
			email = p.DefaultUser
		}
		code := random()
		p.mu.Lock()
		p.codes[code] = grant{email, q.Get("nonce")}
		p.mu.Unlock()
		registered, ok := p.registered(q.Get("redirect_uri"))
		if !ok {
			http.Error(w, "redirect_uri is not registered for this client", http.StatusBadRequest)
			return
		}
		to, err := url.Parse(registered)
		if err != nil {
			http.Error(w, "bad redirect", http.StatusBadRequest)
			return
		}
		v := to.Query()
		v.Set("code", code)
		v.Set("state", q.Get("state"))
		to.RawQuery = v.Encode()
		http.Redirect(w, r, to.String(), http.StatusFound)
	})
	m.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		p.mu.Lock()
		g, ok := p.codes[r.PostForm.Get("code")]
		delete(p.codes, r.PostForm.Get("code"))
		p.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			writeJSON(w, map[string]string{"error": "invalid_grant"})
			return
		}
		idt, err := p.idToken(g)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		writeJSON(w, map[string]any{"access_token": random(), "token_type": "Bearer", "expires_in": 3600, "id_token": idt})
	})
	return m
}

// registered returns the registered redirect URI equal to uri.
func (p *Provider) registered(uri string) (string, bool) {
	for _, r := range p.RedirectURIs {
		if r == uri {
			return r, true
		}
	}
	return "", false
}

func (p *Provider) idToken(g grant) (string, error) {
	sig, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: p.key}, (&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "k1"))
	if err != nil {
		return "", err
	}
	now := time.Now()
	name, _, _ := strings.Cut(g.email, "@")
	p.mu.Lock()
	sub := p.Subjects[g.email]
	p.mu.Unlock()
	if sub == "" {
		sub = "sub-" + g.email
	}
	claims := map[string]any{
		"iss": p.Issuer, "sub": sub, "aud": p.ClientID, "iat": now.Unix(), "exp": now.Add(time.Hour).Unix(),
		"nonce": g.nonce, "email": g.email, "email_verified": true, "name": strings.ToUpper(name[:1]) + name[1:],
	}
	return jwt.Signed(sig).Claims(claims).Serialize()
}

func random() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
