package auth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/oauthex"

	"github.com/mmornati/peitho/internal/access"
	"github.com/mmornati/peitho/internal/audit"
)

// authCode is a pending OAuth authorization code (kept in memory).
type authCode struct {
	Client, Redirect, Challenge, Resource string
	Email, Name, Scope                    string
	Expires                               time.Time
}

// MCPResource is the resource identifier of the MCP endpoint.
func (a *Auth) MCPResource() string { return a.base + "/mcp" }

// ResourceMetadataURL is advertised in the WWW-Authenticate header of /mcp.
func (a *Auth) ResourceMetadataURL() string {
	return a.base + "/.well-known/oauth-protected-resource/mcp"
}

func (a *Auth) oauthRoutes(m *http.ServeMux) {
	prm := auth.ProtectedResourceMetadataHandler(&oauthex.ProtectedResourceMetadata{
		Resource:               a.MCPResource(),
		AuthorizationServers:   []string{a.base},
		BearerMethodsSupported: []string{"header"},
		ResourceName:           "Peitho",
	})
	m.Handle("GET /.well-known/oauth-protected-resource/mcp", prm)
	m.Handle("GET /.well-known/oauth-protected-resource", prm)
	m.HandleFunc("GET /.well-known/oauth-authorization-server", a.serverMetadata)
	m.HandleFunc("POST /oauth/register", a.register)
	m.HandleFunc("GET /oauth/authorize", a.authorize)
	m.HandleFunc("POST /oauth/authorize", a.approve)
	m.HandleFunc("POST /oauth/token", a.token)
	m.HandleFunc("POST /oauth/revoke", a.revoke)
}

// revoke implements token revocation (RFC 7009) for every kind of token:
// a CLI token (peitho logout), or an OAuth access or refresh token, which
// also revokes the rest of its refresh family. Holding the token is the
// proof; the answer is 200 whether the token was known or not.
func (a *Auth) revoke(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_request", "bad form")
		return
	}
	raw := r.PostForm.Get("token")
	if t, err := a.tokens.lookup(raw, KindCLI, KindAccess, KindRefresh); err == nil {
		h := t.Hash
		err = a.tokens.revoke(func(x Token) bool { return x.Hash == h || (t.Family != "" && x.Family == t.Family) })
		if err != nil {
			oauthError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "try again")
			return
		}
		a.log.Info("token revoked", "email", t.Email, "kind", t.Kind)
		a.audit.Record(r.Context(), audit.Event{Action: audit.TokenRevoked, Actor: t.Email, Detail: t.Kind})
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
}

func (a *Auth) serverMetadata(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                a.base,
		"authorization_endpoint":                a.base + "/oauth/authorize",
		"token_endpoint":                        a.base + "/oauth/token",
		"registration_endpoint":                 a.base + "/oauth/register",
		"revocation_endpoint":                   a.base + "/oauth/revoke",
		"response_types_supported":              []string{"code"},
		"grant_types_supported":                 []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":      []string{"S256"},
		"token_endpoint_auth_methods_supported": []string{"none"},
		"scopes_supported":                      []string{ScopeDecks, ScopeRead, ScopeWrite},
	})
}

var schemeRe = regexp.MustCompile(`^[a-z][a-z0-9+.-]*$`)

// validRedirect accepts https URLs, http on the loopback interface (native
// apps, RFC 8252) and private-use schemes (vscode://...).
func validRedirect(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Fragment != "" || !schemeRe.MatchString(u.Scheme) {
		return false
	}
	switch u.Scheme {
	case "https":
		return u.Host != ""
	case "http":
		return isLoopback(u.Hostname())
	case "javascript", "data", "file", "vbscript", "blob":
		return false
	}
	return true
}

