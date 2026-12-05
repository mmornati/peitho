// Command fakesmtp runs the fake SMTP server used by the end-to-end tests,
// and lists what it received as JSON over HTTP.
package main

import (
	"flag"
	"log"
	"net/http"
	"time"

	"github.com/mmornati/peitho/internal/notify/fakesmtp"
)

func main() {
	addr := flag.String("addr", "127.0.0.1:8793", "SMTP listen address")
	web := flag.String("http", "127.0.0.1:8792", "HTTP address listing the received messages")
	flag.Parse()
	s, err := fakesmtp.Start(*addr)
	if err != nil {
		log.Fatal(err)
	}
	log.Printf("fake SMTP server on %s, messages at http://%s/ (tests only)", s.Addr(), *web)
	srv := &http.Server{Addr: *web, Handler: s.Handler(), ReadHeaderTimeout: 5 * time.Second}
	log.Fatal(srv.ListenAndServe())
}
