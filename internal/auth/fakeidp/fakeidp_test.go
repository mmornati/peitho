package fakeidp

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestAuthorizeOnlyRedirectsToRegisteredURIs(t *testing.T) {
	p, err := New("c", "alice@example.com")
	if err != nil {
		t.Fatal(err)
	}
	p.RedirectURIs = []string{"http://127.0.0.1:1/auth/callback"}
	for uri, want := range map[string]int{
		"http://127.0.0.1:1/auth/callback":      http.StatusFound,
		"https://evil.example/auth/callback":    http.StatusBadRequest,
		"http://127.0.0.1:1/auth/callback/../x": http.StatusBadRequest,
		"http://127.0.0.1:1/auth/callback?x=1":  http.StatusBadRequest,
		"":                                      http.StatusBadRequest,
	} {
		q := url.Values{"client_id": {"c"}, "redirect_uri": {uri}, "state": {"s"}}
		rec := httptest.NewRecorder()
		p.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/authorize?"+q.Encode(), nil))
		if rec.Code != want {
			t.Errorf("%q: status %d, want %d", uri, rec.Code, want)
		}
		if want == http.StatusFound && !strings.HasPrefix(rec.Header().Get("Location"), uri+"?") {
			t.Errorf("%q: redirected to %q", uri, rec.Header().Get("Location"))
		}
	}
}
