// Package cli implements the peitho command line.
package cli

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"html/template"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/mmornati/peitho/internal/deck"
	"github.com/mmornati/peitho/internal/lint"
	"github.com/mmornati/peitho/internal/render"
	"github.com/mmornati/peitho/internal/scaffold"
	"github.com/mmornati/peitho/internal/theme"
)

const usage = `Peitho: slides as code, made for coding agents.

Usage:
  peitho new <folder> [--theme NAME]        Create a starter deck
  peitho build <deck.md> [-o FILE] [--theme NAME|PATH] [--strict]
                                            Build a single-file HTML deck
  peitho lint <deck.md> [--json]            Check a deck for problems
  peitho inspect <deck.md>                  Print the deck structure as JSON
  peitho convert <deck.md> [-o FILE]        Rewrite a deck (e.g. a Slidev one) in Peitho's format
  peitho themes [list]                      List the built-in themes
  peitho themes preview <deck.md> [-o DIR]  Build the deck in every built-in theme
  peitho serve [--addr HOST:PORT] [--data DIR] [--url URL] [--oidc-issuer URL | --saml-metadata URL | --github-client-id ID ...]
                                            Run the review server (decks, comments, MCP, SSO)
  peitho login [--server URL]               Sign in to a review server from the CLI
  peitho logout [--server URL]              Forget the CLI token of a server
  peitho publish <deck.md> [--server URL] [--deck ID] [-m MSG]
                                            Publish a new version to the review server
  peitho pull <deck-id> [--server URL] [-o DIR]
                                            Download a published deck's source
  peitho diff [deck-id] [--from N] [--to N] [--stat|--json]
                                            Show what changed between two versions
  peitho delete <deck-id> [--version N | --comment N] --yes
                                            Delete a deck, a version or a comment for good
  peitho activity <deck-id>                 Who opened, downloaded, published or shared a deck
  peitho admin <decks|owner|emergency|sessions|revoke|unlink> ...
                                            Manage decks and people (server administrators)
  peitho version                            Print the version

Run "peitho <command> -h" for the flags of a command.
`

// Exit codes.
const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
)

// Run executes the CLI and returns the process exit code.
func Run(args []string, stdout, stderr io.Writer, version string) int {
	render.Version = version
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return exitUsage
	}
	var err error
	switch args[0] {
	case "new":
		err = cmdNew(args[1:], stdout)
	case "build":
		err = cmdBuild(args[1:], stdout, stderr)
	case "lint":
		err = cmdLint(args[1:], stdout)
	case "convert":
		err = cmdConvert(args[1:], stdout, stderr)
	case "inspect":
		err = cmdInspect(args[1:], stdout)
	case "themes":
		err = cmdThemes(args[1:], stdout, stderr)
	case "serve":
		err = cmdServe(args[1:], stdout, stderr)
	case "publish":
		err = cmdPublish(args[1:], stdout)
	case "diff":
		err = cmdDiff(args[1:], stdout)
	case "pull":
		err = cmdPull(args[1:], stdout)
	case "health":
		err = cmdHealth(args[1:], stdout)
	case "login":
		err = cmdLogin(args[1:], stdout)
	case "logout":
		err = cmdLogout(args[1:], stdout)
	case "admin":
		err = cmdAdmin(args[1:], stdout)
	case "activity":
		err = cmdActivity(args[1:], stdout)
	case "delete":
		err = cmdDelete(args[1:], stdout)
	case "version", "--version", "-v":
		fmt.Fprintf(stdout, "peitho %s\n", version)
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
	default:
		fmt.Fprintf(stderr, "unknown command %q\n\n%s", args[0], usage)
		return exitUsage
	}
	if err != nil {
		var u usageError
		if errors.As(err, &u) {
			fmt.Fprintf(stderr, "peitho: %s\n", err)
			return exitUsage
		}
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		fmt.Fprintf(stderr, "peitho: %s\n", err)
		return exitError
	}
	return exitOK
}

type usageError string

func (u usageError) Error() string { return string(u) }

// parse parses flags that may appear before or after positional arguments.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return positional, nil
		}
		positional = append(positional, args[0])
		args = args[1:]
	}
}

func newFlags(name string) *flag.FlagSet {
	fs := flag.NewFlagSet("peitho "+name, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	return fs
}

func cmdNew(args []string, stdout io.Writer) error {
	fs := newFlags("new")
	themeName := fs.String("theme", theme.Default, "theme of the new deck")
	pos, err := parse(fs, args)
	if err != nil {
		return usageError(err.Error())
	}
	if len(pos) != 1 {
		return usageError("new needs exactly one folder")
	}
	if _, err := theme.Load(*themeName, "."); err != nil {
		return err
	}
	files, err := scaffold.New(pos[0], *themeName)
	if err != nil {
		return err
	}
	for _, f := range files {
		fmt.Fprintf(stdout, "created %s\n", f)
	}
	fmt.Fprintf(stdout, "\nNext: peitho build %s\n", filepath.Join(pos[0], "slides.md"))
	return nil
}

func load(path string) (*deck.Deck, string, error) {
	src, err := os.ReadFile(path) //nolint:gosec // user-provided deck path
	if err != nil {
		return nil, "", err
	}
	d, err := deck.Parse(src)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", path, err)
	}
	return d, filepath.Dir(path), nil
}

