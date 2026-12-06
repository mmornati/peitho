package auth

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/crewjam/saml"
)

const (
	samlCookie      = "peitho_saml"
	samlKeyName     = "auth/saml-sp.pem"
	samlRefresh     = 24 * time.Hour
	maxMetadataSize = 4 << 20
	maxACSBody      = 1 << 20
)

// samlSP is the SAML service provider side of the server: it sends people
// to the identity provider and reads the assertion it posts back.
type samlSP struct {
	a      *Auth
	source string // URL or file of the IdP metadata

	mu     sync.Mutex
	sp     *saml.ServiceProvider
	loaded time.Time
	busy   bool
}

func newSAML(ctx context.Context, a *Auth) (*samlSP, error) {
	key, cert, err := samlKeyPair(a.cfg)
	if err != nil {
		return nil, err
	}
	s := &samlSP{a: a, source: a.cfg.SAMLMetadata}
	md, err := s.fetchWithRetry(ctx)
	if err != nil {
		return nil, err
	}
	metaURL, _ := url.Parse(a.base + "/auth/saml/metadata")
	acsURL, _ := url.Parse(a.base + "/auth/saml/acs")
	s.sp = &saml.ServiceProvider{
		EntityID: a.cfg.SAMLEntityID, Key: key, Certificate: cert,
		MetadataURL: *metaURL, AcsURL: *acsURL, IDPMetadata: md,
		AuthnNameIDFormat: saml.UnspecifiedNameIDFormat, MetadataValidDuration: 7 * 24 * time.Hour,
	}
	s.loaded = time.Now()
	return s, nil
}

// provider returns the service provider, and refreshes the IdP metadata in
// the background once a day when it comes from a URL (key rollover).
func (s *samlSP) provider() *saml.ServiceProvider {
	s.mu.Lock()
	defer s.mu.Unlock()
	if isURL(s.source) && !s.busy && time.Since(s.loaded) > samlRefresh {
		s.busy = true
		go s.refresh()
	}
	return s.sp
}

func (s *samlSP) refresh() {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	md, err := s.fetch(ctx)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.busy = false
	if err != nil {
		s.a.log.Warn("SAML metadata refresh failed, keeping the previous one", "err", err)
		s.loaded = time.Now().Add(-samlRefresh + time.Hour) // try again in an hour
		return
	}
	sp := *s.sp
	sp.IDPMetadata = md
	s.sp, s.loaded = &sp, time.Now()
}

func isURL(source string) bool {
	return strings.HasPrefix(source, "https://") || strings.HasPrefix(source, "http://")
}

// fetchWithRetry waits for the identity provider like OIDC discovery does,
// since it may still be starting (docker compose).
func (s *samlSP) fetchWithRetry(ctx context.Context) (*saml.EntityDescriptor, error) {
	for delay := 500 * time.Millisecond; ; delay *= 2 {
		md, err := s.fetch(ctx)
		if err == nil || !isURL(s.source) {
			return md, err
		}
		if delay > 8*time.Second {
			return nil, err
		}
		s.a.log.Warn("SAML identity provider not reachable yet, retrying", "metadata", s.source, "err", err)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}
	}
}

func (s *samlSP) fetch(ctx context.Context) (*saml.EntityDescriptor, error) {
	var data []byte
	if isURL(s.source) {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.source, nil)
		if err != nil {
			return nil, err
		}
		client := s.a.cfg.HTTPClient
		if client == nil {
			client = &http.Client{Timeout: 20 * time.Second}
		}
		res, err := client.Do(req) //nolint:gosec // G704: the metadata URL comes from the server configuration
		if err != nil {
			return nil, fmt.Errorf("SAML metadata %s: %w", s.source, err)
		}
		defer func() { _ = res.Body.Close() }()
		if res.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("SAML metadata %s: HTTP %d", s.source, res.StatusCode)
		}
		if data, err = io.ReadAll(io.LimitReader(res.Body, maxMetadataSize)); err != nil {
			return nil, err
		}
	} else {
		var err error
		if data, err = os.ReadFile(s.source); err != nil {
			return nil, fmt.Errorf("SAML metadata: %w", err)
		}
	}
	md, err := parseIDPMetadata(data)
	if err != nil {
		return nil, fmt.Errorf("SAML metadata %s: %w", s.source, err)
	}
	return md, nil
}

