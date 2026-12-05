package auth

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Token kinds. Raw tokens start with a prefix that tells their kind.
const (
	KindCLI     = "cli"     // personal token for the peitho CLI (peitho login)
	KindAccess  = "access"  // OAuth access token (MCP clients)
	KindRefresh = "refresh" // OAuth refresh token
)

var prefixes = map[string]string{KindCLI: "ptc_", KindAccess: "pta_", KindRefresh: "ptr_"}

// Token is a stored token. Only the SHA-256 of the raw value is kept.
type Token struct {
	Hash      string    `json:"hash"`
	Kind      string    `json:"kind"`
	Email     string    `json:"email"`
	Name      string    `json:"name,omitempty"`
	Client    string    `json:"client,omitempty"` // OAuth client id, or a label for CLI tokens
	Family    string    `json:"family,omitempty"` // refresh token rotation family
	Resource  string    `json:"resource,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	ExpiresAt time.Time `json:"expiresAt"`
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

// tokenStore keeps tokens and OAuth clients in dir/tokens.json.
type tokenStore struct {
	path string
	mu   sync.Mutex
	now  func() time.Time
}

func hashToken(raw string) string {
	h := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(h[:])
}

func (s *tokenStore) load() (*tokenFile, error) {
	var f tokenFile
	b, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return &f, nil
	}
	if err != nil {
		return nil, err
	}
	return &f, json.Unmarshal(b, &f)
}

func (s *tokenStore) save(f *tokenFile) error {
	now := s.now()
	kept := f.Tokens[:0]
	for _, t := range f.Tokens {
		if t.ExpiresAt.After(now) {
			kept = append(kept, t)
		}
	}
	f.Tokens = kept
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// issue creates a token and returns its raw value.
func (s *tokenStore) issue(t Token, ttl time.Duration) (string, error) {
	raw := prefixes[t.Kind] + randomString(32)
	t.Hash = hashToken(raw)
	t.CreatedAt = s.now()
	t.ExpiresAt = t.CreatedAt.Add(ttl)
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return "", err
	}
	f.Tokens = append(f.Tokens, t)
	return raw, s.save(f)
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
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return nil, err
	}
	for _, t := range f.Tokens {
		if t.Hash == h && s.now().Before(t.ExpiresAt) {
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
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return err
	}
	kept := f.Tokens[:0]
	for _, t := range f.Tokens {
		if !match(t) {
			kept = append(kept, t)
		}
	}
	f.Tokens = kept
	return s.save(f)
}

func (s *tokenStore) addClient(c Client) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
	if err != nil {
		return err
	}
	const maxClients = 1000
	if len(f.Clients) >= maxClients {
		f.Clients = f.Clients[1:]
	}
	f.Clients = append(f.Clients, c)
	return s.save(f)
}

func (s *tokenStore) client(id string) (*Client, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f, err := s.load()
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

func newTokenStore(dir string) (*tokenStore, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	return &tokenStore{path: filepath.Join(dir, "tokens.json"), now: func() time.Time { return time.Now().UTC() }}, nil
}
