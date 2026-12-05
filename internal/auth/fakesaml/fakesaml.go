// Package fakesaml is a minimal SAML 2.0 identity provider for tests, built
// on crewjam/saml. It signs in whoever is named by the login_hint parameter
// (or a default user) without asking anything, and trusts any service
// provider whose metadata it can fetch from its entity ID. Never use it
// outside tests.
package fakesaml

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/xml"
	"errors"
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

// Provider is a fake SAML identity provider.
type Provider struct {
	DefaultUser string
	// Client fetches service provider metadata (default: http.DefaultClient).
	Client *http.Client

	idp saml.IdentityProvider
	mu  sync.Mutex
	sps map[string]*saml.EntityDescriptor
}

// New creates a provider served at base (http://127.0.0.1:8799).
func New(base, defaultUser string) (*Provider, error) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}
	now := time.Now()
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Peitho fake SAML IdP"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.Add(24 * time.Hour),
		KeyUsage: x509.KeyUsageDigitalSignature,
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, err
	}
	base = strings.TrimRight(base, "/")
	meta, err := url.Parse(base + "/metadata")
	if err != nil {
		return nil, err
	}
	sso, _ := url.Parse(base + "/sso")
	p := &Provider{DefaultUser: defaultUser, sps: map[string]*saml.EntityDescriptor{}}
	p.idp = saml.IdentityProvider{
		Key: key, Certificate: cert, MetadataURL: *meta, SSOURL: *sso,
		ServiceProviderProvider: p, SessionProvider: p,
	}
	return p, nil
}

// MetadataURL is where the provider serves its metadata.
func (p *Provider) MetadataURL() string { return p.idp.MetadataURL.String() }

// Metadata returns the provider's metadata document.
func (p *Provider) Metadata() ([]byte, error) {
	return xml.Marshal(p.idp.Metadata())
}

// Handler serves /metadata and /sso.
func (p *Provider) Handler() http.Handler { return p.idp.Handler() }

// GetServiceProvider fetches the metadata of a service provider from its
// entity ID, which Peitho sets to its metadata URL.
func (p *Provider) GetServiceProvider(_ *http.Request, id string) (*saml.EntityDescriptor, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if ed, ok := p.sps[id]; ok {
		return ed, nil
	}
	if !strings.HasPrefix(id, "http://") && !strings.HasPrefix(id, "https://") {
		return nil, os.ErrNotExist
	}
	client := p.Client
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Get(id) //nolint:gosec,noctx // tests only: the entity ID of the service provider
	if err != nil {
		return nil, err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return nil, os.ErrNotExist
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return nil, err
	}
	var ed saml.EntityDescriptor
	if err := xml.Unmarshal(b, &ed); err != nil {
		return nil, errors.Join(os.ErrNotExist, err)
	}
	p.sps[id] = &ed
	return &ed, nil
}

// GetSession signs in the login_hint user, or the default one.
func (p *Provider) GetSession(_ http.ResponseWriter, r *http.Request, _ *saml.IdpAuthnRequest) *saml.Session {
	email := r.URL.Query().Get("login_hint")
	if email == "" {
		email = p.DefaultUser
	}
	local, _, _ := strings.Cut(email, "@")
	given := strings.ToUpper(local[:1]) + local[1:]
	now := time.Now()
	return &saml.Session{
		ID: randomID(), CreateTime: now, ExpireTime: now.Add(time.Hour), Index: randomID(),
		NameID: email, NameIDFormat: string(saml.EmailAddressNameIDFormat),
		UserName: local, UserEmail: email, UserGivenName: given, UserSurname: "Example",
		UserCommonName: given + " Example",
	}
}

func randomID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return "id-" + hex.EncodeToString(b)
}
