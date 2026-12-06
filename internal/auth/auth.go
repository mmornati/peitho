// Package auth signs people in with an OpenID Connect provider (Google
// Workspace, Microsoft Entra ID, Okta, Keycloak...) or a SAML 2.0 identity
// provider (ADFS, Entra ID, Okta, Shibboleth...), keeps browser sessions,
// issues tokens for the peitho CLI and acts as the OAuth 2.1 authorization
// server of the MCP endpoint, so that Claude Code, VS Code or any MCP client
// signs in with the same SSO.
package auth

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"golang.org/x/oauth2"

	"github.com/mmornati/peitho/internal/access"
	"github.com/mmornati/peitho/internal/audit"
)

// Config configures sign-in.
type Config struct {
	// BaseURL is the public URL of the server (https://slides.example.com).
	BaseURL string
	// Issuer is the OIDC issuer URL (https://accounts.google.com).
	Issuer       string
	ClientID     string
	ClientSecret string
	// SAMLMetadata turns on SAML 2.0 sign-in instead of OIDC: the metadata
	// of the identity provider, as an http(s) URL or a file path.
	SAMLMetadata string
	// SAMLEntityID is the entity ID of this server (default: the URL of its
	// metadata, <BaseURL>/auth/saml/metadata).
	SAMLEntityID string
	// SAMLCert and SAMLKey are PEM files of the key pair of this server.
	// Empty: a key pair created on first use and kept in Blobs.
	SAMLCert, SAMLKey string
	// GitHubClientID and GitHubClientSecret turn on sign-in with GitHub (an
	// OAuth App): people sign in with their GitHub account, known by its
	// primary verified email. GitHub does not speak OpenID Connect, hence
	// its own mode. GitHub sign-in needs AllowedEmails or AllowedDomains.
	GitHubClientID, GitHubClientSecret string
	// GitHubURL and GitHubAPIURL default to github.com; set them for GitHub
	// Enterprise Server (https://github.example.com, .../api/v3) or tests.
	GitHubURL, GitHubAPIURL string
	// AllowedDomains restricts sign-in to these email domains (example.com).
	AllowedDomains []string
	// AllowedEmails lets these addresses in, whatever their domain.
	AllowedEmails []string
	// Admins manage every deck (ownership, emergency access, sessions of
	// people) without reading their content, unless AdminsReadAll.
	Admins []string
	// AdminsReadAll gives admins the owner role on every deck, as before 1.1.
	AdminsReadAll bool
	// SessionTTL is how long a browser session lasts (default 12 hours).
	SessionTTL time.Duration
	// CLITokenTTL is how long a token of peitho login lasts (default 30 days).
	CLITokenTTL time.Duration
	// Audit records sign-ins, tokens and administrator actions (nil: none).
	Audit *audit.Log
	// MCPClients, when not empty, limits the MCP clients that may connect
	// to those whose redirect URIs match: a host name (claude.ai, which
	// also matches its subdomains), a scheme ending with ":" (vscode:) or
	// "localhost" for native apps on the loopback interface.
	MCPClients []string
	// AllowAnyAccount lets any account of the identity provider sign in
	// when AllowedDomains and AllowedEmails are empty. Without it, a server
	// with no allowed list refuses to start: with a public provider such as
	// Google or GitHub, anybody could sign in.
	AllowAnyAccount bool
	// Blobs keeps the session key and the token store; the deck store
	// implements it, so instances sharing a database share sign-ins.
	Blobs BlobStore
	// SessionKey signs cookies. Empty: a random key kept in Blobs.
	SessionKey []byte
	// HTTPClient is used to talk to the provider (tests).
	HTTPClient *http.Client
	Log        *slog.Logger
}

// Token lifetimes.
const (
	DefaultSessionTTL  = 12 * time.Hour
	DefaultCLITokenTTL = 30 * 24 * time.Hour
	AccessTokenTTL     = time.Hour
	RefreshTokenTTL    = 30 * 24 * time.Hour
	codeTTL            = 5 * time.Minute
)

