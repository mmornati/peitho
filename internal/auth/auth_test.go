package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/mmornati/peitho/internal/access"
	"github.com/mmornati/peitho/internal/auth/fakeidp"
	"github.com/mmornati/peitho/internal/store"
)

type env struct {
	a      *Auth
	srv    *httptest.Server
	idp    *httptest.Server
	client *http.Client // browser: cookies, no redirects followed automatically
	p      *fakeidp.Provider
}

func newEnv(t *testing.T, cfg Config) *env {
	t.Helper()
	p, err := fakeidp.New("peitho-test", "alice@example.com")
	if err != nil {
		t.Fatal(err)
	}
	idp := httptest.NewServer(p.Handler())
	t.Cleanup(idp.Close)
	p.Issuer = idp.URL

	mux := http.NewServeMux()
	var a *Auth
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { a.Middleware(mux).ServeHTTP(w, r) }))
	t.Cleanup(srv.Close)
	p.RedirectURIs = []string{srv.URL + "/auth/callback"}
	cfg.BaseURL, cfg.Issuer, cfg.ClientID, cfg.Blobs = srv.URL, idp.URL, "peitho-test", newBlobs(t)
	a, err = New(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	a.Routes(mux)
	mux.HandleFunc("GET /whoami", func(w http.ResponseWriter, r *http.Request) {
		if u := access.FromContext(r.Context()); u != nil {
			_, _ = io.WriteString(w, u.Email)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	})
	jar, _ := cookiejar.New(nil)
	return &env{a: a, srv: srv, idp: idp, client: &http.Client{Jar: jar}, p: p}
}

// signIn runs the browser sign-in through the fake provider.
func (e *env) signIn(t *testing.T, email, next string) *http.Response {
	t.Helper()
	res, err := e.client.Get(e.srv.URL + "/auth/login?login_hint=" + url.QueryEscape(email) + "&next=" + url.QueryEscape(next))
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func body(t *testing.T, res *http.Response) string {
	t.Helper()
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	return string(b)
}

func TestBrowserSignIn(t *testing.T) {
	e := newEnv(t, Config{AllowedDomains: []string{"example.com"}, Admins: []string{"boss@other.org"}})
	res := e.signIn(t, "alice@example.com", "/whoami")
	if got := body(t, res); res.StatusCode != 200 || got != "alice@example.com" {
		t.Fatalf("after sign-in: %d %q", res.StatusCode, got)
	}
	res, _ = e.client.Get(e.srv.URL + "/auth/me")
	var me access.User
	_ = json.Unmarshal([]byte(body(t, res)), &me)
	if me.Email != "alice@example.com" || me.Name != "Alice" || me.Admin {
		t.Fatalf("me: %+v", me)
	}
	// Logout clears the session.
	res, _ = e.client.Post(e.srv.URL+"/auth/logout", "", nil)
	_ = res.Body.Close()
	res, _ = e.client.Get(e.srv.URL + "/whoami")
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("after logout: %d", res.StatusCode)
	}
	// Admins are allowed whatever their domain.
	res = e.signIn(t, "boss@other.org", "/auth/me")
	if !strings.Contains(body(t, res), `"admin":true`) {
		t.Fatal("admin flag missing")
	}
}

func TestSignInRefusesOtherDomains(t *testing.T) {
	e := newEnv(t, Config{AllowedDomains: []string{"example.com"}})
	res := e.signIn(t, "mallory@evil.test", "/whoami")
	if res.StatusCode != http.StatusForbidden || !strings.Contains(body(t, res), "not allowed") {
		t.Fatalf("got %d", res.StatusCode)
	}
	res, _ = e.client.Get(e.srv.URL + "/whoami")
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatal("refused user got a session")
	}
}

func TestOpenRedirectIsBlocked(t *testing.T) {
	for in, want := range map[string]string{"//evil.test": "/", "https://evil.test": "/", `/\evil`: "/", "/d/3": "/d/3", "": "/"} {
		if got := safeNext(in); got != want {
			t.Errorf("safeNext(%q) = %q", in, got)
		}
	}
}