func cmdBuild(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("build")
	out := fs.String("o", "", "output file (default: <deck folder>/dist/index.html)")
	themeRef := fs.String("theme", "", "theme name or folder, overrides the deck frontmatter")
	strict := fs.Bool("strict", false, "fail on lint warnings too")
	noLint := fs.Bool("no-lint", false, "skip the lint step")
	pos, err := parse(fs, args)
	if err != nil {
		return usageError(err.Error())
	}
	if len(pos) != 1 {
		return usageError("build needs exactly one deck file")
	}
	d, base, err := load(pos[0])
	if err != nil {
		return err
	}
	if *themeRef != "" {
		d.Meta.Theme = *themeRef
	}
	if !*noLint {
		issues := lint.Check(d, base)
		for _, i := range issues {
			fmt.Fprintln(stderr, i)
		}
		if lint.HasErrors(issues) || (*strict && len(issues) > 0) {
			return fmt.Errorf("lint found %d issue(s); fix them or use --no-lint", len(issues))
		}
	}
	res, err := render.Build(d, render.Options{BaseDir: base})
	if err != nil {
		return err
	}
	if *noLint {
		for _, w := range res.Warnings {
			fmt.Fprintln(stderr, "warning:", w)
		}
	}
	target := *out
	if target == "" {
		target = filepath.Join(base, "dist", "index.html")
	}
	if err := writeFile(target, res.HTML); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "built %s (%d slides, theme %s, %d KB)\n", target, len(d.Slides), res.Theme, (len(res.HTML)+1023)/1024)
	return nil
}

func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644) //nolint:gosec // output is meant to be shared
}

func cmdLint(args []string, stdout io.Writer) error {
	fs := newFlags("lint")
	asJSON := fs.Bool("json", false, "print issues as JSON")
	pos, err := parse(fs, args)
	if err != nil {
		return usageError(err.Error())
	}
	if len(pos) != 1 {
		return usageError("lint needs exactly one deck file")
	}
	d, base, err := load(pos[0])
	if err != nil {
		return err
	}
	issues := lint.Check(d, base)
	if *asJSON {
		if issues == nil {
			issues = []lint.Issue{}
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(issues); err != nil {
			return err
		}
	} else {
		for _, i := range issues {
			fmt.Fprintln(stdout, i)
		}
		if len(issues) == 0 {
			fmt.Fprintf(stdout, "%s: no issues (%d slides)\n", pos[0], len(d.Slides))
		}
	}
	if lint.HasErrors(issues) {
		return errors.New("lint failed")
	}
	return nil
}

type inspectSlide struct {
	Index      int               `json:"index"`
	ID         string            `json:"id"`
	Layout     string            `json:"layout"`
	Line       int               `json:"line"`
	Directives map[string]string `json:"directives,omitempty"`
	HasNotes   bool              `json:"hasNotes"`
}

func cmdInspect(args []string, stdout io.Writer) error {
	fs := newFlags("inspect")
	pos, err := parse(fs, args)
	if err != nil {
		return usageError(err.Error())
	}
	if len(pos) != 1 {
		return usageError("inspect needs exactly one deck file")
	}
	d, _, err := load(pos[0])
	if err != nil {
		return err
	}
	out := struct {
		Meta   deck.Meta      `json:"meta"`
		Slides []inspectSlide `json:"slides"`
	}{Meta: d.Meta}
	for _, s := range d.Slides {
		out.Slides = append(out.Slides, inspectSlide{s.Index, s.ID, s.Layout, s.Line, s.Directives, s.Notes != ""})
	}
	enc := json.NewEncoder(stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(out)
}

func cmdThemes(args []string, stdout, stderr io.Writer) error {
	if len(args) == 0 || args[0] == "list" {
		infos, err := theme.Builtins()
		if err != nil {
			return err
		}
		for _, i := range infos {
			fmt.Fprintf(stdout, "%-8s %s\n", i.Name, i.Description)
		}
		return nil
	}
	if args[0] != "preview" {
		return usageError(fmt.Sprintf("unknown themes subcommand %q", args[0]))
	}
	fs := newFlags("themes preview")
	out := fs.String("o", "theme-preview", "output folder")
	pos, err := parse(fs, args[1:])
	if err != nil {
		return usageError(err.Error())
	}
	if len(pos) != 1 {
		return usageError("themes preview needs exactly one deck file")
	}
	d, base, err := load(pos[0])
	if err != nil {
		return err
	}
	infos, err := theme.Builtins()
	if err != nil {
		return err
	}
	for _, i := range infos {
		res, err := render.Build(d, render.Options{BaseDir: base, Theme: i.Name})
		if err != nil {
			return err
		}
		for _, w := range res.Warnings {
			fmt.Fprintln(stderr, "warning:", w)
		}
		if err := writeFile(filepath.Join(*out, i.Name+".html"), res.HTML); err != nil {
			return err
		}
	}
	var idx strings.Builder
	if err := previewTmpl.Execute(&idx, struct {
		Title  string
		Themes []theme.Info
	}{d.Meta.Title, infos}); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(*out, "index.html"), []byte(idx.String())); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "theme preview written to %s\n", filepath.Join(*out, "index.html"))
	return nil
}

var previewTmpl = template.Must(template.New("preview").Parse(`<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><title>{{.Title}} · theme preview</title>
<style>body{font:15px/1.5 system-ui,sans-serif;margin:24px;background:#f4f4f6}h1{font-size:20px}
.grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(480px,1fr));gap:24px}
figure{margin:0;background:#fff;border-radius:10px;padding:12px;box-shadow:0 1px 3px rgba(0,0,0,.1)}
iframe{width:100%;aspect-ratio:16/9;border:0;border-radius:6px;background:#000}
figcaption{margin-top:8px}figcaption b{display:block}</style></head>
<body><h1>{{.Title}}: the same deck in every theme</h1><div class="grid">
{{range .Themes}}<figure><iframe src="{{.Name}}.html" title="{{.Name}}" loading="lazy"></iframe>
<figcaption><b><a href="{{.Name}}.html">{{.Name}}</a></b>{{.Description}} Use <code>theme: {{.Name}}</code>.</figcaption></figure>
{{end}}</div></body></html>
`))