// parseIDPMetadata reads an EntityDescriptor, or the first identity provider
// of an EntitiesDescriptor (federation metadata).
func parseIDPMetadata(data []byte) (*saml.EntityDescriptor, error) {
	var ed saml.EntityDescriptor
	if err := xml.Unmarshal(data, &ed); err == nil {
		if len(ed.IDPSSODescriptors) == 0 {
			return nil, errors.New("no IDPSSODescriptor: is this the metadata of an identity provider?")
		}
		return &ed, nil
	}
	var all saml.EntitiesDescriptor
	if err := xml.Unmarshal(data, &all); err != nil {
		return nil, errors.New("not SAML metadata (EntityDescriptor or EntitiesDescriptor)")
	}
	if ed := firstIDP(&all); ed != nil {
		return ed, nil
	}
	return nil, errors.New("no identity provider in this metadata")
}

func firstIDP(all *saml.EntitiesDescriptor) *saml.EntityDescriptor {
	for i := range all.EntityDescriptors {
		if len(all.EntityDescriptors[i].IDPSSODescriptors) > 0 {
			return &all.EntityDescriptors[i]
		}
	}
	for i := range all.EntitiesDescriptors {
		if ed := firstIDP(&all.EntitiesDescriptors[i]); ed != nil {
			return ed
		}
	}
	return nil
}

// samlKeyPair loads the key pair given in the configuration, or the one kept
// in the blob store, created on first use like the session key.
func samlKeyPair(cfg Config) (*rsa.PrivateKey, *x509.Certificate, error) {
	if cfg.SAMLCert != "" || cfg.SAMLKey != "" {
		pair, err := tls.LoadX509KeyPair(cfg.SAMLCert, cfg.SAMLKey)
		if err != nil {
			return nil, nil, fmt.Errorf("SAML key pair: %w", err)
		}
		key, ok := pair.PrivateKey.(*rsa.PrivateKey)
		if !ok {
			return nil, nil, errors.New("SAML key pair: the key must be an RSA key")
		}
		return key, pair.Leaf, nil
	}
	var pemData []byte
	err := cfg.Blobs.UpdateBlob(samlKeyName, func(old []byte) ([]byte, error) {
		if len(old) > 0 {
			pemData = old
			return old, nil
		}
		fresh, err := newSAMLKeyPair(cfg.BaseURL)
		pemData = fresh
		return fresh, err
	})
	if err != nil {
		return nil, nil, err
	}
	var certDER, keyDER []byte
	for rest := pemData; ; {
		var b *pem.Block
		if b, rest = pem.Decode(rest); b == nil {
			break
		}
		switch b.Type {
		case "CERTIFICATE":
			certDER = b.Bytes
		case "PRIVATE KEY":
			keyDER = b.Bytes
		}
	}
	cert, err := x509.ParseCertificate(certDER)
	if err != nil {
		return nil, nil, fmt.Errorf("stored SAML certificate: %w", err)
	}
	k, err := x509.ParsePKCS8PrivateKey(keyDER)
	if err != nil {
		return nil, nil, fmt.Errorf("stored SAML key: %w", err)
	}
	key, ok := k.(*rsa.PrivateKey)
	if !ok {
		return nil, nil, errors.New("stored SAML key is not an RSA key")
	}
	return key, cert, nil
}

