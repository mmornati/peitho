package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/mmornati/peitho/internal/diff"
	"github.com/mmornati/peitho/internal/review"
)

func cmdDiff(args []string, stdout io.Writer) error {
	fs := newFlags("diff")
	srvFlag := fs.String("server", "", "review server URL")
	from := fs.Int("from", 0, "old version (default: the one before --to)")
	to := fs.Int("to", 0, "new version (default: the latest)")
	asJSON := fs.Bool("json", false, "print the whole diff as JSON")
	stat := fs.Bool("stat", false, "print the summary only, without the Markdown diff")
	pos, err := parse(fs, args)
	if err != nil {
		return usageError(err.Error())
	}
	linked := readLink(".")
	id := linked.Deck
	switch len(pos) {
	case 0:
		if id == 0 {
			return usageError("diff needs a deck id (or run it in a folder made by peitho pull or publish)")
		}
	case 1:
		if id, err = strconv.Atoi(pos[0]); err != nil || id < 1 {
			return usageError("deck id must be a positive number")
		}
	default:
		return usageError("diff takes one deck id")
	}
	if *from < 0 || *to < 0 {
		return usageError("versions must be positive numbers")
	}
	if id != linked.Deck {
		linked.Server = "" // another deck than the folder's
	}
	base := serverURL(*srvFlag, linked.Server)
	q := url.Values{}
	if *from > 0 {
		q.Set("from", strconv.Itoa(*from))
	}
	if *to > 0 {
		q.Set("to", strconv.Itoa(*to))
	}
	req, err := http.NewRequest(http.MethodGet, fmt.Sprintf("%s/api/decks/%d/diff?%s", base, id, q.Encode()), nil)
	if err != nil {
		return err
	}
	authorize(req, base)
	resp, err := (&http.Client{Timeout: time.Minute}).Do(req)
	if err != nil {
		return fmt.Errorf("cannot reach the review server at %s: %w", base, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 32<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusUnauthorized {
		return needsLogin(base)
	}
	if resp.StatusCode != http.StatusOK {
		var e struct{ Error string }
		if json.Unmarshal(body, &e) == nil && e.Error != "" {
			return fmt.Errorf("deck %d: %s", id, e.Error)
		}
		return fmt.Errorf("deck %d: %s", id, resp.Status)
	}
	if *asJSON {
		_, err := stdout.Write(body)
		return err
	}
	var d review.Diff
	if err := json.Unmarshal(body, &d); err != nil {
		return fmt.Errorf("unexpected answer from the server: %w", err)
	}
	printDiff(stdout, &d, !*stat, fmt.Sprintf("%s/d/%d/diff?from=%d&to=%d", strings.TrimRight(base, "/"), id, d.From.Number, d.To.Number))
	return nil
}

var statusMark = map[string]string{diff.Added: "+", diff.Removed: "-", diff.Modified: "~", diff.Moved: ">"}

func printDiff(w io.Writer, d *review.Diff, source bool, link string) {
	fmt.Fprintf(w, "deck %d · v%d → v%d · %s\n", d.DeckID, d.From.Number, d.To.Number, d.SummaryText)
	if d.To.Message != "" {
		fmt.Fprintf(w, "v%d: %q", d.To.Number, d.To.Message)
		if d.To.Author != "" {
			fmt.Fprintf(w, " by %s", d.To.Author)
		}
		fmt.Fprintln(w)
	}
	width := 0
	for _, s := range d.Slides {
		width = max(width, len(s.ID))
	}
	for _, s := range d.Slides {
		if !s.Changed() {
			continue
		}
		pos := s.To
		if pos == 0 {
			pos = s.From
		}
		fmt.Fprintf(w, "  %s %2d %-*s  %s\n", statusMark[s.Status], pos, width, s.ID, slideDetail(s))
	}
	for _, c := range d.Comments {
		fmt.Fprintf(w, "resolved: comment #%d by %s on %s, %q\n", c.ID, c.Author, c.Slide, oneLine(c.Body, 70))
	}
	for _, e := range d.Edits {
		fmt.Fprintf(w, "applied:  edit #%d by %s on %s\n", e.ID, e.Author, e.SID)
	}
	for _, f := range d.Files {
		fmt.Fprintf(w, "file %s: %s\n", f.Status, f.Path)
	}
	if d.StylesChanged {
		fmt.Fprintf(w, "the look changed (theme, colors, fonts or CSS): compare the slides pixel by pixel at %s&view=overlay\n", link)
	}
	fmt.Fprintln(w, link)
	if source && len(d.Source.Hunks) > 0 {
		fmt.Fprintln(w)
		fmt.Fprint(w, diff.Unified(fmt.Sprintf("%s (v%d)", d.Source.File, d.From.Number), fmt.Sprintf("%s (v%d)", d.Source.File, d.To.Number), d.Source.Hunks))
	}
}

func slideDetail(s diff.Slide) string {
	switch s.Status {
	case diff.Added:
		return "new slide"
	case diff.Removed:
		return "removed"
	case diff.Moved:
		return fmt.Sprintf("moved from position %d", s.From)
	}
	count := map[string]int{}
	for _, e := range s.Elements {
		count[e.Status]++
	}
	var parts []string
	for _, k := range []string{diff.Modified, diff.Added, diff.Removed, diff.Moved} {
		if n := count[k]; n > 0 {
			word := map[string]string{diff.Modified: "changed", diff.Added: "added", diff.Removed: "removed", diff.Moved: "moved"}[k]
			parts = append(parts, fmt.Sprintf("%d %s", n, word))
		}
	}
	if s.FromLayout != "" && s.ToLayout != "" {
		parts = append(parts, "layout "+s.FromLayout+" → "+s.ToLayout)
	}
	if len(s.Notes) > 0 {
		parts = append(parts, "notes changed")
	}
	if s.FromID != "" {
		parts = append(parts, "was "+s.FromID)
	}
	return strings.Join(parts, ", ")
}

func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}
