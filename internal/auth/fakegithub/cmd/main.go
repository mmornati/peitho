// Command fakegithub runs the fake GitHub used by the end-to-end tests:
// go run ./internal/auth/fakegithub/cmd -addr 127.0.0.1:8797 -redirect http://127.0.0.1:8798/auth/callback
package main

import (
	"flag"
	"log"
	"net/http"
	"time"

	"github.com/mmornati/peitho/internal/auth/fakegithub"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8797", "listen address")
	redirect := flag.String("redirect", "", "callback URL of the Peitho server")
	id := flag.String("client-id", "peitho-e2e", "OAuth App client id")
	secret := flag.String("client-secret", "e2e-secret", "OAuth App client secret")
	user := flag.String("user", "alice@example.com", "user signed in when no login is given")
	flag.Parse()
	p := fakegithub.New(*id, *secret, *user)
	p.RedirectURIs = []string{*redirect}
	srv := &http.Server{Addr: *addr, Handler: p.Handler(), ReadHeaderTimeout: 5 * time.Second}
	log.Printf("fake GitHub on http://%s (tests only)", *addr)
	log.Fatal(srv.ListenAndServe())
}