func TestForgedSessionIsIgnored(t *testing.T) {
	e := newEnv(t, Config{AllowAnyAccount: true})
	other := signer{key: []byte(strings.Repeat("k", 32))}
	v, _ := other.encode(session{Email: "alice@example.com", Expires: 1 << 40})
	req, _ := http.NewRequest("GET", e.srv.URL+"/whoami", nil)
	req.AddCookie(&http.Cookie{Name: sessionCookie, Value: v})
	res, _ := http.DefaultClient.Do(req)
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("forged cookie accepted: %d", res.StatusCode)
	}
}

func noRedirect(c *http.Client) *http.Client {
	cp := *c
	cp.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &cp
}

func TestCLILogin(t *testing.T) {
	e := newEnv(t, Config{AllowAnyAccount: true})
	state := strings.Repeat("s", 20)
	consentURL := "/auth/cli?port=45678&state=" + state
	// Not signed in: the consent page sends the browser through sign-in and back.
	res := e.signIn(t, "alice@example.com", consentURL)
	if page := body(t, res); !strings.Contains(page, "Connect the Peitho CLI?") {
		t.Fatalf("consent page not shown: %s", page)
	}
	res, err := noRedirect(e.client).PostForm(e.srv.URL+"/auth/cli", url.Values{"port": {"45678"}, "state": {state}})
	if err != nil {
		t.Fatal(err)
	}
	loc, _ := url.Parse(res.Header.Get("Location"))
	if res.StatusCode != http.StatusFound || loc.Host != "127.0.0.1:45678" || loc.Query().Get("state") != state {
		t.Fatalf("redirect: %d %s", res.StatusCode, loc)
	}
	tok := loc.Query().Get("token")
	req, _ := http.NewRequest("GET", e.srv.URL+"/whoami", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	res, _ = http.DefaultClient.Do(req)
	if got := body(t, res); got != "alice@example.com" {
		t.Fatalf("token user: %q", got)
	}
	// A bearer token alone cannot approve anything.
	req, _ = http.NewRequest("POST", e.srv.URL+"/auth/cli", strings.NewReader(url.Values{"port": {"45678"}, "state": {state}}.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Authorization", "Bearer "+tok)
	res, _ = noRedirect(http.DefaultClient).Do(req)
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("token approved a CLI login: %d", res.StatusCode)
	}
}

func TestMCPOAuthFlow(t *testing.T) {
	e := newEnv(t, Config{AllowAnyAccount: true})
	// Metadata.
	res, _ := http.Get(e.srv.URL + "/.well-known/oauth-protected-resource/mcp")
	var prm map[string]any
	_ = json.Unmarshal([]byte(body(t, res)), &prm)
	if prm["resource"] != e.srv.URL+"/mcp" {
		t.Fatalf("resource metadata: %v", prm)
	}
	res, _ = http.Get(e.srv.URL + "/.well-known/oauth-authorization-server")
	var asm map[string]any
	_ = json.Unmarshal([]byte(body(t, res)), &asm)
	if asm["registration_endpoint"] != e.srv.URL+"/oauth/register" {
		t.Fatalf("server metadata: %v", asm)
	}
	// Dynamic client registration.
	redirect := "http://127.0.0.1:33418/callback"
	res, _ = http.Post(e.srv.URL+"/oauth/register", "application/json", strings.NewReader(`{"client_name":"Claude Code","redirect_uris":["`+redirect+`"],"token_endpoint_auth_method":"none"}`))
	var reg map[string]any
	_ = json.Unmarshal([]byte(body(t, res)), &reg)
	clientID, _ := reg["client_id"].(string)
	if res.StatusCode != http.StatusCreated || clientID == "" {
		t.Fatalf("register: %d %v", res.StatusCode, reg)
	}
	res, _ = http.Post(e.srv.URL+"/oauth/register", "application/json", strings.NewReader(`{"redirect_uris":["http://evil.test/cb"]}`))
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("http redirect on a public host accepted: %d", res.StatusCode)
	}
	// Authorization with PKCE: sign in, consent, approve.
	verifier := strings.Repeat("v", 50)
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{"client_id": {clientID}, "redirect_uri": {redirect}, "response_type": {"code"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"},
		"state": {"xyz"}, "resource": {e.srv.URL + "/mcp"}}
	res = e.signIn(t, "alice@example.com", "/oauth/authorize?"+q.Encode())
	if page := body(t, res); !strings.Contains(page, "Connect Claude Code to Peitho?") {
		t.Fatalf("consent page: %s", page)
	}
	res, _ = noRedirect(e.client).PostForm(e.srv.URL+"/oauth/authorize", q)
	loc, _ := url.Parse(res.Header.Get("Location"))
	code := loc.Query().Get("code")
	if res.StatusCode != http.StatusFound || code == "" || loc.Query().Get("state") != "xyz" {
		t.Fatalf("approve: %d %s", res.StatusCode, loc)
	}
	// Wrong verifier.
	tokenReq := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "client_id": {clientID}, "redirect_uri": {redirect}, "code_verifier": {"wrong" + verifier}}
	res, _ = http.PostForm(e.srv.URL+"/oauth/token", tokenReq)
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("bad verifier accepted: %d", res.StatusCode)
	}
	// The code was consumed by the failed attempt: start again.
	res, _ = noRedirect(e.client).PostForm(e.srv.URL+"/oauth/authorize", q)
	loc, _ = url.Parse(res.Header.Get("Location"))
	tokenReq.Set("code", loc.Query().Get("code"))
	tokenReq.Set("code_verifier", verifier)
	res, _ = http.PostForm(e.srv.URL+"/oauth/token", tokenReq)
	var tok map[string]any
	_ = json.Unmarshal([]byte(body(t, res)), &tok)
	at, _ := tok["access_token"].(string)
	rt, _ := tok["refresh_token"].(string)
	if at == "" || rt == "" {
		t.Fatalf("token: %v", tok)
	}
	info, err := e.a.TokenVerifier()(context.Background(), at, nil)
	if err != nil || info.UserID != "alice@example.com" {
		t.Fatalf("verify: %v %v", info, err)
	}
	if u := e.a.UserFromTokenInfo(info); u.Email != "alice@example.com" || u.Name != "Alice" {
		t.Fatalf("user: %+v", u)
	}
	if _, err := e.a.TokenVerifier()(context.Background(), rt, nil); err == nil {
		t.Fatal("refresh token accepted as access token")
	}
	// Refresh rotates the refresh token.
	ref := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {rt}, "client_id": {clientID}}
	res, _ = http.PostForm(e.srv.URL+"/oauth/token", ref)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("refresh: %d %s", res.StatusCode, body(t, res))
	}
	_ = res.Body.Close()
	res, _ = http.PostForm(e.srv.URL+"/oauth/token", ref)
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("reused refresh token accepted: %d", res.StatusCode)
	}
}

