package cli

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/mmornati/peitho/internal/auth"
)

// Credentials are kept per server in <config dir>/peitho/credentials.json
// (0600). PEITHO_TOKEN overrides them, for CI.

func credentialsPath() (string, error) {
	dir := os.Getenv("PEITHO_CONFIG_DIR")
	if dir == "" {
		base, err := os.UserConfigDir()
		if err != nil {
			return "", err
		}
		dir = filepath.Join(base, "peitho")
	}
	return filepath.Join(dir, "credentials.json"), nil
}

func readCredentials() map[string]string {
	creds := map[string]string{}
	p, err := credentialsPath()
	if err != nil {
		return creds
	}
	if b, err := os.ReadFile(p); err == nil { //nolint:gosec // the user's own credentials file
		_ = json.Unmarshal(b, &creds)
	}
	return creds
}

func writeCredentials(creds map[string]string) error {
	p, err := credentialsPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(creds, "", "  ")
	return os.WriteFile(p, append(b, '\n'), 0o600)
}

// tokenFor returns the token to send to a server, if any.
func tokenFor(server string) string {
	if t := os.Getenv("PEITHO_TOKEN"); t != "" {
		return t
	}
	return readCredentials()[server]
}

// authorize adds the server's token to a request.
func authorize(req *http.Request, server string) {
	if t := tokenFor(server); t != "" {
		req.Header.Set("Authorization", "Bearer "+t)
	}
}

func needsLogin(base string) error {
	return fmt.Errorf("%s needs you to sign in: run peitho login --server %s", base, base)
}

func cmdLogin(args []string, stdout io.Writer) error {
	fs := newFlags("login")
	srvFlag := fs.String("server", "", "review server URL (default: $PEITHO_SERVER, or "+DefaultServer+")")
	noBrowser := fs.Bool("no-browser", false, "print the sign-in URL instead of opening a browser")
	timeout := fs.Duration("timeout", 5*time.Minute, "how long to wait for the browser")
	pos, err := parse(fs, args)
	if err != nil {
		return usageError(err.Error())
	}
	if len(pos) != 0 {
		return usageError("login takes no positional arguments")
	}
	base := serverURL(*srvFlag, readLink(".").Server)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer func() { _ = ln.Close() }()
	port := ln.Addr().(*net.TCPAddr).Port
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	state := base64.RawURLEncoding.EncodeToString(b)

	got := make(chan string, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /callback", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("state") != state || r.URL.Query().Get("token") == "" {
			http.Error(w, "unexpected sign-in answer, run peitho login again", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, `<!doctype html><meta charset="utf-8"><title>Peitho</title><body style="font:16px system-ui;padding:40px"><h1>Peitho CLI connected</h1><p>You can close this tab and go back to the terminal.</p>`)
		select {
		case got <- r.URL.Query().Get("token"):
		default:
		}
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close() }()

	u := base + "/auth/cli?" + url.Values{"port": {strconv.Itoa(port)}, "state": {state}}.Encode()
	fmt.Fprintf(stdout, "Sign in to %s in your browser:\n  %s\nThe page must show the code %s: do not approve a page that shows another one.\n", base, u, auth.LoginCode(state))
	if !*noBrowser {
		if err := openBrowser(u); err != nil {
			fmt.Fprintln(stdout, "(could not open a browser: open the URL above yourself)")
		}
	}
	var token string
	select {
	case token = <-got:
	case <-time.After(*timeout):
		return errors.New("timed out waiting for the browser sign-in")
	}
	creds := readCredentials()
	creds[base] = token
	if err := writeCredentials(creds); err != nil {
		return err
	}
	who, err := whoAmI(base, token)
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Signed in to %s as %s\n", base, who)
	return nil
}

func whoAmI(base, token string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/auth/me", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	var me struct{ Email string }
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&me) != nil {
		return "", fmt.Errorf("the server did not accept the new token (%s)", resp.Status)
	}
	return me.Email, nil
}

func cmdLogout(args []string, stdout io.Writer) error {
	fs := newFlags("logout")
	srvFlag := fs.String("server", "", "review server URL")
	if _, err := parse(fs, args); err != nil {
		return usageError(err.Error())
	}
	base := serverURL(*srvFlag, readLink(".").Server)
	creds := readCredentials()
	tok, ok := creds[base]
	if !ok {
		fmt.Fprintf(stdout, "Not signed in to %s\n", base)
		return nil
	}
	revoked := revokeToken(base, tok) == nil
	delete(creds, base)
	if err := writeCredentials(creds); err != nil {
		return err
	}
	if revoked {
		fmt.Fprintf(stdout, "Signed out of %s\n", base)
	} else {
		fmt.Fprintf(stdout, "Signed out of %s (the server could not be reached: the token stays valid there until it expires)\n", base)
	}
	return nil
}

// revokeToken asks the server to forget a token (RFC 7009).
func revokeToken(base, token string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/oauth/revoke", strings.NewReader(url.Values{"token": {token}}.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := http.DefaultClient.Do(req) //nolint:gosec // G704: the server the user signed in to
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("revoke: %s", resp.Status)
	}
	return nil
}

func openBrowser(u string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", u) //nolint:gosec // G204: fixed program, URL built by peitho
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", u) //nolint:gosec // G204: fixed program, URL built by peitho
	default:
		cmd = exec.Command("xdg-open", u) //nolint:gosec // G204: fixed program, URL built by peitho
	}
	return cmd.Start()
}
