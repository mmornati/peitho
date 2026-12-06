package auth

import (
	"crypto/sha256"
	"encoding/base32"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/mmornati/peitho/internal/access"
	"github.com/mmornati/peitho/internal/audit"
)

// The CLI signs in like a native app: `peitho login` listens on a loopback
// port, opens /auth/cli?port=P&state=S in the browser, and receives a CLI
// token on http://127.0.0.1:P/callback once the person approves.

// LoginCode is the short code that peitho login prints and the consent
// page shows: both derive it from the state, so the person can check that
// the page they approve belongs to the command they just ran.
func LoginCode(state string) string {
	sum := sha256.Sum256([]byte("peitho login code\x00" + state))
	c := base32.StdEncoding.EncodeToString(sum[:5]) // 8 characters
	return c[:4] + "-" + c[4:]
}

func cliParams(v url.Values) (port int, state string, ok bool) {
	port, err := strconv.Atoi(v.Get("port"))
	state = v.Get("state")
	return port, state, err == nil && port >= 1024 && port <= 65535 && len(state) >= 16 && len(state) <= 128
}

func (a *Auth) cliConsent(w http.ResponseWriter, r *http.Request) {
	port, state, ok := cliParams(r.URL.Query())
	if !ok {
		a.page(w, http.StatusBadRequest, "Cannot connect the CLI", "Run peitho login again.", "")
		return
	}
	u := access.FromContext(r.Context())
	if u == nil {
		http.Redirect(w, r, LoginURL(r.URL.RequestURI()), http.StatusFound) //nolint:gosec // G710: LoginURL is always a local path
		return
	}
	a.render(w, http.StatusOK, consent{
		Title:   "Connect the Peitho CLI?",
		Message: "The peitho command on your computer will be able to publish and download your decks, as you. Only continue if you just ran peitho login.",
		Code:    LoginCode(state),
		User:    u, Action: "/auth/cli", Button: "Connect",
		Hidden: map[string]string{"port": strconv.Itoa(port), "state": state},
	})
}

func (a *Auth) cliApprove(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "bad form", http.StatusBadRequest)
		return
	}
	port, state, ok := cliParams(r.PostForm)
	u := access.FromContext(r.Context())
	if !ok || u == nil || a.readSession(r) == nil {
		http.Error(w, "sign in first", http.StatusUnauthorized)
		return
	}
	raw, err := a.tokens.issue(Token{Kind: KindCLI, Email: u.Email, Name: u.Name, Client: "peitho CLI"}, a.cfg.CLITokenTTL)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	a.log.Info("cli token issued", "email", u.Email)
	a.audit.Record(r.Context(), audit.Event{Action: audit.TokenIssued, Detail: "peitho CLI"})
	q := url.Values{"token": {raw}, "state": {state}}
	http.Redirect(w, r, fmt.Sprintf("http://127.0.0.1:%d/callback?%s", port, q.Encode()), http.StatusFound) //nolint:gosec // G710: always the loopback interface (RFC 8252)
}
