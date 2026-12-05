// Command fakesaml runs the fake SAML identity provider used by the
// end-to-end tests: go run ./internal/auth/fakesaml/cmd -addr 127.0.0.1:8799
package main

import (
	"flag"
	"log"
	"net/http"
	"time"

	"github.com/mmornati/peitho/internal/auth/fakesaml"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8799", "listen address")
	user := flag.String("user", "alice@example.com", "user signed in when no login_hint is given")
	flag.Parse()
	p, err := fakesaml.New("http://"+*addr, *user)
	if err != nil {
		log.Fatal(err)
	}
	srv := &http.Server{Addr: *addr, Handler: p.Handler(), ReadHeaderTimeout: 5 * time.Second}
	log.Printf("fake SAML identity provider on http://%s (tests only), metadata %s", *addr, p.MetadataURL())
	log.Fatal(srv.ListenAndServe())
}