// newSAMLKeyPair creates an RSA key and a self-signed certificate valid for
// ten years, PEM-encoded. Identity providers only use it to check request
// signatures and to encrypt assertions, so a self-signed one is the norm.
func newSAMLKeyPair(base string) ([]byte, error) {
	key, err := rsa.GenerateKey(rand.Reader, 3072)
	if err != nil {
		return nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	if err != nil {
		return nil, err
	}
	host := base
	if u, err := url.Parse(base); err == nil && u.Hostname() != "" {
		host = u.Hostname()
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: serial, Subject: pkix.Name{CommonName: "Peitho " + host},
		NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(10, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	pkcs8, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	_ = pem.Encode(&out, &pem.Block{Type: "CERTIFICATE", Bytes: der})
	_ = pem.Encode(&out, &pem.Block{Type: "PRIVATE KEY", Bytes: pkcs8})
	return out.Bytes(), nil
}

// samlMetadata serves the metadata of this server, to register it with the
// identity provider.
func (a *Auth) samlMetadata(w http.ResponseWriter, _ *http.Request) {
	b, err := xml.MarshalIndent(a.saml.provider().Metadata(), "", "  ")
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/samlmetadata+xml")
	_, _ = w.Write([]byte(xml.Header))
	_, _ = w.Write(b)
}

// samlLogin sends the browser to the identity provider with an
// AuthnRequest (HTTP-Redirect binding). The request ID is kept in a signed
// cookie, so that only the answer to this browser's own request is accepted.
func (a *Auth) samlLogin(w http.ResponseWriter, r *http.Request) {
	sp := a.saml.provider()
	sso := sp.GetSSOBindingLocation(saml.HTTPRedirectBinding)
	if sso == "" {
		a.page(w, http.StatusBadGateway, "Sign-in unavailable", "The identity provider has no HTTP-Redirect sign-in endpoint.", "")
		return
	}
	req, err := sp.MakeAuthenticationRequest(sso, saml.HTTPRedirectBinding, saml.HTTPPostBinding)
	if err != nil {
		a.log.Warn("SAML authentication request", "err", err)
		a.page(w, http.StatusInternalServerError, "Sign-in unavailable", "The sign-in request could not be made.", "")
		return
	}
	p := pendingLogin{
		State: randomString(24), Nonce: req.ID,
		Next: safeNext(r.URL.Query().Get("next")), Expires: time.Now().Add(loginTTL).Unix(),
	}
	v, err := a.sign.encode(p)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	a.setSAMLCookie(w, v, loginTTL)
	u, err := req.Redirect(p.State, sp)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if hint := r.URL.Query().Get("login_hint"); hint != "" {
		// Not part of SAML, but several providers (Entra ID, Okta) read it.
		q := u.Query()
		q.Set("login_hint", hint)
		u.RawQuery = q.Encode()
	}
	http.Redirect(w, r, u.String(), http.StatusFound) //nolint:gosec // G710: the configured identity provider
}

// samlACS reads the assertion the identity provider posts back.
func (a *Auth) samlACS(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxACSBody)
	if err := r.ParseForm(); err != nil {
		a.page(w, http.StatusBadRequest, "Sign-in failed", "The answer of the identity provider could not be read.", "/auth/login")
		return
	}
	c, err := r.Cookie(samlCookie)
	var p pendingLogin
	if err != nil || a.sign.decode(c.Value, &p) != nil || time.Now().Unix() > p.Expires {
		a.page(w, http.StatusBadRequest, "Sign-in expired", "Please sign in again from Peitho.", "/auth/login")
		return
	}
	a.setSAMLCookie(w, "", -1)
	if r.PostForm.Get("RelayState") != p.State {
		a.page(w, http.StatusBadRequest, "Sign-in failed", "The sign-in request does not match. Please try again.", "/auth/login")
		return
	}
	assertion, err := a.saml.provider().ParseResponse(r, []string{p.Nonce})
	if err != nil {
		var ire *saml.InvalidResponseError
		if errors.As(err, &ire) {
			err = ire.PrivateErr
		}
		a.log.Warn("invalid SAML response", "err", err)
		a.page(w, http.StatusForbidden, "Sign-in failed", "The identity provider's answer is not valid.", "/auth/login")
		return
	}
	id := samlIdentity(assertion)
	if id.Email == "" {
		a.page(w, http.StatusForbidden, "Sign-in failed", "The identity provider did not share an email address. Ask its administrator to release the email attribute.", "")
		return
	}
	a.signIn(w, r, id, p.Next)
}

// setSAMLCookie keeps the pending request across the identity provider. The
// answer comes back as a cross-site POST, which only carries SameSite=None
// cookies, and those must be Secure: over plain http (local tests) the
// identity provider must be on the same site.
func (a *Auth) setSAMLCookie(w http.ResponseWriter, value string, ttl time.Duration) {
	same := http.SameSiteLaxMode
	if a.secure {
		same = http.SameSiteNoneMode
	}
	maxAge := int(ttl.Seconds())
	if ttl < 0 {
		maxAge = -1
	}
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // G124: Secure follows the public URL scheme
		Name: samlCookie, Value: value, Path: "/auth/saml/", HttpOnly: true, Secure: a.secure,
		SameSite: same, MaxAge: maxAge,
	})
}

