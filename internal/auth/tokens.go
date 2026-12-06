package auth

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/mmornati/peitho/internal/store"
)

// Token kinds. Raw tokens start with a prefix that tells their kind.
const (
	KindCLI     = "cli"     // personal token for the peitho CLI (peitho login)
	KindAccess  = "access"  // OAuth access token (MCP clients)
	KindRefresh = "refresh" // OAuth refresh token
	KindSession = "session" // browser session (its id is in the session cookie)
)

var prefixes = map[string]string{KindCLI: "ptc_", KindAccess: "pta_", KindRefresh: "ptr_", KindSession: "pts_"}

// Token is a stored token. Only the SHA-256 of the raw value is kept.
type Token struct {
	Hash     string `json:"hash,omitempty"`
	Kind     string `json:"kind"`
	Email    string `json:"email"`
	Name     string `json:"name,omitempty"`
	Client   string `json:"client,omitempty"` // OAuth client id, or a label for CLI tokens
	Family   string `json:"family,omitempty"` // refresh token rotation family
	Resource string `json:"resource,omitempty"`
	Scope    string `json:"scope,omitempty"` // OAuth scope granted (empty: everything)
	// UsedAt marks a refresh token that was exchanged: it is kept until it
	// expires so that its reuse (a stolen copy) revokes its whole family.
	UsedAt    *time.Time `json:"usedAt,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
	ExpiresAt time.Time  `json:"expiresAt"`
}

// Client is an OAuth client registered with dynamic client registration.
type Client struct {
	ID           string    `json:"client_id"`
	Name         string    `json:"client_name,omitempty"`
	RedirectURIs []string  `json:"redirect_uris"`
	CreatedAt    time.Time `json:"createdAt"`
}

type tokenFile struct {
	Tokens  []Token  `json:"tokens"`
	Clients []Client `json:"clients"`
}

// BlobStore keeps small documents shared by every server instance: the
// deck store implements it on files or on PostgreSQL.
type BlobStore interface {
	Blob(key string) ([]byte, error)
	UpdateBlob(key string, fn func(old []byte) ([]byte, error)) error
}

const tokensKey = "auth/tokens.json" //nolint:gosec // G101: a storage key, not a credential

// tokenStore keeps tokens and OAuth clients in the auth/tokens.json blob.
// Every change is a read-modify-write inside one store transaction, so
// several server instances can share it.
type tokenStore struct {
	blobs BlobStore
	now   func() time.Time
}

func hashToken(raw string) string {
	h := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(h[:])
}

func decodeTokens(b []byte) (*tokenFile, error) {
	var f tokenFile
	if len(b) == 0 {
		return &f, nil
	}
	return &f, json.Unmarshal(b, &f)
}

// view reads the token file.
func (s *tokenStore) view() (*tokenFile, error) {
	b, err := s.blobs.Blob(tokensKey)
	if errors.Is(err, store.ErrNotFound) {
		return &tokenFile{}, nil
	}
	if err != nil {
		return nil, err
	}
	return decodeTokens(b)
}

// update changes the token file atomically and drops expired tokens.
func (s *tokenStore) update(fn func(f *tokenFile) error) error {
	return s.blobs.UpdateBlob(tokensKey, func(old []byte) ([]byte, error) {
		f, err := decodeTokens(old)
		if err != nil {
			return nil, err
		}
		if err := fn(f); err != nil {
			return nil, err
		}
		now := s.now()
		kept := f.Tokens[:0]
		for _, t := range f.Tokens {
			if t.ExpiresAt.After(now) {
				kept = append(kept, t)
			}
		}
		f.Tokens = kept
		return json.Marshal(f)
	})
}

// issue creates a token and returns its raw value.
func (s *tokenStore) issue(t Token, ttl time.Duration) (string, error) {
	raw := prefixes[t.Kind] + randomString(32)
	t.Hash = hashToken(raw)
	t.CreatedAt = s.now()
	t.ExpiresAt = t.CreatedAt.Add(ttl)
	err := s.update(func(f *tokenFile) error {
		f.Tokens = append(f.Tokens, t)
		return nil
	})
	if err != nil {
		return "", err
	}
	return raw, nil
}

// lookup returns a valid token of one of the given kinds.
func (s *tokenStore) lookup(raw string, kinds ...string) (*Token, error) {
	ok := false
	for _, k := range kinds {
		if strings.HasPrefix(raw, prefixes[k]) {
			ok = true
		}
	}
	if !ok {
		return nil, errors.New("unknown token")
	}
	h := hashToken(raw)
	f, err := s.view()
	if err != nil {
		return nil, err
	}
	for _, t := range f.Tokens {
		if t.Hash == h && t.UsedAt == nil && s.now().Before(t.ExpiresAt) {
			for _, k := range kinds {
				if t.Kind == k {
					return &t, nil
				}
			}
		}
	}
	return nil, errors.New("unknown or expired token")
}

// revoke deletes the token with this hash, or every token of a family.
func (s *tokenStore) revoke(match func(Token) bool) error {
	return s.update(func(f *tokenFile) error {
		kept := f.Tokens[:0]
		for _, t := range f.Tokens {
			if !match(t) {
				kept = append(kept, t)
			}
		}
		f.Tokens = kept
		return nil
	})
}

// use marks a refresh token as exchanged. It returns false when it was
// already used or is unknown: the caller then revokes the family.
func (s *tokenStore) use(hash string) (bool, error) {
	ok := false
	err := s.update(func(f *tokenFile) error {
		for i := range f.Tokens {
			if t := &f.Tokens[i]; t.Hash == hash && t.UsedAt == nil {
				now := s.now()
				t.UsedAt = &now
				ok = true
			}
		}
		return nil
	})
	return ok, err
}

// used returns the refresh token with this raw value if it was already
// exchanged, nil otherwise.
func (s *tokenStore) used(raw string) *Token {
	if !strings.HasPrefix(raw, prefixes[KindRefresh]) {
		return nil
	}
	h := hashToken(raw)
	f, err := s.view()
	if err != nil {
		return nil
	}
	for _, t := range f.Tokens {
		if t.Hash == h && t.UsedAt != nil {
			return &t
		}
	}
	return nil
}

func (s *tokenStore) addClient(c Client) error {
	return s.update(func(f *tokenFile) error {
		const maxClients = 1000
		if len(f.Clients) >= maxClients {
			f.Clients = f.Clients[1:]
		}
		f.Clients = append(f.Clients, c)
		return nil
	})
}

func (s *tokenStore) client(id string) (*Client, error) {
	f, err := s.view()
	if err != nil {
		return nil, err
	}
	for _, c := range f.Clients {
		if c.ID == id {
			return &c, nil
		}
	}
	return nil, errors.New("unknown client")
}

func newTokenStore(blobs BlobStore) *tokenStore {
	return &tokenStore{blobs: blobs, now: func() time.Time { return time.Now().UTC() }}
}
