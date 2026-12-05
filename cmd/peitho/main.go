// Command peitho builds Markdown decks into single-file HTML presentations.
package main

import (
	"os"

	"github.com/mmornati/peitho/internal/cli"
)

// Set by the release build (-ldflags "-X main.version=...").
var version = "dev"

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr, version))
}