// Attribute names that carry the email and the name, lower case, as Entra
// ID, ADFS, Okta, Google Workspace, Keycloak and Shibboleth send them.
var (
	samlEmailAttrs = []string{
		"email", "mail", "emailaddress", "user.email",
		"http://schemas.xmlsoap.org/ws/2005/05/identity/claims/emailaddress",
		"urn:oid:0.9.2342.19200300.100.1.3",
		"http://schemas.xmlsoap.org/ws/2005/05/identity/claims/upn",
		"http://schemas.xmlsoap.org/ws/2005/05/identity/claims/name",
	}
	samlNameAttrs = []string{
		"displayname", "name", "fullname", "cn",
		"http://schemas.microsoft.com/identity/claims/displayname",
		"urn:oid:2.16.840.1.113730.3.1.241", "urn:oid:2.5.4.3",
	}
	samlGivenAttrs = []string{"givenname", "firstname", "http://schemas.xmlsoap.org/ws/2005/05/identity/claims/givenname", "urn:oid:2.5.4.42"}
	samlSurAttrs   = []string{"sn", "surname", "lastname", "http://schemas.xmlsoap.org/ws/2005/05/identity/claims/surname", "urn:oid:2.5.4.4"}
)

// samlObjectIDAttrs carry an identifier of the account that never changes
// (Entra ID).
var samlObjectIDAttrs = []string{"http://schemas.microsoft.com/identity/claims/objectidentifier", "objectid", "oid"}

// samlIdentity finds the email and the display name in an assertion: from
// the usual attributes, else from a NameID that is an email address. The
// subject is the object id of the account, or a persistent NameID; it stays
// empty with transient NameIDs, which change at every sign-in.
func samlIdentity(as *saml.Assertion) identity {
	email, name := samlNames(as)
	id := identity{Email: email, Name: name}
	if as.Issuer.Value != "" {
		id.Issuer = as.Issuer.Value
	}
	for _, st := range as.AttributeStatements {
		for _, at := range st.Attributes {
			for _, k := range samlObjectIDAttrs {
				if strings.EqualFold(at.Name, k) && len(at.Values) > 0 && id.Subject == "" {
					id.Subject = "oid:" + strings.TrimSpace(at.Values[0].Value)
				}
			}
		}
	}
	if id.Subject == "" && as.Subject != nil && as.Subject.NameID != nil && as.Subject.NameID.Format == string(saml.PersistentNameIDFormat) {
		id.Subject = as.Subject.NameID.Value
	}
	return id
}

func samlNames(as *saml.Assertion) (email, name string) {
	vals := map[string]string{}
	for _, st := range as.AttributeStatements {
		for _, at := range st.Attributes {
			if len(at.Values) == 0 {
				continue
			}
			v := strings.TrimSpace(at.Values[0].Value)
			for _, k := range []string{at.Name, at.FriendlyName} {
				k = strings.ToLower(k)
				if _, seen := vals[k]; k != "" && v != "" && !seen {
					vals[k] = v
				}
			}
		}
	}
	pick := func(keys []string) string {
		for _, k := range keys {
			if v := vals[k]; v != "" {
				return v
			}
		}
		return ""
	}
	isEmail := func(s string) bool {
		local, domain, ok := strings.Cut(s, "@")
		return ok && local != "" && strings.Contains(domain, ".") && !strings.ContainsAny(s, " <>")
	}
	for _, k := range samlEmailAttrs {
		if v := vals[k]; isEmail(v) {
			email = v
			break
		}
	}
	if email == "" && as.Subject != nil && as.Subject.NameID != nil && isEmail(as.Subject.NameID.Value) {
		email = strings.TrimSpace(as.Subject.NameID.Value)
	}
	if name = pick(samlNameAttrs); name == "" || name == email {
		name = strings.TrimSpace(pick(samlGivenAttrs) + " " + pick(samlSurAttrs))
	}
	return email, name
}
