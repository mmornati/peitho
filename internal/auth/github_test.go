package auth

import (
	"context"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/mmornati/peitho/internal/access"
	"github.com/mmornati/peitho/internal/auth/fakegithub"
)

func newGitHubEnv(t *testing.T, cfg Config) *env {
	t.Helper()
	gh := fakegithub.New("gh-id", "gh-secret", "alice@example.com")
	ghs := httptest.NewServer(gh.Handler())
	t.Cleanup(ghs.Close)
	mux := http.NewServeMux()
	var a *Auth
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { a.Middleware(mux).ServeHTTP(w, r) }))
	t.Cleanup(srv.Close)
	gh.RedirectURIs = []string{srv.URL + "/auth/callback"}
	cfg.BaseURL, cfg.Blobs = srv.URL, newBlobs(t)
	cfg.GitHubClientID, cfg.GitHubClientSecret, cfg.GitHubURL, cfg.GitHubAPIURL = "gh-id", "gh-secret", ghs.URL, ghs.URL
	var err error
	a, err = New(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	a.Routes(mux)
	mux.HandleFunc("GET /whoami", func(w http.ResponseWriter, r *http.Request) {
		if u := access.FromContext(r.Context()); u != nil {
			_, _ = io.WriteString(w, u.Email+"|"+u.Name)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
	})
	jar, _ := cookiejar.New(nil)
	return &env{a: a, srv: srv, idp: ghs, client: &http.Client{Jar: jar}}
}

func TestGitHubSignIn(t *testing.T) {
	e := newGitHubEnv(t, Config{AllowedEmails: []string{"alice@example.com", "unverified@example.com"}})
	res := e.signIn(t, "alice@example.com", "/whoami")
	if got := body(t, res); res.StatusCode != 200 || got != "alice@example.com|Alice Octo" {
		t.Fatalf("sign-in: %d %q", res.StatusCode, got)
	}
	// The address must be the primary one, verified by GitHub.
	e = newGitHubEnv(t, Config{AllowedEmails: []string{"unverified@example.com"}})
	res = e.signIn(t, "unverified@example.com", "/whoami")
	if got := body(t, res); res.StatusCode != http.StatusForbidden || !strings.Contains(got, "verified primary email") {
		t.Fatalf("unverified: %d %q", res.StatusCode, got)
	}
	// Anyone has a GitHub account: only the allowed ones get in.
	e = newGitHubEnv(t, Config{AllowedDomains: []string{"example.com"}})
	res = e.signIn(t, "mallory@other.org", "/whoami")
	if got := body(t, res); res.StatusCode != http.StatusForbidden || !strings.Contains(got, "not allowed") {
		t.Fatalf("outsider: %d %q", res.StatusCode, got)
	}
}

func TestGitHubCallbackChecksState(t *testing.T) {
	e := newGitHubEnv(t, Config{AllowedEmails: []string{"alice@example.com"}})
	// Start a sign-in but do not follow the redirect: then come back with
	// another state, as a forged link would.
	noFollow := &http.Client{Jar: e.client.Jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := noFollow.Get(e.srv.URL + "/auth/login?next=/whoami")
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	res, err = noFollow.Get(e.srv.URL + "/auth/callback?code=x&state=" + url.QueryEscape("forged"))
	if err != nil {
		t.Fatal(err)
	}
	if got := body(t, res); res.StatusCode != http.StatusBadRequest {
		t.Fatalf("forged state: %d %q", res.StatusCode, got)
	}
}

func TestGitHubConfig(t *testing.T) {
	blobs := newBlobs(t)
	for _, c := range []struct {
		cfg  Config
		want string
	}{
		{Config{GitHubClientID: "x", GitHubClientSecret: "y"}, "needs --allowed-emails"},
		{Config{GitHubClientID: "x", AllowedEmails: []string{"a@b.c"}}, "client secret"},
		{Config{GitHubClientID: "x", GitHubClientSecret: "y", Issuer: "https://idp", ClientID: "c", AllowedEmails: []string{"a@b.c"}}, "choose one sign-in"},
	} {
		c.cfg.BaseURL, c.cfg.Blobs = "https://peitho.test", blobs
		if _, err := New(context.Background(), c.cfg); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: %v, want %q", c.cfg, err, c.want)
		}
	}
}
