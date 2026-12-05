// Command fakeidp runs the fake OpenID Connect provider used by the
// end-to-end tests: go run ./internal/auth/fakeidp/cmd -addr 127.0.0.1:8798
package main

import (
	"flag"
	"log"
	"net/http"
	"time"

	"github.com/mmornati/peitho/internal/auth/fakeidp"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8798", "listen address")
	client := flag.String("client", "peitho-e2e", "accepted client id")
	user := flag.String("user", "alice@example.com", "user signed in when no login_hint is given")
	redirect := flag.String("redirect", "http://127.0.0.1:8797/auth/callback", "registered redirect URI of the client")
	flag.Parse()
	p, err := fakeidp.New(*client, *user)
	if err != nil {
		log.Fatal(err)
	}
	p.Issuer = "http://" + *addr
	p.RedirectURIs = []string{*redirect}
	srv := &http.Server{Addr: *addr, Handler: p.Handler(), ReadHeaderTimeout: 5 * time.Second}
	log.Printf("fake OIDC provider on %s (tests only)", p.Issuer)
	log.Fatal(srv.ListenAndServe())
}
