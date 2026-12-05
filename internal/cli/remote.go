package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mmornati/peitho/internal/mcpserver"
	"github.com/mmornati/peitho/internal/publish"
	"github.com/mmornati/peitho/internal/render"
	"github.com/mmornati/peitho/internal/review"
	"github.com/mmornati/peitho/internal/server"
	"github.com/mmornati/peitho/internal/store"
)

// DefaultServer is used when no server is configured.
const DefaultServer = "http://127.0.0.1:8790"

// linkFile remembers which server and deck a local deck folder publishes to.
const linkFile = ".peitho.json"

type link struct {
	Server string `json:"server"`
	Deck   int    `json:"deck"`
}

func readLink(dir string) link {
	var l link
	b, err := os.ReadFile(filepath.Join(dir, linkFile)) //nolint:gosec // the deck folder's own link file
	if err == nil {
		_ = json.Unmarshal(b, &l)
	}
	return l
}

func writeLink(dir string, l link) error {
	b, _ := json.MarshalIndent(l, "", "  ")
	return os.WriteFile(filepath.Join(dir, linkFile), append(b, '\n'), 0o644) //nolint:gosec // not secret
}

func serverURL(flagValue, linked string) string {
	for _, v := range []string{flagValue, os.Getenv("PEITHO_SERVER"), linked, DefaultServer} {
		if v != "" {
			return strings.TrimRight(v, "/")
		}
	}
	return DefaultServer
}

func cmdServe(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("serve")
	addr := fs.String("addr", "127.0.0.1:8790", "listen address")
	data := fs.String("data", "peitho-data", "data folder")
	public := fs.String("url", "", "public base URL used in links (default: http://<addr>)")
	pos, err := parse(fs, args)
	if err != nil {
		return usageError(err.Error())
	}
	if len(pos) != 0 {
		return usageError("serve takes no positional arguments")
	}
	st, err := store.Open(*data)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	base := *public
	if base == "" {
		base = "http://" + ln.Addr().String()
	}
	host, _, _ := net.SplitHostPort(ln.Addr().String())
	ip := net.ParseIP(host)
	exposed := ip == nil || !ip.IsLoopback()

	logger := slog.New(slog.NewTextHandler(stderr, nil))
	svc := &review.Service{Store: st}
	mcpSrv := mcpserver.New(svc, base, render.Version)
	srv := server.New(svc, logger, mcpSrv.Handler(exposed))
	httpSrv := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}

	fmt.Fprintf(stdout, "Peitho review server on %s\n", base)
	fmt.Fprintf(stdout, "  decks:      %s/\n", base)
	fmt.Fprintf(stdout, "  MCP server: %s/mcp\n", base)
	fmt.Fprintf(stdout, "  data:       %s\n", *data)
	fmt.Fprintf(stdout, "\nConnect Claude Code: claude mcp add --transport http peitho %s/mcp\n", base)
	if exposed {
		fmt.Fprintln(stdout, "\nWARNING: listening on a non-loopback address without authentication.")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- httpSrv.Serve(ln) }()
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return httpSrv.Shutdown(shutdown)
}

type publishResponse struct {
	Deck struct {
		ID    int    `json:"id"`
		Title string `json:"title"`
	} `json:"deck"`
	Version  int      `json:"version"`
	Warnings []string `json:"warnings"`
	Error    string   `json:"error"`
}

func cmdPublish(args []string, stdout io.Writer) error {
	fs := newFlags("publish")
	srvFlag := fs.String("server", "", "review server URL (default: $PEITHO_SERVER, the deck's .peitho.json, or "+DefaultServer+")")
	deckFlag := fs.Int("deck", 0, "deck id to publish a new version of (default: from .peitho.json, else a new deck)")
	newDeck := fs.Bool("new", false, "publish as a new deck even if the folder is linked to one")
	message := fs.String("m", "", "version message")
	author := fs.String("author", os.Getenv("USER"), "author name")
	pos, err := parse(fs, args)
	if err != nil {
		return usageError(err.Error())
	}
	if len(pos) == 0 {
		if _, statErr := os.Stat("slides.md"); statErr == nil {
			pos = []string{"slides.md"}
		}
	}
	if len(pos) != 1 {
		return usageError("publish needs exactly one deck file (default: ./slides.md)")
	}
	dir := filepath.Dir(pos[0])
	l := readLink(dir)
	base := serverURL(*srvFlag, l.Server)
	deckID := *deckFlag
	if deckID == 0 && !*newDeck && (l.Server == "" || strings.TrimRight(l.Server, "/") == base) {
		deckID = l.Deck
	}

	files, entry, err := publish.Collect(pos[0])
	if err != nil {
		return err
	}
	z, err := store.Zip(files)
	if err != nil {
		return err
	}
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("source", "source.zip")
	if err != nil {
		return err
	}
	if _, err := fw.Write(z); err != nil {
		return err
	}
	_ = mw.WriteField("entry", entry)
	_ = mw.WriteField("author", *author)
	_ = mw.WriteField("message", *message)
	if err := mw.Close(); err != nil {
		return err
	}

	endpoint := base + "/api/decks"
	if deckID != 0 {
		endpoint += "/" + strconv.Itoa(deckID) + "/versions"
	}
	req, err := http.NewRequest(http.MethodPost, endpoint, &body)
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())
	client := &http.Client{Timeout: 2 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("cannot reach the review server at %s (start it with \"peitho serve\"): %w", base, err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out publishResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil {
		return fmt.Errorf("unexpected response from %s: %s", endpoint, resp.Status)
	}
	if resp.StatusCode != http.StatusCreated {
		if out.Error == "" {
			out.Error = resp.Status
		}
		return errors.New(out.Error)
	}
	if err := writeLink(dir, link{Server: base, Deck: out.Deck.ID}); err != nil {
		return err
	}
	for _, w := range out.Warnings {
		fmt.Fprintln(stdout, "warning:", w)
	}
	fmt.Fprintf(stdout, "published deck %d version %d: %s/d/%d\n", out.Deck.ID, out.Version, base, out.Deck.ID)
	return nil
}

func cmdPull(args []string, stdout io.Writer) error {
	fs := newFlags("pull")
	srvFlag := fs.String("server", "", "review server URL")
	out := fs.String("o", "", "output folder (default: deck-<id>)")
	pos, err := parse(fs, args)
	if err != nil {
		return usageError(err.Error())
	}
	if len(pos) != 1 {
		return usageError("pull needs a deck id")
	}
	id, err := strconv.Atoi(pos[0])
	if err != nil || id < 1 {
		return usageError("deck id must be a positive number")
	}
	base := serverURL(*srvFlag, "")
	dir := *out
	if dir == "" {
		dir = "deck-" + strconv.Itoa(id)
	}
	client := &http.Client{Timeout: 2 * time.Minute}
	resp, err := client.Get(fmt.Sprintf("%s/api/decks/%d/source", base, id))
	if err != nil {
		return fmt.Errorf("cannot reach the review server at %s: %w", base, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("deck %d: %s", id, resp.Status)
	}
	z, err := io.ReadAll(io.LimitReader(resp.Body, store.MaxSourceSize+1))
	if err != nil {
		return err
	}
	files, err := store.Unzip(z)
	if err != nil {
		return err
	}
	for name, data := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(p, data, 0o644); err != nil { //nolint:gosec // deck files
			return err
		}
	}
	if err := writeLink(dir, link{Server: base, Deck: id}); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "pulled deck %d into %s (%d files)\n", id, dir, len(files))
	return nil
}