// Auth is the sign-in service.
type Auth struct {
	cfg      Config
	base     string
	secure   bool
	sign     signer
	oauth    oauth2.Config
	verifier *oidc.IDTokenVerifier
	saml     *samlSP
	github   *githubSP
	tokens   *tokenStore
	log      *slog.Logger
	audit    *audit.Log

	mu    sync.Mutex
	codes map[string]*authCode
}

//go:embed assets/consent.html.tmpl
var consentSrc string

var consentTmpl = template.Must(template.New("consent").Parse(consentSrc))

// New discovers the provider and prepares the service.
func New(ctx context.Context, cfg Config) (*Auth, error) {
	modes := 0
	for _, on := range []bool{cfg.Issuer != "", cfg.SAMLMetadata != "", cfg.GitHubClientID != ""} {
		if on {
			modes++
		}
	}
	github := cfg.GitHubClientID != ""
	switch {
	case modes > 1:
		return nil, errors.New("choose one sign-in: OIDC, SAML or GitHub")
	case github && cfg.GitHubClientSecret == "":
		return nil, errors.New("GitHub sign-in needs the client secret of the OAuth App")
	case github && (cfg.AllowAnyAccount || len(cfg.AllowedDomains) == 0 && len(cfg.AllowedEmails) == 0 && len(cfg.Admins) == 0):
		// Anyone has a GitHub account.
		return nil, errors.New("GitHub sign-in needs --allowed-emails or --allowed-domains: otherwise anyone with a GitHub account could sign in")
	case len(cfg.AllowedDomains) == 0 && len(cfg.AllowedEmails) == 0 && len(cfg.Admins) == 0 && !cfg.AllowAnyAccount:
		return nil, errors.New("sign-in needs --allowed-domains or --allowed-emails, otherwise any account of the identity provider could sign in (with Google, any Gmail account); pass --allow-any-account if that is what you want, for an internal provider")
	case cfg.SAMLMetadata == "" && !github && (cfg.Issuer == "" || cfg.ClientID == ""):
		return nil, errors.New("OIDC needs an issuer and a client id")
	case cfg.BaseURL == "":
		return nil, errors.New("sign-in needs the public URL of the server (--url)")
	case cfg.Blobs == nil:
		return nil, errors.New("auth: no blob store")
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	if cfg.SessionTTL <= 0 {
		cfg.SessionTTL = DefaultSessionTTL
	}
	if cfg.CLITokenTTL <= 0 {
		cfg.CLITokenTTL = DefaultCLITokenTTL
	}
	key, err := loadOrCreateKey(cfg.Blobs, cfg.SessionKey)
	if err != nil {
		return nil, err
	}
	base := strings.TrimRight(cfg.BaseURL, "/")
	a := &Auth{
		cfg: cfg, base: base, secure: strings.HasPrefix(base, "https://"), sign: signer{key},
		tokens: newTokenStore(cfg.Blobs), log: cfg.Log, audit: cfg.Audit, codes: map[string]*authCode{},
	}
	if cfg.SAMLMetadata != "" {
		if a.saml, err = newSAML(ctx, a); err != nil {
			return nil, err
		}
	} else if github {
		a.setupGitHub()
	} else if err := a.discoverOIDC(ctx); err != nil {
		return nil, err
	}
	if cfg.AllowAnyAccount {
		a.log.Warn("--allow-any-account: any account of the identity provider can sign in")
	}
	return a, nil
}

// discoverOIDC reads the configuration of the OpenID Connect provider.
func (a *Auth) discoverOIDC(ctx context.Context) error {
	cfg := a.cfg
	if cfg.HTTPClient != nil {
		ctx = oidc.ClientContext(ctx, cfg.HTTPClient)
	}
	// The provider may still be starting (docker compose): retry for a while.
	var provider *oidc.Provider
	var err error
	for delay := 500 * time.Millisecond; ; delay *= 2 {
		if provider, err = oidc.NewProvider(ctx, cfg.Issuer); err == nil {
			break
		}
		if delay > 8*time.Second {
			return fmt.Errorf("OIDC discovery for %s: %w", cfg.Issuer, err)
		}
		a.log.Warn("OIDC provider not reachable yet, retrying", "issuer", cfg.Issuer, "err", err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
	a.oauth = oauth2.Config{
		ClientID: cfg.ClientID, ClientSecret: cfg.ClientSecret, Endpoint: provider.Endpoint(),
		RedirectURL: a.base + "/auth/callback", Scopes: []string{oidc.ScopeOpenID, "email", "profile"},
	}
	a.verifier = provider.Verifier(&oidc.Config{ClientID: cfg.ClientID})
	return nil
}

// Routes registers the sign-in, CLI and OAuth endpoints.
func (a *Auth) Routes(m *http.ServeMux) {
	m.HandleFunc("GET /auth/login", a.login)
	if a.saml != nil {
		m.HandleFunc("GET /auth/saml/metadata", a.samlMetadata)
		m.HandleFunc("POST /auth/saml/acs", a.samlACS)
	} else {
		m.HandleFunc("GET /auth/callback", a.callback)
	}
	m.HandleFunc("POST /auth/logout", a.logout)
	m.HandleFunc("GET /auth/me", a.me)
	m.HandleFunc("GET /auth/cli", a.cliConsent)
	m.HandleFunc("POST /auth/cli", a.cliApprove)
	a.oauthRoutes(m)
}

// Middleware puts the signed-in user, if any, in the request context: from
// a bearer token (CLI, MCP clients) or from the session cookie (browsers).
func (a *Auth) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u := a.userFromRequest(r); u != nil {
			r = r.WithContext(access.WithUser(r.Context(), u))
		}
		next.ServeHTTP(w, r)
	})
}