func isLoopback(host string) bool {
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

// redirectMatches compares a requested redirect URI with a registered one.
// The port of a loopback redirect may change between requests (RFC 8252).
func redirectMatches(registered, requested string) bool {
	if registered == requested {
		return true
	}
	r, err1 := url.Parse(registered)
	q, err2 := url.Parse(requested)
	if err1 != nil || err2 != nil || r.Scheme != "http" || q.Scheme != "http" || !isLoopback(r.Hostname()) {
		return false
	}
	return r.Hostname() == q.Hostname() && r.Path == q.Path && r.RawQuery == q.RawQuery
}

func (a *Auth) register(w http.ResponseWriter, r *http.Request) {
	var req struct {
		RedirectURIs []string `json:"redirect_uris"`
		ClientName   string   `json:"client_name"`
		AuthMethod   string   `json:"token_endpoint_auth_method"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "invalid JSON")
		return
	}
	if len(req.RedirectURIs) == 0 || len(req.RedirectURIs) > 10 {
		oauthError(w, http.StatusBadRequest, "invalid_redirect_uri", "one to ten redirect_uris are required")
		return
	}
	for _, u := range req.RedirectURIs {
		if !validRedirect(u) {
			oauthError(w, http.StatusBadRequest, "invalid_redirect_uri", "unsupported redirect uri: "+u)
			return
		}
		if !clientAllowed(a.cfg.MCPClients, u) {
			oauthError(w, http.StatusBadRequest, "invalid_redirect_uri", "this server does not accept this MCP client (see --mcp-clients): "+u)
			return
		}
	}
	if req.AuthMethod != "" && req.AuthMethod != "none" {
		oauthError(w, http.StatusBadRequest, "invalid_client_metadata", "only public clients (token_endpoint_auth_method none) are supported")
		return
	}
	c := Client{ID: "pcl_" + randomString(16), Name: truncate(req.ClientName, 100), RedirectURIs: req.RedirectURIs, CreatedAt: time.Now().UTC()}
	if err := a.tokens.addClient(c); err != nil {
		oauthError(w, http.StatusInternalServerError, "server_error", err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"client_id": c.ID, "client_name": c.Name, "redirect_uris": c.RedirectURIs,
		"token_endpoint_auth_method": "none", "grant_types": []string{"authorization_code", "refresh_token"},
		"response_types": []string{"code"}, "client_id_issued_at": c.CreatedAt.Unix(),
	})
}

// authRequest is a validated authorization request.
type authRequest struct {
	client                                      *Client
	redirect, state, challenge, resource, scope string
}

func (a *Auth) parseAuthRequest(v url.Values) (*authRequest, string) {
	c, err := a.tokens.client(v.Get("client_id"))
	if err != nil {
		return nil, "Unknown application. Try connecting it again."
	}
	req := &authRequest{client: c, redirect: v.Get("redirect_uri"), state: v.Get("state"),
		challenge: v.Get("code_challenge"), resource: v.Get("resource"), scope: v.Get("scope")}
	ok := false
	for _, u := range c.RedirectURIs {
		if redirectMatches(u, req.redirect) {
			ok = true
		}
	}
	if !ok {
		return nil, "This application asked to return to an address it did not register."
	}
	if !clientAllowed(a.cfg.MCPClients, req.redirect) {
		return nil, "This server does not accept this application. Ask your administrator."
	}
	if v.Get("response_type") != "code" || v.Get("code_challenge_method") != "S256" || len(req.challenge) < 43 {
		return nil, "This application must use the authorization code flow with PKCE (S256)."
	}
	if req.resource != "" && strings.TrimRight(req.resource, "/") != a.MCPResource() {
		return nil, "This application asked for access to another server."
	}
	return req, ""
}

func (a *Auth) authorize(w http.ResponseWriter, r *http.Request) {
	req, problem := a.parseAuthRequest(r.URL.Query())
	if problem != "" {
		a.page(w, http.StatusBadRequest, "Cannot connect this application", problem, "")
		return
	}
	u := access.FromContext(r.Context())
	if u == nil {
		http.Redirect(w, r, LoginURL(r.URL.RequestURI()), http.StatusFound) //nolint:gosec // G710: LoginURL is always a local path
		return
	}
	name := req.client.Name
	if name == "" {
		name = "An MCP application"
	}
	hidden := map[string]string{}
	for k, vs := range r.URL.Query() {
		if k != "access" && k != "decks" {
			hidden[k] = vs[0]
		}
	}
	requested := parseScope(req.scope)
	a.render(w, http.StatusOK, consent{
		Title:   "Connect " + name + " to Peitho?",
		Message: "This application will act as you on the decks you choose below: read them and their review comments and, unless you pick read only, reply to reviewers and publish new versions.",
		Facts: []string{
			"After you allow it, your browser goes back to " + redirectTarget(req.redirect) + ". Only continue if that is the application you are connecting.",
			"The name \"" + name + "\" was given by the application itself.",
		},
		User: u, Action: "/oauth/authorize", Hidden: hidden, Button: "Allow",
		Scope: true, ReadOnly: requested != nil && requested.ReadOnly, Decks: deckList(requested),
	})
}

func (a *Auth) approve(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	req, problem := a.parseAuthRequest(r.PostForm)
	if problem != "" {
		a.page(w, http.StatusBadRequest, "Cannot connect this application", problem, "")
		return
	}
	u := access.FromContext(r.Context())
	if u == nil || a.readSession(r) == nil {
		// Approval must come from a browser session, never from a bearer token.
		http.Error(w, "sign in first", http.StatusUnauthorized)
		return
	}
	granted := narrowScope(parseScope(req.scope), r.PostForm)
	code := randomString(32)
	a.mu.Lock()
	now := time.Now()
	for k, c := range a.codes {
		if now.After(c.Expires) {
			delete(a.codes, k)
		}
	}
	a.codes[code] = &authCode{Client: req.client.ID, Redirect: req.redirect, Challenge: req.challenge,
		Resource: req.resource, Email: u.Email, Name: u.Name, Scope: scopeString(granted), Expires: now.Add(codeTTL)}
	a.mu.Unlock()
	to, _ := url.Parse(req.redirect)
	q := to.Query()
	q.Set("code", code)
	if req.state != "" {
		q.Set("state", req.state)
	}
	q.Set("iss", a.base)
	to.RawQuery = q.Encode()
	a.log.Info("mcp client authorized", "email", u.Email, "client", req.client.ID)
	a.audit.Record(r.Context(), audit.Event{Action: audit.TokenIssued, Detail: "MCP client " + req.client.Name + " (" + req.client.ID + "), redirect " + req.redirect + ", scope " + scopeString(granted)})
	http.Redirect(w, r, to.String(), http.StatusFound) //nolint:gosec // G710: a redirect URI registered by the client and checked by parseAuthRequest
}

func (a *Auth) token(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	if err := r.ParseForm(); err != nil {
		oauthError(w, http.StatusBadRequest, "invalid_request", "bad form")
		return
	}
	f := r.PostForm
	switch f.Get("grant_type") {
	case "authorization_code":
		a.mu.Lock()
		c := a.codes[f.Get("code")]
		delete(a.codes, f.Get("code")) // single use
		a.mu.Unlock()
		if c == nil || time.Now().After(c.Expires) || c.Client != f.Get("client_id") || c.Redirect != f.Get("redirect_uri") {
			oauthError(w, http.StatusBadRequest, "invalid_grant", "invalid or expired code")
			return
		}
		sum := sha256.Sum256([]byte(f.Get("code_verifier")))
		if subtle.ConstantTimeCompare([]byte(base64.RawURLEncoding.EncodeToString(sum[:])), []byte(c.Challenge)) != 1 {
			oauthError(w, http.StatusBadRequest, "invalid_grant", "PKCE verification failed")
			return
		}
		a.issuePair(w, Token{Email: c.Email, Name: c.Name, Client: c.Client, Resource: c.Resource, Scope: c.Scope, Family: randomString(12)})
	case "refresh_token":
		t, err := a.tokens.lookup(f.Get("refresh_token"), KindRefresh)
		if err != nil {
			if used := a.tokens.used(f.Get("refresh_token")); used != nil {
				// A refresh token is used once. Seeing it again means a copy
				// leaked: end the whole family, the thief's tokens and the
				// client's (OAuth 2.1, refresh token reuse detection).
				a.revokeFamily(r, used, "refresh token reused")
			}
			oauthError(w, http.StatusBadRequest, "invalid_grant", "invalid or expired refresh token")
			return
		}
		if t.Client != f.Get("client_id") {
			oauthError(w, http.StatusBadRequest, "invalid_grant", "invalid or expired refresh token")
			return
		}
		if !a.allowed(t.Email) {
			_ = a.tokens.revoke(func(x Token) bool { return x.Family == t.Family })
			oauthError(w, http.StatusBadRequest, "invalid_grant", "this account is no longer allowed")
			return
		}
		// Rotation: the refresh token is marked as used, and kept until it
		// expires to catch its reuse.
		first, err := a.tokens.use(t.Hash)
		if err != nil {
			oauthError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "try again")
			return
		}
		if !first {
			a.revokeFamily(r, t, "refresh token reused")
			oauthError(w, http.StatusBadRequest, "invalid_grant", "invalid or expired refresh token")
			return
		}
		a.issuePair(w, Token{Email: t.Email, Name: t.Name, Client: t.Client, Resource: t.Resource, Scope: t.Scope, Family: t.Family})
	default:
		oauthError(w, http.StatusBadRequest, "unsupported_grant_type", "use authorization_code or refresh_token")
	}
}

// revokeFamily revokes every token of a refresh family.
func (a *Auth) revokeFamily(r *http.Request, t *Token, why string) {
	family := t.Family
	if family == "" {
		return
	}
	_ = a.tokens.revoke(func(x Token) bool { return x.Family == family })
	a.log.Warn("token family revoked", "email", t.Email, "client", t.Client, "reason", why)
	a.audit.Record(r.Context(), audit.Event{Action: audit.TokenRevoked, Actor: t.Email, Outcome: audit.OutcomeDenied, Detail: why + ": every token of MCP client " + t.Client + " revoked"})
}

func (a *Auth) issuePair(w http.ResponseWriter, base Token) {
	at := base
	at.Kind = KindAccess
	accessTok, err := a.tokens.issue(at, AccessTokenTTL)
	if err != nil {
		oauthError(w, http.StatusInternalServerError, "server_error", err.Error())
		return
	}
	rt := base
	rt.Kind = KindRefresh
	refresh, err := a.tokens.issue(rt, RefreshTokenTTL)
	if err != nil {
		oauthError(w, http.StatusInternalServerError, "server_error", err.Error())
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": accessTok, "token_type": "Bearer", "expires_in": int(AccessTokenTTL.Seconds()),
		"refresh_token": refresh, "scope": tokenScope(base),
	})
}

// TokenVerifier checks bearer tokens on the MCP endpoint: OAuth access
// tokens and CLI tokens (for clients configured with a static header).
func (a *Auth) TokenVerifier() auth.TokenVerifier {
	return func(_ context.Context, raw string, _ *http.Request) (*auth.TokenInfo, error) {
		t, err := a.tokens.lookup(raw, KindAccess, KindCLI)
		if err != nil || !a.allowed(t.Email) {
			return nil, auth.ErrInvalidToken
		}
		return &auth.TokenInfo{UserID: t.Email, Expiration: t.ExpiresAt, Scopes: strings.Fields(tokenScope(*t)),
			Extra: map[string]any{"name": t.Name, "scope": t.Scope}}, nil
	}
}

// UserFromTokenInfo turns MCP token info into a user.
func (a *Auth) UserFromTokenInfo(ti *auth.TokenInfo) *access.User {
	if ti == nil || ti.UserID == "" {
		return nil
	}
	name, _ := ti.Extra["name"].(string)
	u := a.user(ti.UserID, name)
	u.Via = "mcp"
	if sc, _ := ti.Extra["scope"].(string); sc != "" {
		u.Scope = parseScope(sc)
	}
	return u
}

// tokenScope is the scope of a token, "decks" for tokens issued before
// scopes existed and for CLI tokens.
func tokenScope(t Token) string {
	if t.Scope == "" {
		return ScopeDecks
	}
	return t.Scope
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func oauthError(w http.ResponseWriter, status int, code, desc string) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, status, map[string]string{"error": code, "error_description": desc})
}

func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}