func TestRedirectRules(t *testing.T) {
	for u, want := range map[string]bool{
		"https://claude.ai/api/mcp/auth_callback": true, "http://localhost:1234/cb": true, "http://127.0.0.1/cb": true,
		"vscode://vscode.github-authentication/did-authenticate": true, "http://example.com/cb": false,
		"javascript:alert(1)": false, "https://x.test/cb#frag": false,
	} {
		if validRedirect(u) != want {
			t.Errorf("validRedirect(%q) != %v", u, want)
		}
	}
	if !redirectMatches("http://127.0.0.1:1000/cb", "http://127.0.0.1:2000/cb") || redirectMatches("https://a.test/cb", "https://a.test/cb2") {
		t.Error("redirectMatches")
	}
}

func newBlobs(t *testing.T) BlobStore {
	t.Helper()
	st, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestAllowedListIsRequired(t *testing.T) {
	_, err := New(context.Background(), Config{BaseURL: "http://x", Issuer: "http://idp", ClientID: "c", Blobs: newBlobs(t)})
	if err == nil || !strings.Contains(err.Error(), "--allow-any-account") {
		t.Fatalf("no allowed list: err = %v, want a refusal naming --allow-any-account", err)
	}
	only := newEnv(t, Config{Admins: []string{"boss@example.com"}}).a
	if !only.Allowed("boss@example.com") || only.Allowed("someone@gmail.com") {
		t.Error("with only --admins, only the admins may sign in")
	}
	anyone := newEnv(t, Config{AllowAnyAccount: true}).a
	if !anyone.Allowed("someone@gmail.com") || anyone.Allowed("") {
		t.Error("--allow-any-account: any address but the empty one should be allowed")
	}
	if u := anyone.User("someone@gmail.com"); u == nil || u.Email != "someone@gmail.com" {
		t.Errorf("User = %+v", u)
	}
	if u := only.User("someone@gmail.com"); u != nil {
		t.Errorf("User of a refused account = %+v, want nil", u)
	}
}

func (e *env) whoami(t *testing.T, cookie string) int {
	t.Helper()
	req, _ := http.NewRequest("GET", e.srv.URL+"/whoami", nil)
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookie})
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	return res.StatusCode
}