// UserFromRequest returns the user that the session cookie or the bearer
// token of r stands for, if it is still valid.
func (a *Auth) UserFromRequest(r *http.Request) *access.User { return a.userFromRequest(r) }

func (a *Auth) userFromRequest(r *http.Request) *access.User {
	if h := r.Header.Get("Authorization"); h != "" {
		raw, ok := strings.CutPrefix(h, "Bearer ")
		if !ok {
			return nil
		}
		t, err := a.tokens.lookup(strings.TrimSpace(raw), KindCLI, KindAccess)
		if err != nil || !a.allowed(t.Email) {
			return nil
		}
		u := a.user(t.Email, t.Name)
		u.Via = "cli"
		if t.Kind == KindAccess {
			u.Via = "mcp"
		}
		return u
	}
	// Sessions and tokens outlive a change of --allowed-domains or
	// --allowed-emails: the account is checked again on every request.
	if s := a.readSession(r); s != nil && a.allowed(s.Email) {
		u := a.user(s.Email, s.Name)
		u.Via = "browser"
		return u
	}
	return nil
}

// User returns the user known by this email, with the admin flag set, or
// nil if the account may no longer use the server.
func (a *Auth) User(email string) *access.User {
	if !a.allowed(email) {
		return nil
	}
	return a.user(email, "")
}

func (a *Auth) user(email, name string) *access.User {
	email = access.NormalizeEmail(email)
	u := &access.User{Email: email, Name: name}
	for _, adm := range a.cfg.Admins {
		if access.NormalizeEmail(adm) == email {
			u.Admin = true
			u.AdminReadAll = a.cfg.AdminsReadAll
		}
	}
	return u
}

// Allowed tells whether an account may still use the server (it may have
// been removed from the allowed domains or emails since it signed in).
func (a *Auth) Allowed(email string) bool { return a.allowed(email) }

func (a *Auth) allowed(email string) bool {
	email = access.NormalizeEmail(email)
	if email == "" {
		return false
	}
	if a.cfg.AllowAnyAccount && len(a.cfg.AllowedDomains) == 0 && len(a.cfg.AllowedEmails) == 0 {
		return true
	}
	for _, e := range a.cfg.AllowedEmails {
		if access.NormalizeEmail(e) == email {
			return true
		}
	}
	for _, adm := range a.cfg.Admins {
		if access.NormalizeEmail(adm) == email {
			return true
		}
	}
	_, domain, _ := strings.Cut(email, "@")
	for _, d := range a.cfg.AllowedDomains {
		if strings.EqualFold(strings.TrimPrefix(strings.TrimSpace(d), "@"), domain) {
			return true
		}
	}
	return false
}

// LoginURL is where to send a browser that needs to sign in.
func LoginURL(next string) string {
	return "/auth/login?next=" + url.QueryEscape(safeNext(next))
}

