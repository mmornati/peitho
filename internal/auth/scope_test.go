package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/mmornati/peitho/internal/access"
)

func TestParseScope(t *testing.T) {
	for _, c := range []struct {
		in   string
		want *access.Scope
		out  string
	}{
		{"", nil, "decks"},
		{"decks", nil, "decks"},
		{"decks:read decks:write", nil, "decks"},
		{"decks:read", &access.Scope{ReadOnly: true}, "decks:read"},
		{"decks:read deck:3 deck:3 deck:x deck:-1", &access.Scope{ReadOnly: true, Decks: []int{3}}, "decks:read deck:3"},
		{"deck:4 deck:5", &access.Scope{Decks: []int{4, 5}}, "decks:read decks:write deck:4 deck:5"},
		{"openid profile", nil, "decks"},
	} {
		got := parseScope(c.in)
		if (got == nil) != (c.want == nil) || got != nil && (got.ReadOnly != c.want.ReadOnly || !slices.Equal(got.Decks, c.want.Decks)) {
			t.Errorf("parseScope(%q) = %+v, want %+v", c.in, got, c.want)
		}
		if s := scopeString(got); s != c.out {
			t.Errorf("scopeString(parseScope(%q)) = %q, want %q", c.in, s, c.out)
		}
	}
	// The person can only take rights away on the consent page.
	form := url.Values{"access": {"write"}, "decks": {"3, 9"}}
	if sc := narrowScope(parseScope("decks:read deck:3 deck:4"), form); !sc.ReadOnly || !slices.Equal(sc.Decks, []int{3}) {
		t.Errorf("narrowed: %+v", sc)
	}
	if sc := narrowScope(parseScope("deck:4"), url.Values{"decks": {"5"}}); sc.Allows(4) || sc.Allows(5) || sc.CanCreate() {
		t.Errorf("no deck in common: %+v", sc)
	}
	if sc := narrowScope(nil, url.Values{"access": {"read"}}); scopeString(sc) != "decks:read" {
		t.Errorf("read only: %+v", sc)
	}
	if sc := narrowScope(nil, url.Values{"decks": {"#12 14"}}); scopeString(sc) != "decks:read decks:write deck:12 deck:14" {
		t.Errorf("decks: %q", scopeString(sc))
	}
	// A scope with no deck in common survives a round trip.
	if sc := parseScope(scopeString(&access.Scope{Decks: []int{0}})); sc == nil || sc.Allows(1) {
		t.Errorf("deck:0 became %+v", sc)
	}
}

func TestClientAllowed(t *testing.T) {
	allowed := []string{"claude.ai", "vscode:", "localhost"}
	for u, want := range map[string]bool{
		"https://claude.ai/api/mcp/auth_callback": true,
		"https://app.claude.ai/cb":                true,
		"https://evilclaude.ai/cb":                false,
		"https://claude.ai.evil.test/cb":          false,
		"vscode://vscode.github-authentication":   true,
		"cursor://anysphere.cursor/cb":            false,
		"http://127.0.0.1:33418/callback":         true,
		"http://claude.ai/cb":                     false,
	} {
		if got := clientAllowed(allowed, u); got != want {
			t.Errorf("clientAllowed(%q) = %v", u, got)
		}
	}
	if !clientAllowed(nil, "cursor://x/cb") {
		t.Error("an empty list must allow every client")
	}
}

