package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"

	"github.com/mmornati/peitho/internal/access"
	"github.com/mmornati/peitho/internal/audit"
	"github.com/mmornati/peitho/internal/auth"
	"github.com/mmornati/peitho/internal/mcpserver"
	"github.com/mmornati/peitho/internal/notify"
	"github.com/mmornati/peitho/internal/publish"
	"github.com/mmornati/peitho/internal/render"
	"github.com/mmornati/peitho/internal/review"
	"github.com/mmornati/peitho/internal/server"
	"github.com/mmornati/peitho/internal/store"
)

// DefaultServer is used when no server is configured.
const DefaultServer = "http://127.0.0.1:8790"

// linkFile remembers which server and deck a local deck folder publishes to.
const linkFile = ".peitho.json"

type link struct {
	Server string `json:"server"`
	Deck   int    `json:"deck"`
}

func readLink(dir string) link {
	var l link
	b, err := os.ReadFile(filepath.Join(dir, linkFile)) //nolint:gosec // the deck folder's own link file
	if err == nil {
		_ = json.Unmarshal(b, &l)
	}
	return l
}

func writeLink(dir string, l link) error {
	b, _ := json.MarshalIndent(l, "", "  ")
	return os.WriteFile(filepath.Join(dir, linkFile), append(b, '\n'), 0o644) //nolint:gosec // not secret
}

func serverURL(flagValue, linked string) string {
	for _, v := range []string{flagValue, os.Getenv("PEITHO_SERVER"), linked, DefaultServer} {
		if v != "" {
			return strings.TrimRight(v, "/")
		}
	}
	return DefaultServer
}