func (a *Auth) login(w http.ResponseWriter, r *http.Request) {
	if a.saml != nil {
		a.samlLogin(w, r)
		return
	}
	p := pendingLogin{
		State: randomString(24), Nonce: randomString(24), Verifier: oauth2.GenerateVerifier(),
		Next: safeNext(r.URL.Query().Get("next")), Expires: time.Now().Add(loginTTL).Unix(),
	}
	v, err := a.sign.encode(p)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	a.setCookie(w, loginCookie, v, loginTTL)
	if a.github != nil {
		opts := []oauth2.AuthCodeOption{oauth2.S256ChallengeOption(p.Verifier), oauth2.SetAuthURLParam("allow_signup", "false")}
		if hint := r.URL.Query().Get("login_hint"); hint != "" {
			opts = append(opts, oauth2.SetAuthURLParam("login", hint)) // suggests an account
		}
		http.Redirect(w, r, a.oauth.AuthCodeURL(p.State, opts...), http.StatusFound) //nolint:gosec // G710: the configured GitHub
		return
	}
	opts := []oauth2.AuthCodeOption{oidc.Nonce(p.Nonce), oauth2.S256ChallengeOption(p.Verifier)}
	if hint := r.URL.Query().Get("login_hint"); hint != "" {
		opts = append(opts, oauth2.SetAuthURLParam("login_hint", hint))
	}
	if len(a.cfg.AllowedDomains) == 1 {
		// Google Workspace: only show accounts of this domain.
		opts = append(opts, oauth2.SetAuthURLParam("hd", a.cfg.AllowedDomains[0]))
	}
	http.Redirect(w, r, a.oauth.AuthCodeURL(p.State, opts...), http.StatusFound) //nolint:gosec // G710: the configured identity provider
}

func (a *Auth) callback(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie(loginCookie)
	var p pendingLogin
	if err != nil || a.sign.decode(c.Value, &p) != nil || time.Now().Unix() > p.Expires {
		a.page(w, http.StatusBadRequest, "Sign-in expired", "Please sign in again.", "/auth/login")
		return
	}
	a.clearCookie(w, loginCookie)
	q := r.URL.Query()
	if e := q.Get("error"); e != "" {
		a.page(w, http.StatusForbidden, "Sign-in failed", "The identity provider answered: "+e, "/auth/login")
		return
	}
	if q.Get("state") != p.State {
		a.page(w, http.StatusBadRequest, "Sign-in failed", "The sign-in request does not match. Please try again.", "/auth/login")
		return
	}
	ctx := r.Context()
	if a.cfg.HTTPClient != nil {
		ctx = oidc.ClientContext(ctx, a.cfg.HTTPClient)
	}
	tok, err := a.oauth.Exchange(ctx, q.Get("code"), oauth2.VerifierOption(p.Verifier))
	if err != nil {
		a.log.Warn("oidc code exchange failed", "err", err)
		a.page(w, http.StatusBadGateway, "Sign-in failed", "The identity provider refused the sign-in.", "/auth/login")
		return
	}
	if a.github != nil {
		id, err := a.github.identity(ctx, tok)
		if err != nil {
			a.log.Warn("github sign-in failed", "err", err)
			a.page(w, http.StatusForbidden, "Sign-in failed", err.Error(), "/auth/login")
			return
		}
		a.signIn(w, r, id, p.Next)
		return
	}
	rawID, _ := tok.Extra("id_token").(string)
	idt, err := a.verifier.Verify(ctx, rawID)
	if err != nil || idt.Nonce != p.Nonce {
		a.log.Warn("invalid id token", "err", err)
		a.page(w, http.StatusBadGateway, "Sign-in failed", "The identity token is not valid.", "/auth/login")
		return
	}
	var claims struct {
		Email    string `json:"email"`
		Verified *bool  `json:"email_verified"`
		Name     string `json:"name"`
	}
	if err := idt.Claims(&claims); err != nil || claims.Email == "" {
		a.page(w, http.StatusForbidden, "Sign-in failed", "The identity provider did not share an email address.", "/auth/login")
		return
	}
	if claims.Verified != nil && !*claims.Verified {
		a.audit.Record(r.Context(), audit.Event{Action: audit.SignIn, Outcome: audit.OutcomeDenied, Target: claims.Email, Detail: "email not verified"})
		a.page(w, http.StatusForbidden, "Sign-in refused", "This email address is not verified.", "")
		return
	}
	a.signIn(w, r, identity{Email: claims.Email, Name: claims.Name, Issuer: idt.Issuer, Subject: idt.Subject}, p.Next)
}

