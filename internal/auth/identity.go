package auth

import (
	"encoding/json"
	"errors"
	"sort"
	"time"

	"github.com/mmornati/peitho/internal/access"
)

// identity is what the identity provider tells about the person signing in.
// Issuer and Subject name the account at the provider; they never change for
// an account, while its email can (and, at some providers, can be set by the
// person to any address).
type identity struct {
	Email, Name     string
	Issuer, Subject string
}

// binding ties an email to the account that first signed in with it.
type binding struct {
	Provider string    `json:"provider"` // the configured provider when it was made
	Issuer   string    `json:"iss"`
	Subject  string    `json:"sub"`
	At       time.Time `json:"at"`
}

const identitiesKey = "auth/identities.json"

// provider names the configured identity provider: bindings made with
// another provider (the server moved from one to another) are replaced.
func (a *Auth) provider() string {
	switch {
	case a.saml != nil:
		return "saml " + a.cfg.SAMLMetadata
	case a.github != nil:
		return "github " + a.cfg.GitHubURL
	default:
		return "oidc " + a.cfg.Issuer
	}
}

var errBound = errors.New("email bound to another account")

// bindIdentity checks that an email signs in with the same account as the
// first time: Peitho knows people by their email, so an account of another
// tenant, or another account that took the address, must not inherit their
// decks. The first sign-in binds the email; an identity without a subject
// (SAML with transient NameIDs) is not bound.
func (a *Auth) bindIdentity(email string, id identity) error {
	if id.Subject == "" {
		return nil
	}
	prov := a.provider()
	return a.cfg.Blobs.UpdateBlob(identitiesKey, func(old []byte) ([]byte, error) {
		m := map[string]binding{}
		if len(old) > 0 {
			if err := json.Unmarshal(old, &m); err != nil {
				return nil, err
			}
		}
		if b, ok := m[email]; ok && b.Provider == prov {
			if b.Issuer != id.Issuer || b.Subject != id.Subject {
				return nil, errBound
			}
			return old, nil
		}
		m[email] = binding{Provider: prov, Issuer: id.Issuer, Subject: id.Subject, At: time.Now().UTC()}
		return json.Marshal(m)
	})
}

// Unlink forgets the account bound to an email, so that the next sign-in
// with this email binds it again (the person's account changed at the
// identity provider). It returns false if the email was not bound.
func (a *Auth) Unlink(email string) (bool, error) {
	email = access.NormalizeEmail(email)
	found := false
	err := a.cfg.Blobs.UpdateBlob(identitiesKey, func(old []byte) ([]byte, error) {
		m := map[string]binding{}
		if len(old) > 0 {
			if err := json.Unmarshal(old, &m); err != nil {
				return nil, err
			}
		}
		_, found = m[email]
		delete(m, email)
		return json.Marshal(m)
	})
	return found, err
}

// Session is a browser session or a token of a person, as shown to admins.
type Session struct {
	Kind      string    `json:"kind"`
	Client    string    `json:"client,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// Sessions lists the browser sessions and tokens of a person.
func (a *Auth) Sessions(email string) ([]Session, error) {
	email = access.NormalizeEmail(email)
	f, err := a.tokens.view()
	if err != nil {
		return nil, err
	}
	now := a.tokens.now()
	out := []Session{}
	for _, t := range f.Tokens {
		if t.Email == email && t.UsedAt == nil && t.ExpiresAt.After(now) {
			out = append(out, Session{Kind: t.Kind, Client: t.Client, CreatedAt: t.CreatedAt, ExpiresAt: t.ExpiresAt})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].CreatedAt.After(out[j].CreatedAt) })
	return out, nil
}

// RevokeUser ends every browser session and revokes every token (CLI, MCP
// clients) of a person, for someone who leaves or a lost laptop. It
// returns how many were revoked.
func (a *Auth) RevokeUser(email string) (int, error) {
	email = access.NormalizeEmail(email)
	n := 0
	err := a.tokens.revoke(func(t Token) bool {
		if t.Email == email {
			n++
			return true
		}
		return false
	})
	return n, err
}
