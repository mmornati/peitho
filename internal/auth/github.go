package auth

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"golang.org/x/oauth2"
)

// githubSP signs people in with GitHub (an OAuth App). GitHub is an OAuth 2
// provider, not an OpenID Connect one: the identity comes from its REST API,
// and a person is known by the primary email address that GitHub verified.
type githubSP struct {
	api    string // https://api.github.com
	client *http.Client
}

func (a *Auth) setupGitHub() {
	web := strings.TrimRight(a.cfg.GitHubURL, "/")
	if web == "" {
		web = "https://github.com"
	}
	api := strings.TrimRight(a.cfg.GitHubAPIURL, "/")
	if api == "" {
		api = "https://api.github.com"
	}
	a.oauth = oauth2.Config{
		ClientID: a.cfg.GitHubClientID, ClientSecret: a.cfg.GitHubClientSecret,
		Endpoint: oauth2.Endpoint{
			AuthURL: web + "/login/oauth/authorize", TokenURL: web + "/login/oauth/access_token",
			AuthStyle: oauth2.AuthStyleInParams,
		},
		RedirectURL: a.base + "/auth/callback",
		// Read-only: the profile (name) and the email addresses.
		Scopes: []string{"read:user", "user:email"},
	}
	client := a.cfg.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	a.github = &githubSP{api: api, client: client}
}

// identity returns the primary verified email and the name of the account
// that granted tok.
func (g *githubSP) identity(ctx context.Context, tok *oauth2.Token) (identity, error) {
	var user struct {
		ID    int64  `json:"id"`
		Login string `json:"login"`
		Name  string `json:"name"`
	}
	if err := g.get(ctx, tok, "/user", &user); err != nil {
		return identity{}, err
	}
	var emails []struct {
		Email    string `json:"email"`
		Primary  bool   `json:"primary"`
		Verified bool   `json:"verified"`
	}
	if err := g.get(ctx, tok, "/user/emails", &emails); err != nil {
		return identity{}, err
	}
	for _, e := range emails {
		if e.Primary && e.Verified && e.Email != "" {
			name := user.Name
			if strings.TrimSpace(name) == "" {
				name = user.Login
			}
			id := identity{Email: e.Email, Name: name, Issuer: g.api}
			if user.ID != 0 {
				id.Subject = strconv.FormatInt(user.ID, 10)
			}
			return id, nil
		}
	}
	return identity{}, errors.New("your GitHub account has no verified primary email address: verify it in GitHub's settings, then sign in again")
}

func (g *githubSP) get(ctx context.Context, tok *oauth2.Token, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.api+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	tok.SetAuthHeader(req)
	res, err := g.client.Do(req) //nolint:gosec // G704: the configured GitHub API
	if err != nil {
		return fmt.Errorf("GitHub could not be reached: %w", err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("GitHub refused to share your profile (%s)", res.Status)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(out)
}