// oauthFlow registers a client and runs the authorization code flow,
// posting extra fields on the consent page. It returns the token answer.
func (e *env) oauthFlow(t *testing.T, redirect, scope string, extra url.Values) (map[string]any, string, string) {
	t.Helper()
	res, _ := http.Post(e.srv.URL+"/oauth/register", "application/json", strings.NewReader(`{"client_name":"Agent","redirect_uris":["`+redirect+`"]}`))
	var reg map[string]any
	_ = json.Unmarshal([]byte(body(t, res)), &reg)
	clientID, _ := reg["client_id"].(string)
	if clientID == "" {
		t.Fatalf("register: %v", reg)
	}
	verifier := strings.Repeat("w", 50)
	sum := sha256.Sum256([]byte(verifier))
	q := url.Values{"client_id": {clientID}, "redirect_uri": {redirect}, "response_type": {"code"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"}, "scope": {scope}}
	page := body(t, e.signIn(t, "alice@example.com", "/oauth/authorize?"+q.Encode()))
	for k, vs := range extra {
		q[k] = vs
	}
	res, _ = noRedirect(e.client).PostForm(e.srv.URL+"/oauth/authorize", q)
	loc, _ := url.Parse(res.Header.Get("Location"))
	res, _ = http.PostForm(e.srv.URL+"/oauth/token", url.Values{"grant_type": {"authorization_code"}, "code": {loc.Query().Get("code")},
		"client_id": {clientID}, "redirect_uri": {redirect}, "code_verifier": {verifier}})
	var tok map[string]any
	_ = json.Unmarshal([]byte(body(t, res)), &tok)
	if tok["access_token"] == nil {
		t.Fatalf("token: %v", tok)
	}
	return tok, clientID, page
}

func TestMCPScopes(t *testing.T) {
	e := newEnv(t, Config{AllowAnyAccount: true})
	tok, clientID, page := e.oauthFlow(t, "https://agent.example/cb", "decks:read deck:3 deck:4", url.Values{"decks": {"3"}})
	for _, want := range []string{"goes back to agent.example", `value="read" checked`, `value="3, 4"`, "given by the application itself"} {
		if !strings.Contains(page, want) {
			t.Errorf("consent page lacks %q:\n%s", want, page)
		}
	}
	if tok["scope"] != "decks:read deck:3" {
		t.Fatalf("granted scope: %v", tok["scope"])
	}
	info, err := e.a.TokenVerifier()(context.Background(), tok["access_token"].(string), nil)
	if err != nil {
		t.Fatal(err)
	}
	u := e.a.UserFromTokenInfo(info)
	if u.Scope == nil || !u.Scope.ReadOnly || !slices.Equal(u.Scope.Decks, []int{3}) || !slices.Equal(info.Scopes, []string{"decks:read", "deck:3"}) {
		t.Fatalf("scope: %+v %v", u.Scope, info.Scopes)
	}
	// The scope survives a refresh.
	res, _ := http.PostForm(e.srv.URL+"/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tok["refresh_token"].(string)}, "client_id": {clientID}})
	var again map[string]any
	_ = json.Unmarshal([]byte(body(t, res)), &again)
	if again["scope"] != "decks:read deck:3" {
		t.Fatalf("scope after refresh: %v", again)
	}

	// No scope asked, read only chosen on the consent page.
	tok, _, _ = e.oauthFlow(t, "https://agent.example/cb", "", url.Values{"access": {"read"}})
	if tok["scope"] != "decks:read" {
		t.Fatalf("read only: %v", tok["scope"])
	}
	// Nothing asked, nothing chosen: full access as in 1.0.
	tok, _, _ = e.oauthFlow(t, "https://agent.example/cb", "", nil)
	if tok["scope"] != "decks" {
		t.Fatalf("default: %v", tok["scope"])
	}
	info, _ = e.a.TokenVerifier()(context.Background(), tok["access_token"].(string), nil)
	if u := e.a.UserFromTokenInfo(info); u.Scope != nil {
		t.Fatalf("full access has a scope: %+v", u.Scope)
	}
}

func TestRefreshTokenReuseRevokesTheFamily(t *testing.T) {
	e := newEnv(t, Config{AllowAnyAccount: true})
	tok, clientID, _ := e.oauthFlow(t, "https://agent.example/cb", "", nil)
	refresh := func(rt string) (int, map[string]any) {
		res, _ := http.PostForm(e.srv.URL+"/oauth/token", url.Values{"grant_type": {"refresh_token"}, "refresh_token": {rt}, "client_id": {clientID}})
		var out map[string]any
		_ = json.Unmarshal([]byte(body(t, res)), &out)
		return res.StatusCode, out
	}
	old := tok["refresh_token"].(string)
	code, fresh := refresh(old)
	if code != http.StatusOK {
		t.Fatalf("refresh: %d %v", code, fresh)
	}
	// A thief replays the old refresh token: refused, and the whole family
	// (the client's new tokens included) is revoked.
	if code, _ := refresh(old); code != http.StatusBadRequest {
		t.Fatalf("reused refresh token: %d", code)
	}
	if _, err := e.a.TokenVerifier()(context.Background(), fresh["access_token"].(string), nil); err == nil {
		t.Fatal("access token of the family still valid after a reuse")
	}
	if code, _ := refresh(fresh["refresh_token"].(string)); code != http.StatusBadRequest {
		t.Fatalf("refresh token of the family still valid: %d", code)
	}
	// Used refresh tokens are not listed as sessions.
	ss, _ := e.a.Sessions("alice@example.com")
	for _, s := range ss {
		if s.Kind == KindRefresh || s.Kind == KindAccess {
			t.Fatalf("revoked family still listed: %+v", ss)
		}
	}
}

func TestMCPClientsAllowlist(t *testing.T) {
	e := newEnv(t, Config{AllowAnyAccount: true, MCPClients: []string{"agent.example", "vscode:"}})
	for u, want := range map[string]int{
		"https://agent.example/cb":        http.StatusCreated,
		"vscode://ext/cb":                 http.StatusCreated,
		"http://127.0.0.1:33418/callback": http.StatusBadRequest,
		"https://other.example/cb":        http.StatusBadRequest,
	} {
		res, _ := http.Post(e.srv.URL+"/oauth/register", "application/json", strings.NewReader(`{"redirect_uris":["`+u+`"]}`))
		if res.StatusCode != want {
			t.Errorf("register %s: %d", u, res.StatusCode)
		}
		_ = res.Body.Close()
	}
}

func TestCLIConsentShowsTheLoginCode(t *testing.T) {
	e := newEnv(t, Config{AllowAnyAccount: true})
	state := strings.Repeat("k", 24)
	page := body(t, e.signIn(t, "alice@example.com", "/auth/cli?port=45678&state="+state))
	code := LoginCode(state)
	if len(code) != 9 || code[4] != '-' || !strings.Contains(page, code) {
		t.Fatalf("code %q not on the page:\n%s", code, page)
	}
	if LoginCode(state+"x") == code {
		t.Fatal("the code does not depend on the state")
	}
}