func cmdServe(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("serve")
	addr := fs.String("addr", envOr("PEITHO_ADDR", "127.0.0.1:8790"), "listen address")
	data := fs.String("data", envOr("PEITHO_DATA", "peitho-data"), "data folder (ignored with a database)")
	database := fs.String("database", "", "PostgreSQL URL: keep decks, reviews and sign-ins in PostgreSQL instead of the data folder (prefer $PEITHO_DATABASE_URL)")
	public := fs.String("url", env("PEITHO_URL"), "public base URL used in links and sign-in redirects (default: http://<addr>)")
	issuer := fs.String("oidc-issuer", env("PEITHO_OIDC_ISSUER"), "OpenID Connect issuer: turns on sign-in (e.g. https://accounts.google.com)")
	clientID := fs.String("oidc-client-id", env("PEITHO_OIDC_CLIENT_ID"), "OIDC client id")
	clientSecret := fs.String("oidc-client-secret", "", "OIDC client secret (prefer $PEITHO_OIDC_CLIENT_SECRET)")
	samlMeta := fs.String("saml-metadata", env("PEITHO_SAML_METADATA"), "SAML 2.0 identity provider metadata (URL or file): turns on SAML sign-in instead of OIDC")
	ghID := fs.String("github-client-id", env("PEITHO_GITHUB_CLIENT_ID"), "client id of a GitHub OAuth App: turns on sign-in with GitHub (needs --allowed-emails or --allowed-domains)")
	ghSecret := fs.String("github-client-secret", "", "client secret of the GitHub OAuth App (prefer $PEITHO_GITHUB_CLIENT_SECRET)")
	ghURL := fs.String("github-url", env("PEITHO_GITHUB_URL"), "GitHub Enterprise Server URL (default https://github.com)")
	ghAPI := fs.String("github-api-url", env("PEITHO_GITHUB_API_URL"), "GitHub API URL (default https://api.github.com; GitHub Enterprise Server: <url>/api/v3)")
	samlEntity := fs.String("saml-entity-id", env("PEITHO_SAML_ENTITY_ID"), "SAML entity ID of this server (default: <url>/auth/saml/metadata)")
	samlCert := fs.String("saml-cert", env("PEITHO_SAML_CERT"), "PEM certificate of this server for SAML (default: a self-signed one kept with the data)")
	samlKey := fs.String("saml-key", env("PEITHO_SAML_KEY"), "PEM private key matching --saml-cert")
	domains := fs.String("allowed-domains", env("PEITHO_ALLOWED_DOMAINS"), "comma-separated email domains allowed to sign in")
	emails := fs.String("allowed-emails", env("PEITHO_ALLOWED_EMAILS"), "comma-separated emails allowed to sign in, whatever their domain")
	admins := fs.String("admins", env("PEITHO_ADMINS"), "comma-separated emails of administrators: they manage every deck and the sessions of people, without reading decks unless they open an emergency access")
	adminsReadAll := fs.Bool("admins-read-all", os.Getenv("PEITHO_ADMINS_READ_ALL") == "1", "let administrators read every deck without an emergency access (as before 1.1)")
	sessionTTL := fs.Duration("session-ttl", durationEnv("PEITHO_SESSION_TTL", auth.DefaultSessionTTL), "how long a browser session lasts")
	cliTTL := fs.Duration("cli-token-ttl", durationEnv("PEITHO_CLI_TOKEN_TTL", auth.DefaultCLITokenTTL), "how long a token of peitho login lasts")
	auditLog := fs.String("audit-log", env("PEITHO_AUDIT_LOG"), "audit log, one JSON line per event: a file, or - for standard output (default: in the server log)")
	trustedProxies := fs.String("trusted-proxies", env("PEITHO_TRUSTED_PROXIES"), "comma-separated addresses or CIDRs of reverse proxies whose X-Forwarded-For names the client (audit log, rate limits)")
	noRateLimit := fs.Bool("no-rate-limit", os.Getenv("PEITHO_NO_RATE_LIMIT") == "1", "turn the rate limits off (sign-in, OAuth, changes)")
	webhooks := fs.String("webhooks", "", "comma-separated webhook URLs (Slack, Google Chat or JSON) told about comments, replies and versions (prefer $PEITHO_WEBHOOKS)")
	smtpURL := fs.String("smtp", "", "SMTP server for email notifications: smtp://user@host:587 or smtps://user@host:465 (prefer $PEITHO_SMTP_URL; password in $PEITHO_SMTP_PASSWORD)")
	emailFrom := fs.String("email-from", env("PEITHO_EMAIL_FROM"), "sender of email notifications (\"Peitho <peitho@example.com>\")")
	emailDigest := fs.Duration("email-digest", durationEnv("PEITHO_EMAIL_DIGEST", 2*time.Minute), "how long events are gathered into one email per person")
	webhookContent := fs.String("webhook-content", env("PEITHO_WEBHOOK_CONTENT"), "what webhooks carry: full (titles, comment text, changes) or minimal (kind of event and link); default: minimal with sign-in, full without")
	deckNetwork := fs.Bool("deck-network", os.Getenv("PEITHO_DECK_NETWORK") == "1", "let decks load resources from other sites (remote images, web fonts, videos, API calls) in the review page; off, a deck reaches nothing outside its own file")
	unsignedHooks := fs.Bool("insecure-unsigned-webhooks", os.Getenv("PEITHO_INSECURE_UNSIGNED_WEBHOOKS") == "1", "with sign-in, accept JSON webhooks without $PEITHO_WEBHOOK_SECRET (unsigned payloads)")
	mcpClients := fs.String("mcp-clients", env("PEITHO_MCP_CLIENTS"), "comma-separated MCP clients allowed to connect, by redirect URI: host names (claude.ai), schemes (vscode:) or localhost; default: any")
	insecure := fs.Bool("insecure-no-auth", os.Getenv("PEITHO_INSECURE_NO_AUTH") == "1", "allow a non-loopback address without sign-in")
	anyAccount := fs.Bool("allow-any-account", os.Getenv("PEITHO_ALLOW_ANY_ACCOUNT") == "1", "let any account of the identity provider sign in when --allowed-domains and --allowed-emails are empty (internal providers only)")
	storedKey := fs.Bool("insecure-stored-session-key", os.Getenv("PEITHO_INSECURE_STORED_SESSION_KEY") == "1", "on a non-loopback address, accept a session key kept with the data instead of $PEITHO_SESSION_KEY")
	pos, err := parse(fs, args)
	if err != nil {
		return usageError(err.Error())
	}
	if len(pos) != 0 {
		return usageError("serve takes no positional arguments")
	}
	secrets, err := readSecrets("PEITHO_DATABASE_URL", "PEITHO_SESSION_KEY", "PEITHO_MASTER_KEY", "PEITHO_OIDC_CLIENT_SECRET", "PEITHO_GITHUB_CLIENT_SECRET",
		"PEITHO_SMTP_PASSWORD", "PEITHO_WEBHOOKS", "PEITHO_WEBHOOK_SECRET")
	if err != nil {
		return usageError(err.Error())
	}
	dsn := *database
	if dsn == "" {
		dsn = secrets["PEITHO_DATABASE_URL"]
	}
	var st *store.Store
	if dsn != "" {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		st, err = store.OpenPostgres(ctx, dsn)
		cancel()
	} else {
		st, err = store.Open(*data)
	}
	if err != nil {
		return err
	}
	defer func() { _ = st.Close() }()
	if mk := secrets["PEITHO_MASTER_KEY"]; mk != "" {
		if err := st.SetMasterKey([]byte(mk)); err != nil {
			return usageError("PEITHO_MASTER_KEY: " + err.Error())
		}
		n, err := st.EncryptExisting()
		if err != nil {
			return fmt.Errorf("encrypting the decks written before PEITHO_MASTER_KEY was set: %w", err)
		}
		if n > 0 {
			fmt.Fprintf(stdout, "Encrypted %d decks written before PEITHO_MASTER_KEY was set\n", n)
		}
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	base := *public
	if base == "" {
		base = "http://" + ln.Addr().String()
	}
	base = strings.TrimRight(base, "/")
	host, _, _ := net.SplitHostPort(ln.Addr().String())
	ip := net.ParseIP(host)
	exposed := ip == nil || !ip.IsLoopback()
	sso := *issuer != "" || *samlMeta != "" || *ghID != ""
	if exposed && !sso && !*insecure {
		_ = ln.Close()
		return usageError("refusing to listen on " + ln.Addr().String() + " without sign-in: set --oidc-issuer, --saml-metadata or --github-client-id (see docs/auth.md), or pass --insecure-no-auth")
	}
	if exposed && sso && secrets["PEITHO_SESSION_KEY"] == "" && !*storedKey {
		// Kept with the data, the key would let anyone holding a backup or a
		// database dump sign session cookies for any account.
		_ = ln.Close()
		return usageError("refusing to listen on " + ln.Addr().String() + " without $PEITHO_SESSION_KEY (or $PEITHO_SESSION_KEY_FILE): set a random secret of 32 bytes or more, e.g. openssl rand -base64 48 (see docs/auth.md), or pass --insecure-stored-session-key")
	}
	content := *webhookContent
	switch content {
	case "":
		content = notify.ContentFull
		if sso {
			content = notify.ContentMinimal
		}
	case notify.ContentFull, notify.ContentMinimal:
	default:
		_ = ln.Close()
		return usageError("--webhook-content must be full or minimal")
	}

	proxies, err := parsePrefixes(*trustedProxies)
	if err != nil {
		_ = ln.Close()
		return usageError("--trusted-proxies: " + err.Error())
	}
	logger := slog.New(slog.NewTextHandler(stderr, nil))
	auditOpts := audit.Options{Log: logger}
	switch *auditLog {
	case "":
	case "-":
		auditOpts.Out = stdout
	default:
		f, err := os.OpenFile(*auditLog, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			_ = ln.Close()
			return fmt.Errorf("audit log: %w", err)
		}
		defer func() { _ = f.Close() }()
		auditOpts.Out = f
	}
	var auditLogger *audit.Log
	if sso {
		auditOpts.Blobs = st
		auditLogger = audit.New(auditOpts)
	}
	svc := &review.Service{Store: st}
	hooks := *webhooks
	if hooks == "" {
		hooks = secrets["PEITHO_WEBHOOKS"]
	}
	if urls := splitList(hooks); len(urls) > 0 {
		wh, err := notify.NewWebhooks(notify.Options{BaseURL: base, URLs: urls, Secret: secrets["PEITHO_WEBHOOK_SECRET"], Content: content,
			RequireSignature: sso && !*unsignedHooks, Log: logger})
		if err != nil {
			_ = ln.Close()
			return usageError(err.Error())
		}
		defer wh.Close()
		svc.Notify = wh
	}
	smtpServer := *smtpURL
	if smtpServer == "" {
		smtpServer = os.Getenv("PEITHO_SMTP_URL")
	}
	var notifiers notify.Multi
	if svc.Notify != nil {
		notifiers = append(notifiers, svc.Notify)
	}
	if smtpServer != "" {
		if !sso {
			logger.Warn("email notifications need sign-in (--oidc-issuer, --saml-metadata or --github-client-id): nobody has an address without it")
		}
		from := *emailFrom
		if from == "" {
			from = "Peitho <peitho@" + hostOf(base) + ">"
		}
		em, err := notify.NewEmails(notify.EmailOptions{
			BaseURL: base, SMTP: smtpServer, Password: secrets["PEITHO_SMTP_PASSWORD"], From: from, Digest: *emailDigest, Log: logger,
		})
		if err != nil {
			_ = ln.Close()
			return usageError(err.Error())
		}
		defer em.Close()
		notifiers = append(notifiers, em)
	}
	switch len(notifiers) {
	case 0:
	case 1:
		svc.Notify = notifiers[0]
	default:
		svc.Notify = notifiers
	}
	var a *auth.Auth
	if sso {
		secret := *clientSecret
		if secret == "" {
			secret = secrets["PEITHO_OIDC_CLIENT_SECRET"]
		}
		ghSec := *ghSecret
		if ghSec == "" {
			ghSec = secrets["PEITHO_GITHUB_CLIENT_SECRET"]
		}
		a, err = auth.New(context.Background(), auth.Config{
			GitHubClientID: *ghID, GitHubClientSecret: ghSec, GitHubURL: *ghURL, GitHubAPIURL: *ghAPI,
			BaseURL: base, Issuer: *issuer, ClientID: *clientID, ClientSecret: secret,
			SAMLMetadata: *samlMeta, SAMLEntityID: *samlEntity, SAMLCert: *samlCert, SAMLKey: *samlKey,
			AllowedDomains: splitList(*domains), AllowedEmails: splitList(*emails), Admins: splitList(*admins), AllowAnyAccount: *anyAccount, MCPClients: splitList(*mcpClients),
			AdminsReadAll: *adminsReadAll, SessionTTL: *sessionTTL, CLITokenTTL: *cliTTL, Audit: auditLogger,
			Blobs: st, SessionKey: []byte(secrets["PEITHO_SESSION_KEY"]), Log: logger,
		})
		if err != nil {
			_ = ln.Close()
			return err
		}
	}
	var users func(*mcpauth.TokenInfo) *access.User
	if a != nil {
		users = a.UserFromTokenInfo
		// Emails go only to people who may still use the server.
		svc.Users = a.User
	}
	mcpSrv := mcpserver.New(svc, base, render.Version, users)
	mcpSrv.Audit = auditLogger
	srv := server.New(svc, logger, mcpSrv.Handler(exposed), a)
	srv.DeckNetwork = *deckNetwork
	srv.Audit = auditLogger
	srv.TrustedProxies = proxies
	srv.NoRateLimit = *noRateLimit
	// Request bodies get their own deadline in the server (live streams
	// stay open), hence no ReadTimeout here.
	httpSrv := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}

	fmt.Fprintf(stdout, "Peitho review server on %s\n", base)
	fmt.Fprintf(stdout, "  decks:      %s/\n", base)
	fmt.Fprintf(stdout, "  MCP server: %s/mcp\n", base)
	if len(splitList(hooks)) > 0 {
		fmt.Fprintf(stdout, "  webhooks:   %d\n", len(splitList(hooks)))
	}
	if smtpServer != "" {
		fmt.Fprintf(stdout, "  emails:     every %s, through %s\n", *emailDigest, redactDSN(smtpServer))
	}
	if dsn != "" {
		fmt.Fprintf(stdout, "  data:       PostgreSQL (%s)\n", redactDSN(dsn))
	} else {
		fmt.Fprintf(stdout, "  data:       %s\n", *data)
	}
	if a != nil {
		if *samlMeta != "" {
			fmt.Fprintf(stdout, "  sign-in:    SAML, %s (this server: %s/auth/saml/metadata)\n", *samlMeta, base)
		} else {
			fmt.Fprintf(stdout, "  sign-in:    %s\n", *issuer)
		}
	}
	fmt.Fprintf(stdout, "\nConnect Claude Code: claude mcp add --transport http peitho %s/mcp\n", base)
	if a != nil {
		fmt.Fprintf(stdout, "Connect the CLI:     peitho login --server %s\n", base)
	} else if exposed {
		fmt.Fprintln(stdout, "\nWARNING: listening on a non-loopback address without authentication.")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go srv.SweepExpired(ctx, 10*time.Minute) // decks whose expiry date passed
	errc := make(chan error, 1)
	go func() { errc <- httpSrv.Serve(ln) }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	srv.Close() // end the live streams first
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return httpSrv.Shutdown(shutdown)
}

type publishResponse struct {
	Deck struct {
		ID    int    `json:"id"`
		Title string `json:"title"`
	} `json:"deck"`
	Version  int      `json:"version"`
	Warnings []string `json:"warnings"`
	Error    string   `json:"error"`
}

func env(name string) string { return os.Getenv(name) }

// parsePrefixes reads a list of addresses and CIDRs.
func parsePrefixes(list string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, v := range splitList(list) {
		if p, err := netip.ParsePrefix(v); err == nil {
			out = append(out, p.Masked())
			continue
		}
		a, err := netip.ParseAddr(v)
		if err != nil {
			return nil, fmt.Errorf("%q is not an address or a CIDR", v)
		}
		out = append(out, netip.PrefixFrom(a.Unmap(), a.Unmap().BitLen()))
	}
	return out, nil
}

// readSecrets reads each secret from its variable, or from the file named by
// <variable>_FILE (Docker and Kubernetes secrets), without its final newline.
func readSecrets(names ...string) (map[string]string, error) {
	out := map[string]string{}
	for _, n := range names {
		v := os.Getenv(n)
		if f := os.Getenv(n + "_FILE"); v == "" && f != "" {
			b, err := os.ReadFile(f) //nolint:gosec // G304: a path chosen by the administrator
			if err != nil {
				return nil, fmt.Errorf("$%s_FILE: %w", n, err)
			}
			v = strings.TrimRight(string(b), "\r\n")
		}
		out[n] = v
	}
	return out, nil
}

func envOr(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

// cmdHealth checks a running server (used by the Docker HEALTHCHECK).
func cmdHealth(args []string, stdout io.Writer) error {
	fs := newFlags("health")
	addr := fs.String("addr", envOr("PEITHO_ADDR", "127.0.0.1:8790"), "address of the server")
	if _, err := parse(fs, args); err != nil {
		return usageError(err.Error())
	}
	host, port, err := net.SplitHostPort(*addr)
	if err != nil {
		return err
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	client := &http.Client{Timeout: 4 * time.Second}
	resp, err := client.Get("http://" + net.JoinHostPort(host, port) + "/healthz")
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("unhealthy: %s", resp.Status)
	}
	fmt.Fprintln(stdout, "ok")
	return nil
}

func splitList(s string) []string {
	var out []string
	for _, v := range strings.Split(s, ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

func cmdPublish(args []string, stdout io.Writer) error {
	fs := newFlags("publish")
	srvFlag := fs.String("server", "", "review server URL (default: $PEITHO_SERVER, the deck's .peitho.json, or "+DefaultServer+")")
	deckFlag := fs.Int("deck", 0, "deck id to publish a new version of (default: from .peitho.json, else a new deck)")
	newDeck := fs.Bool("new", false, "publish as a new deck even if the folder is linked to one")
	message := fs.String("m", "", "version message")
	author := fs.String("author", os.Getenv("USER"), "author name")
	pos, err := parse(fs, args)
	if err != nil {
		return usageError(err.Error())
	}
	if len(pos) == 0 {
		if _, statErr := os.Stat("slides.md"); statErr == nil {
			pos = []string{"slides.md"}
		}
	}
	if len(pos) != 1 {
		return usageError("publish needs exactly one deck file (default: ./slides.md)")
	}
	dir := filepath.Dir(pos[0])
	l := readLink(dir)
	base := serverURL(*srvFlag, l.Server)
	deckID := *deckFlag
	if deckID == 0 && !*newDeck && (l.Server == "" || strings.TrimRight(l.Server, "/") == base) {
		deckID = l.Deck
	}

	files, entry, err := publish.Collect(pos[0])
	if err != nil {
		return err
	}
	z, err := store.Zip(files)
	if err != nil {
		return err
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("source", "source.zip")
	if err != nil {
		return err
	}
	if _, err := fw.Write(z); err != nil {
		return err
	}
	_ = mw.WriteField("entry", entry)
	_ = mw.WriteField("author", *author)
	_ = mw.WriteField("message", *message)
	if err := mw.Close(); err != nil {
		return err
	}

	endpoint := base + "/api/decks"
	if deckID != 0 {
		endpoint += "/" + strconv.Itoa(deckID) + "/versions"
	}
	req, err := http.NewRequest(http.MethodPost, endpoint, &body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	authorize(req, base)
	client := &http.Client{Timeout: 2 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("cannot reach the review server at %s (start it with \"peitho serve\"): %w", base, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized {
		return needsLogin(base)
	}
	var out publishResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return fmt.Errorf("unexpected response from %s: %s", endpoint, resp.Status)
	}
	if resp.StatusCode != http.StatusCreated {
		if out.Error == "" {
			out.Error = resp.Status
		}
		return errors.New(out.Error)
	}
	if err := writeLink(dir, link{Server: base, Deck: out.Deck.ID}); err != nil {
		return err
	}
	for _, w := range out.Warnings {
		fmt.Fprintln(stdout, "warning:", w)
	}
	fmt.Fprintf(stdout, "published deck %d version %d: %s/d/%d\n", out.Deck.ID, out.Version, base, out.Deck.ID)
	return nil
}

func cmdPull(args []string, stdout io.Writer) error {
	fs := newFlags("pull")
	srvFlag := fs.String("server", "", "review server URL")
	out := fs.String("o", "", "output folder (default: deck-<id>)")
	pos, err := parse(fs, args)
	if err != nil {
		return usageError(err.Error())
	}
	if len(pos) != 1 {
		return usageError("pull needs a deck id")
	}
	id, err := strconv.Atoi(pos[0])
	if err != nil || id < 1 {
		return usageError("deck id must be a positive number")
	}
	base := serverURL(*srvFlag, "")
	dir := *out
	if dir == "" {
		dir = "deck-" + strconv.Itoa(id)
	}
	client := &http.Client{Timeout: 2 * time.Minute}
	req, err := http.NewRequest(http.MethodGet, fmt.Sprintf("%s/api/decks/%d/source", base, id), nil)
	if err != nil {
		return err
	}
	authorize(req, base)
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("cannot reach the review server at %s: %w", base, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized {
		return needsLogin(base)
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("deck %d: %s", id, resp.Status)
	}
	z, err := io.ReadAll(io.LimitReader(resp.Body, store.MaxSourceSize+1))
	if err != nil {
		return err
	}
	files, err := store.Unzip(z)
	if err != nil {
		return err
	}
	for name, data := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, data, 0o644); err != nil { //nolint:gosec // deck files
			return err
		}
	}
	if err := writeLink(dir, link{Server: base, Deck: id}); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "pulled deck %d into %s (%d files)\n", id, dir, len(files))
	return nil
}

// redactDSN keeps the host and database of a PostgreSQL URL, never the
// password.
func redactDSN(dsn string) string {
	u, err := url.Parse(dsn)
	if err != nil || u.Host == "" {
		return "connection string"
	}
	return u.Host + u.Path
}

// durationEnv reads a duration from the environment, or returns def.
func durationEnv(name string, def time.Duration) time.Duration {
	if d, err := time.ParseDuration(os.Getenv(name)); err == nil {
		return d
	}
	return def
}

// hostOf returns the host name of a URL, for a default sender address.
func hostOf(base string) string {
	if u, err := url.Parse(base); err == nil && u.Hostname() != "" && strings.Contains(u.Hostname(), ".") {
		return u.Hostname()
	}
	return "localhost.localdomain"
}