// signIn opens a browser session for an account the provider vouched for,
// if this server lets it in, and goes on to next.
func (a *Auth) signIn(w http.ResponseWriter, r *http.Request, id identity, next string) {
	email := access.NormalizeEmail(id.Email)
	deny := func(why, msg string) {
		a.audit.Record(r.Context(), audit.Event{Action: audit.SignIn, Outcome: audit.OutcomeDenied, Target: email, Detail: why})
		a.page(w, http.StatusForbidden, "Sign-in refused", msg, "")
	}
	if !a.allowed(email) {
		deny("not allowed", email+" is not allowed on this server. Ask its administrator.")
		return
	}
	if err := a.bindIdentity(email, id); err != nil {
		a.log.Warn("sign-in refused: email bound to another account", "email", email, "issuer", id.Issuer)
		deny("email bound to another account", email+" is already linked to another account of the identity provider. If the account really changed, ask the administrator of this server to unlink it (peitho admin unlink).")
		return
	}
	raw, err := a.tokens.issue(Token{Kind: KindSession, Email: email, Name: id.Name, Client: "browser"}, a.cfg.SessionTTL)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	v, err := a.sign.encode(session{ID: raw, Email: email, Name: id.Name, Expires: time.Now().Add(a.cfg.SessionTTL).Unix()})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	a.setCookie(w, sessionCookie, v, a.cfg.SessionTTL)
	a.log.Info("signed in", "email", email)
	a.audit.Record(r.Context(), audit.Event{Action: audit.SignIn, Actor: email, Via: "browser"})
	http.Redirect(w, r, safeNext(next), http.StatusFound) //nolint:gosec // G710: a local path from a signed cookie, checked by safeNext
}

// logout ends the browser session on the server too, so that a copy of the
// cookie is no longer accepted.
func (a *Auth) logout(w http.ResponseWriter, r *http.Request) {
	if s := a.readSession(r); s != nil {
		h := hashToken(s.ID)
		if err := a.tokens.revoke(func(t Token) bool { return t.Hash == h }); err != nil {
			a.log.Warn("session not revoked", "err", err)
		}
		a.audit.Record(r.Context(), audit.Event{Action: audit.SignOut, Actor: s.Email, Via: "browser"})
	}
	a.clearCookie(w, sessionCookie)
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

func (a *Auth) me(w http.ResponseWriter, r *http.Request) {
	u := access.FromContext(r.Context())
	if u == nil {
		http.Error(w, `{"error":"not signed in"}`, http.StatusUnauthorized)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprintf(w, `{"email":%q,"name":%q,"admin":%t}`, u.Email, u.Name, u.Admin)
}

// consent is the data of the consent and message page.
type consent struct {
	Title, Message string
	User           *access.User
	Action         string
	Hidden         map[string]string
	Button         string
	Link           string
	// Facts are shown as a list under the message.
	Facts []string
	// Code is a short code the person compares with the one their CLI shows.
	Code string
	// Scope shows the access choices of an MCP client.
	Scope    bool
	ReadOnly bool
	Decks    string
}

func (a *Auth) render(w http.ResponseWriter, status int, c consent) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	// The consent page must never be framed (clickjacking).
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
	w.WriteHeader(status)
	_ = consentTmpl.Execute(w, c)
}

func (a *Auth) page(w http.ResponseWriter, status int, title, msg, link string) {
	a.render(w, status, consent{Title: title, Message: msg, Link: link})
}

// IssueCLIToken creates a CLI token for a user (tests and administration).
func (a *Auth) IssueCLIToken(email, name string) (string, error) {
	raw, err := a.tokens.issue(Token{Kind: KindCLI, Email: access.NormalizeEmail(email), Name: name, Client: "peitho CLI"}, a.cfg.CLITokenTTL)
	return raw, err
}