func (e *env) sessionCookie(t *testing.T) string {
	t.Helper()
	u, _ := url.Parse(e.srv.URL)
	for _, c := range e.client.Jar.Cookies(u) {
		if c.Name == sessionCookie {
			return c.Value
		}
	}
	t.Fatal("no session cookie")
	return ""
}

func TestSessionsAreKeptOnTheServer(t *testing.T) {
	e := newEnv(t, Config{AllowedDomains: []string{"example.com"}})
	_ = body(t, e.signIn(t, "alice@example.com", "/whoami"))
	copied := e.sessionCookie(t)
	if e.whoami(t, copied) != http.StatusOK {
		t.Fatal("session cookie not accepted")
	}
	// Signing out ends the session for every copy of the cookie.
	res, _ := e.client.Post(e.srv.URL+"/auth/logout", "", nil)
	_ = res.Body.Close()
	if code := e.whoami(t, copied); code != http.StatusUnauthorized {
		t.Fatalf("copied cookie after sign-out: %d", code)
	}
	// An admin revokes everything of a person.
	_ = body(t, e.signIn(t, "alice@example.com", "/whoami"))
	copied = e.sessionCookie(t)
	if _, err := e.a.IssueCLIToken("alice@example.com", "Alice"); err != nil {
		t.Fatal(err)
	}
	list, err := e.a.Sessions("Alice@example.com")
	if err != nil || len(list) != 2 {
		t.Fatalf("sessions: %v %+v", err, list)
	}
	if n, err := e.a.RevokeUser("alice@example.com"); err != nil || n != 2 {
		t.Fatalf("revoke: %d %v", n, err)
	}
	if code := e.whoami(t, copied); code != http.StatusUnauthorized {
		t.Fatalf("after revocation: %d", code)
	}
	// Sessions are short by default.
	if e.a.cfg.SessionTTL != DefaultSessionTTL || DefaultSessionTTL > 24*time.Hour {
		t.Fatalf("session TTL %s", e.a.cfg.SessionTTL)
	}
}

func TestEmailIsBoundToItsAccount(t *testing.T) {
	e := newEnv(t, Config{AllowedDomains: []string{"example.com"}})
	_ = body(t, e.signIn(t, "alice@example.com", "/whoami"))
	res, _ := e.client.Post(e.srv.URL+"/auth/logout", "", nil)
	_ = res.Body.Close()
	// Another account of the provider shows up with Alice's address (a
	// multi-tenant provider, or an address that changed hands).
	e.p.SetSubject("alice@example.com", "someone-else")
	res = e.signIn(t, "alice@example.com", "/whoami")
	if got := body(t, res); res.StatusCode != http.StatusForbidden || !strings.Contains(got, "already linked") {
		t.Fatalf("other account: %d %s", res.StatusCode, got)
	}
	// The admin confirms the change of account.
	if ok, err := e.a.Unlink("alice@example.com"); !ok || err != nil {
		t.Fatalf("unlink: %v %v", ok, err)
	}
	res = e.signIn(t, "alice@example.com", "/whoami")
	if got := body(t, res); res.StatusCode != http.StatusOK || got != "alice@example.com" {
		t.Fatalf("after unlink: %d %s", res.StatusCode, got)
	}
}
