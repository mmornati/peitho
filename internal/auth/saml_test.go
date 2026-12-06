package auth

import (
	"context"
	"encoding/base64"
	"encoding/xml"
	"html"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/crewjam/saml"

	"github.com/mmornati/peitho/internal/access"
	"github.com/mmornati/peitho/internal/auth/fakesaml"
)

type samlEnv struct {
	a       *Auth
	srv     *httptest.Server
	idp     *fakesaml.Provider
	browser *http.Client
	blobs   BlobStore
}

func newSAMLEnv(t *testing.T, cfg Config) *samlEnv {
	t.Helper()
	idpSrv := httptest.NewUnstartedServer(nil)
	idp, err := fakesaml.New("http://"+idpSrv.Listener.Addr().String(), "alice@example.com")
	if err != nil {
		t.Fatal(err)
	}
	idpSrv.Config.Handler = idp.Handler()
	idpSrv.Start()
	t.Cleanup(idpSrv.Close)

	mux := http.NewServeMux()
	var a *Auth
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { a.Middleware(mux).ServeHTTP(w, r) }))
	t.Cleanup(srv.Close)
	if cfg.Blobs == nil {
		cfg.Blobs = newBlobs(t)
	}
	cfg.BaseURL, cfg.SAMLMetadata = srv.URL, idp.MetadataURL()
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
	browser := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return &samlEnv{a: a, srv: srv, idp: idp, browser: browser, blobs: cfg.Blobs}
}

var formField = regexp.MustCompile(`name="(SAMLResponse|RelayState)" value="([^"]*)"`)

// toIDP starts a sign-in and returns the form the identity provider posts
// back to the server.
func (e *samlEnv) toIDP(t *testing.T, email, next string) (acs string, form url.Values) {
	t.Helper()
	res, err := e.browser.Get(e.srv.URL + "/auth/login?login_hint=" + url.QueryEscape(email) + "&next=" + url.QueryEscape(next))
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
	if res.StatusCode != http.StatusFound {
		t.Fatalf("login: %d", res.StatusCode)
	}
	res, err = e.browser.Get(res.Header.Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	page := body(t, res)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("IdP: %d %s", res.StatusCode, page)
	}
	form = url.Values{}
	for _, m := range formField.FindAllStringSubmatch(page, -1) {
		form.Set(m[1], html.UnescapeString(m[2]))
	}
	action := regexp.MustCompile(`action="([^"]*)"`).FindStringSubmatch(page)
	if action == nil || form.Get("SAMLResponse") == "" {
		t.Fatalf("no SAML form in %s", page)
	}
	return html.UnescapeString(action[1]), form
}

