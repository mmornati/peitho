package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

const (
	sessionCookie = "peitho_session"
	loginCookie   = "peitho_login"
	loginTTL      = 10 * time.Minute
)

// signer signs small JSON payloads stored in cookies.
type signer struct{ key []byte }

func (s signer) encode(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	payload := base64.RawURLEncoding.EncodeToString(b)
	return payload + "." + s.mac(payload), nil
}

func (s signer) decode(raw string, v any) error {
	payload, sig, ok := strings.Cut(raw, ".")
	if !ok || !hmac.Equal([]byte(sig), []byte(s.mac(payload))) {
		return errors.New("bad signature")
	}
	b, err := base64.RawURLEncoding.DecodeString(payload)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, v)
}

func (s signer) mac(payload string) string {
	m := hmac.New(sha256.New, s.key)
	m.Write([]byte(payload))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil))
}

// session is the content of the session cookie. ID is a session token
// kept on the server: removing it (sign-out, revocation by an admin) ends
// the session even if someone kept a copy of the cookie.
type session struct {
	ID      string `json:"i"`
	Email   string `json:"e"`
	Name    string `json:"n,omitempty"`
	Expires int64  `json:"x"`
}

// pendingLogin is the content of the login cookie, kept during the OIDC
// round trip.
type pendingLogin struct {
	State    string `json:"s"`
	Nonce    string `json:"o"`
	Verifier string `json:"v"`
	Next     string `json:"t"`
	Expires  int64  `json:"x"`
}

func (a *Auth) setCookie(w http.ResponseWriter, name, value string, ttl time.Duration) {
	// Secure is on whenever the public URL is https (off for http://localhost).
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: see above
		Name: name, Value: value, Path: "/", HttpOnly: true, Secure: a.secure,
		SameSite: http.SameSiteLaxMode, MaxAge: int(ttl.Seconds()),
	})
}

func (a *Auth) clearCookie(w http.ResponseWriter, name string) {
	http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/", HttpOnly: true, Secure: a.secure, SameSite: http.SameSiteLaxMode, MaxAge: -1}) //nolint:gosec // G124: Secure follows the public URL scheme
}

func (a *Auth) readSession(r *http.Request) *session {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return nil
	}
	var s session
	if err := a.sign.decode(c.Value, &s); err != nil || time.Now().Unix() > s.Expires || s.Email == "" || s.ID == "" {
		return nil
	}
	t, err := a.tokens.lookup(s.ID, KindSession)
	if err != nil || t.Email != s.Email {
		return nil
	}
	return &s
}

const sessionKeyName = "auth/session.key"

// loadOrCreateKey returns the session signing key: the given one, or a
// random key kept in the auth/session.key blob, created on first use. The
// first instance to start creates it; the others read the same key.
func loadOrCreateKey(blobs BlobStore, given []byte) ([]byte, error) {
	if len(given) > 0 {
		if len(given) < 32 {
			return nil, errors.New("the session key must be at least 32 bytes")
		}
		return given, nil
	}
	var key []byte
	err := blobs.UpdateBlob(sessionKeyName, func(old []byte) ([]byte, error) {
		if len(old) >= 32 {
			key = old
			return old, nil
		}
		key = make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		return key, nil
	})
	return key, err
}

// randomString returns n random bytes, base64url-encoded.
func randomString(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

// safeNext keeps only local paths as post-login destinations.
func safeNext(next string) string {
	if next == "" || !strings.HasPrefix(next, "/") || strings.HasPrefix(next, "//") || strings.HasPrefix(next, `/\`) {
		return "/"
	}
	return next
}