func (e *samlEnv) post(t *testing.T, acs string, form url.Values) *http.Response {
	t.Helper()
	res, err := e.browser.PostForm(acs, form)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func (e *samlEnv) whoami(t *testing.T) string {
	t.Helper()
	res, err := e.browser.Get(e.srv.URL + "/whoami")
	if err != nil {
		t.Fatal(err)
	}
	return body(t, res)
}

func TestSAMLSignIn(t *testing.T) {
	e := newSAMLEnv(t, Config{AllowedDomains: []string{"example.com"}})
	acs, form := e.toIDP(t, "bob@example.com", "/whoami")
	if acs != e.srv.URL+"/auth/saml/acs" {
		t.Fatalf("ACS = %s", acs)
	}
	res := e.post(t, acs, form)
	_ = res.Body.Close()
	if res.StatusCode != http.StatusFound || res.Header.Get("Location") != "/whoami" {
		t.Fatalf("ACS answered %d → %s", res.StatusCode, res.Header.Get("Location"))
	}
	if got := e.whoami(t); got != "bob@example.com|Bob Example" {
		t.Fatalf("whoami = %q", got)
	}
	// The same answer cannot be used twice: the pending request is gone.
	res = e.post(t, acs, form)
	if b := body(t, res); res.StatusCode != http.StatusBadRequest || !strings.Contains(b, "Sign-in expired") {
		t.Fatalf("replay: %d %s", res.StatusCode, b)
	}
}

func TestSAMLRefusesOtherDomains(t *testing.T) {
	e := newSAMLEnv(t, Config{AllowedDomains: []string{"example.com"}})
	acs, form := e.toIDP(t, "mallory@other.org", "/")
	res := e.post(t, acs, form)
	if b := body(t, res); res.StatusCode != http.StatusForbidden || !strings.Contains(b, "not allowed") {
		t.Fatalf("got %d %s", res.StatusCode, b)
	}
	if got := e.whoami(t); got != "" {
		t.Fatalf("signed in as %q", got)
	}
}

func TestSAMLBindsTheAnswerToTheBrowser(t *testing.T) {
	e := newSAMLEnv(t, Config{AllowAnyAccount: true})
	acs, form := e.toIDP(t, "alice@example.com", "/")

	// Another browser, with its own pending request, cannot use it.
	other := newSAMLEnv(t, Config{Blobs: e.blobs, AllowAnyAccount: true})
	_, _ = other.toIDP(t, "eve@example.com", "/")
	stolen := url.Values{"SAMLResponse": form["SAMLResponse"], "RelayState": form["RelayState"]}
	jar := e.browser.Jar
	e.browser.Jar = other.browser.Jar
	res := e.post(t, acs, stolen)
	e.browser.Jar = jar
	if b := body(t, res); res.StatusCode == http.StatusFound {
		t.Fatalf("a response for another browser was accepted: %s", b)
	}

	// A RelayState that does not match is refused.
	bad := url.Values{"SAMLResponse": form["SAMLResponse"], "RelayState": {"forged"}}
	res = e.post(t, acs, bad)
	if b := body(t, res); res.StatusCode != http.StatusBadRequest || !strings.Contains(b, "does not match") {
		t.Fatalf("forged RelayState: %d %s", res.StatusCode, b)
	}
}

func TestSAMLRefusesTamperedAssertions(t *testing.T) {
	e := newSAMLEnv(t, Config{AllowAnyAccount: true})
	acs, form := e.toIDP(t, "alice@example.com", "/")
	raw, err := base64Decode(form.Get("SAMLResponse"))
	if err != nil {
		t.Fatal(err)
	}
	// The assertion is encrypted for the server; change the signed
	// envelope instead, one second later.
	re := regexp.MustCompile(`IssueInstant="([^"]+)"`)
	m := re.FindStringSubmatch(string(raw))
	when, err := time.Parse(time.RFC3339Nano, m[1])
	if err != nil {
		t.Fatal(err)
	}
	later := `IssueInstant="` + when.Add(time.Second).UTC().Format("2006-01-02T15:04:05.000Z") + `"`
	tampered := strings.Replace(string(raw), m[0], later, 1)
	if tampered == string(raw) {
		t.Fatal("nothing tampered")
	}
	form.Set("SAMLResponse", base64Encode([]byte(tampered)))
	res := e.post(t, acs, form)
	if b := body(t, res); res.StatusCode != http.StatusForbidden || !strings.Contains(b, "not valid") {
		t.Fatalf("tampered: %d %s", res.StatusCode, b)
	}
}

func TestSAMLMetadataAndKeyPair(t *testing.T) {
	e := newSAMLEnv(t, Config{AllowAnyAccount: true})
	res, err := http.Get(e.srv.URL + "/auth/saml/metadata")
	if err != nil {
		t.Fatal(err)
	}
	b := body(t, res)
	var md saml.EntityDescriptor
	if err := xml.Unmarshal([]byte(b), &md); err != nil {
		t.Fatal(err)
	}
	if md.EntityID != e.srv.URL+"/auth/saml/metadata" || len(md.SPSSODescriptors) != 1 ||
		md.SPSSODescriptors[0].AssertionConsumerServices[0].Location != e.srv.URL+"/auth/saml/acs" {
		t.Fatalf("metadata: %s", b)
	}
	// The key pair is kept: a second instance on the same store shares it.
	other := newSAMLEnv(t, Config{Blobs: e.blobs, AllowAnyAccount: true})
	if !e.a.saml.sp.Certificate.Equal(other.a.saml.sp.Certificate) {
		t.Fatal("the SAML certificate changed between instances")
	}
	// The OIDC callback does not exist in SAML mode.
	res, _ = http.Get(e.srv.URL + "/auth/callback")
	_ = res.Body.Close()
	if res.StatusCode != http.StatusNotFound && res.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("/auth/callback: %d", res.StatusCode)
	}
}

func TestSAMLConfig(t *testing.T) {
	ctx := context.Background()
	if _, err := New(ctx, Config{BaseURL: "http://x", Issuer: "http://i", ClientID: "c", SAMLMetadata: "m.xml", Blobs: newBlobs(t)}); err == nil {
		t.Fatal("OIDC and SAML together were accepted")
	}
	if _, err := New(ctx, Config{BaseURL: "http://x", SAMLMetadata: filepath.Join(t.TempDir(), "none.xml"), Blobs: newBlobs(t)}); err == nil {
		t.Fatal("a missing metadata file was accepted")
	}
	// Metadata from a file, wrapped in an EntitiesDescriptor (federations).
	idp, err := fakesaml.New("http://idp.test", "alice@example.com")
	if err != nil {
		t.Fatal(err)
	}
	one, err := idp.Metadata()
	if err != nil {
		t.Fatal(err)
	}
	inner := regexp.MustCompile(`^<\?xml[^>]*\?>`).ReplaceAll(one, nil)
	wrapped := `<EntitiesDescriptor xmlns="urn:oasis:names:tc:SAML:2.0:metadata"><EntityDescriptor xmlns="urn:oasis:names:tc:SAML:2.0:metadata" entityID="http://sp.test"><SPSSODescriptor protocolSupportEnumeration="urn:oasis:names:tc:SAML:2.0:protocol"></SPSSODescriptor></EntityDescriptor>` + string(inner) + `</EntitiesDescriptor>`
	file := filepath.Join(t.TempDir(), "idp.xml")
	if err := os.WriteFile(file, []byte(wrapped), 0o600); err != nil {
		t.Fatal(err)
	}
	a, err := New(ctx, Config{BaseURL: "https://slides.example.com", SAMLMetadata: file, Blobs: newBlobs(t), AllowAnyAccount: true})
	if err != nil {
		t.Fatal(err)
	}
	if got := a.saml.sp.GetSSOBindingLocation(saml.HTTPRedirectBinding); got != "http://idp.test/sso" {
		t.Fatalf("SSO location = %q", got)
	}
	if _, err := parseIDPMetadata([]byte(`<EntityDescriptor xmlns="urn:oasis:names:tc:SAML:2.0:metadata" entityID="x"/>`)); err == nil {
		t.Fatal("metadata without an IdP was accepted")
	}
	if _, err := parseIDPMetadata([]byte(`<html/>`)); err == nil {
		t.Fatal("HTML was accepted as metadata")
	}
}

func TestSAMLCookieOverHTTPS(t *testing.T) {
	a := &Auth{secure: true}
	rec := httptest.NewRecorder()
	a.setSAMLCookie(rec, "v", loginTTL)
	c := rec.Result().Cookies()[0]
	if c.SameSite != http.SameSiteNoneMode || !c.Secure || !c.HttpOnly || c.Path != "/auth/saml/" {
		t.Fatalf("cookie %+v", c)
	}
}

func TestSAMLIdentity(t *testing.T) {
	attr := func(name, friendly, value string) saml.Attribute {
		return saml.Attribute{Name: name, FriendlyName: friendly, Values: []saml.AttributeValue{{Value: value}}}
	}
	withAttrs := func(nameID string, attrs ...saml.Attribute) *saml.Assertion {
		as := &saml.Assertion{AttributeStatements: []saml.AttributeStatement{{Attributes: attrs}}}
		if nameID != "" {
			as.Subject = &saml.Subject{NameID: &saml.NameID{Value: nameID}}
		}
		return as
	}
	for _, c := range []struct {
		name        string
		as          *saml.Assertion
		email, user string
	}{
		{"entra", withAttrs("opaque-id",
			attr("http://schemas.xmlsoap.org/ws/2005/05/identity/claims/emailaddress", "", "Ada@Example.com"),
			attr("http://schemas.microsoft.com/identity/claims/displayname", "", "Ada Lovelace")), "Ada@Example.com", "Ada Lovelace"},
		{"oid", withAttrs("",
			attr("urn:oid:0.9.2342.19200300.100.1.3", "mail", "grace@example.com"),
			attr("urn:oid:2.5.4.42", "givenName", "Grace"), attr("urn:oid:2.5.4.4", "sn", "Hopper")), "grace@example.com", "Grace Hopper"},
		{"nameid", withAttrs("linus@example.com"), "linus@example.com", ""},
		{"upn", withAttrs("x", attr("http://schemas.xmlsoap.org/ws/2005/05/identity/claims/name", "", "ken@example.com")), "ken@example.com", ""},
		{"no email", withAttrs("jdoe", attr("uid", "", "jdoe")), "", ""},
		{"not an email", withAttrs("", attr("email", "", "not an <email>@x.y")), "", ""},
	} {
		id := samlIdentity(c.as)
		email, name := id.Email, id.Name
		if email != c.email || name != c.user {
			t.Errorf("%s: got %q %q, want %q %q", c.name, email, name, c.email, c.user)
		}
	}
}

func base64Decode(s string) ([]byte, error) { return base64.StdEncoding.DecodeString(s) }
func base64Encode(b []byte) string          { return base64.StdEncoding.EncodeToString(b) }
