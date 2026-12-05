package review

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"regexp"
	"sort"

	"github.com/mmornati/peitho/internal/deck"
	"github.com/mmornati/peitho/internal/diff"
	"github.com/mmornati/peitho/internal/render"
	"github.com/mmornati/peitho/internal/store"
)

// FileChange is a source file (other than the Markdown entry) that differs
// between two versions, such as an image.
type FileChange struct {
	Path   string `json:"path"`
	Status string `json:"status"` // added, removed or modified
}

// SourceDiff is the line diff of the deck's Markdown entry.
type SourceDiff struct {
	File  string      `json:"file"`
	Hunks []diff.Hunk `json:"hunks"`
}

// Diff is what changed in a deck between two versions, and why.
type Diff struct {
	DeckID  int           `json:"deckId"`
	Title   string        `json:"title"`
	From    store.Version `json:"from"`
	To      store.Version `json:"to"`
	Summary diff.Summary  `json:"summary"`
	// SummaryText reads like "3 slides changed: cover, chiffre, fin".
	SummaryText string       `json:"summaryText"`
	Slides      []diff.Slide `json:"slides"`
	Source      SourceDiff   `json:"source"`
	Files       []FileChange `json:"files"`
	// Comments resolved and Edits applied by a version after From, up to To.
	Comments []store.Comment `json:"comments"`
	Edits    []store.Edit    `json:"edits"`
	// StylesChanged tells that the look changed (theme, brand colors, fonts,
	// CSS) between the two versions, which the text diff does not show:
	// compare the slides visually (overlay).
	StylesChanged bool `json:"stylesChanged"`
}

// DiffContext is the number of unchanged lines shown around a source change.
const DiffContext = 3

// Diff compares two versions of a deck. to = 0 is the latest version; from = 0
// is the version before to.
func (s *Service) Diff(deckID, from, to int) (*Diff, error) {
	d, err := s.Store.Deck(deckID)
	if err != nil {
		return nil, err
	}
	if to == 0 {
		to = d.Latest()
	}
	if from == 0 {
		from = to - 1
	}
	vFrom, okFrom := versionOf(d, from)
	vTo, okTo := versionOf(d, to)
	switch {
	case !okTo:
		return nil, fmt.Errorf("deck %d has no version %d: %w", deckID, to, store.ErrNotFound)
	case !okFrom:
		return nil, fmt.Errorf("deck %d has no version %d to compare version %d with: %w", deckID, from, to, store.ErrNotFound)
	}
	_, filesA, deckA, _, err := s.Source(deckID, from)
	if err != nil {
		return nil, err
	}
	_, filesB, deckB, _, err := s.Source(deckID, to)
	if err != nil {
		return nil, err
	}
	outA, err := render.Outline(deckA)
	if err != nil {
		return nil, fmt.Errorf("version %d: %w", from, err)
	}
	outB, err := render.Outline(deckB)
	if err != nil {
		return nil, fmt.Errorf("version %d: %w", to, err)
	}
	slides, sum := diff.Compare(outA, outB)
	res := &Diff{
		DeckID: deckID, Title: d.Title, From: vFrom, To: vTo,
		Summary: sum, SummaryText: sum.Text(slides), Slides: slides,
		Source:   SourceDiff{File: d.Entry, Hunks: diff.Lines(string(filesA[d.Entry]), string(filesB[d.Entry]), DiffContext)},
		Files:    fileChanges(filesA, filesB, d.Entry),
		Comments: []store.Comment{}, Edits: []store.Edit{},
	}
	for i := range res.Source.Hunks {
		res.Source.Hunks[i].Slide = slideAt(res.Source.Hunks[i], deckA, deckB)
	}
	if res.StylesChanged, err = s.stylesChanged(deckID, from, to); err != nil {
		return nil, err
	}
	if res.StylesChanged && sum.SlidesChanged+sum.SlidesAdded+sum.SlidesRemoved+sum.SlidesMoved == 0 {
		res.SummaryText = "no text change, but the look changed (theme or styles)"
	}

	lo, hi := min(from, to), max(from, to)
	comments, err := s.Store.Comments(deckID, "")
	if err != nil {
		return nil, err
	}
	for _, c := range comments {
		if c.Status == store.StatusResolved && c.ResolvedVersion > lo && c.ResolvedVersion <= hi {
			res.Comments = append(res.Comments, c)
		}
	}
	edits, err := s.Store.Edits(deckID, "")
	if err != nil {
		return nil, err
	}
	for _, e := range edits {
		if e.Status == store.EditApplied && e.AppliedVersion > lo && e.AppliedVersion <= hi {
			res.Edits = append(res.Edits, e)
		}
	}
	return res, nil
}

// Changes is the one-line summary of what version n changed, or "" for the
// first version or when it cannot be computed.
func (s *Service) Changes(deckID, n int) string {
	if n < 2 {
		return ""
	}
	d, err := s.Diff(deckID, n-1, n)
	if err != nil {
		return ""
	}
	return d.SummaryText
}

func versionOf(d *store.Deck, n int) (store.Version, bool) {
	for _, v := range d.Versions {
		if v.Number == n {
			return v, true
		}
	}
	return store.Version{}, false
}

func fileChanges(a, b map[string][]byte, entry string) []FileChange {
	out := []FileChange{}
	for p, data := range a {
		if p == entry {
			continue
		}
		other, ok := b[p]
		switch {
		case !ok:
			out = append(out, FileChange{p, diff.Removed})
		case !bytes.Equal(data, other):
			out = append(out, FileChange{p, diff.Modified})
		}
	}
	for p := range b {
		if _, ok := a[p]; !ok && p != entry {
			out = append(out, FileChange{p, diff.Added})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out
}

// slideAt names the slide of the first changed line of a hunk: in the new
// version when the line is there, in the old one for a pure removal.
func slideAt(h diff.Hunk, a, b *deck.Deck) string {
	for i, l := range h.Lines {
		switch l.Op {
		case "+":
			return slideOfLine(b, l.To)
		case "-":
			for _, m := range h.Lines[i+1:] {
				if m.To > 0 {
					return slideOfLine(b, m.To)
				}
			}
			return slideOfLine(a, l.From)
		}
	}
	return ""
}

func slideOfLine(d *deck.Deck, line int) string {
	id := ""
	for _, s := range d.Slides {
		if s.Line <= line {
			id = s.ID
		}
	}
	return id
}

var styleBlock = regexp.MustCompile(`(?s)<style[^>]*>(.*?)</style>`)

// stylesChanged compares the style sheets of two built versions.
func (s *Service) stylesChanged(deckID, a, b int) (bool, error) {
	htmlA, _, err := s.Store.HTML(deckID, a)
	if err != nil {
		return false, err
	}
	htmlB, _, err := s.Store.HTML(deckID, b)
	if err != nil {
		return false, err
	}
	styles := func(h []byte) [32]byte {
		var all []byte
		for _, m := range styleBlock.FindAllSubmatch(h, -1) {
			all = append(all, m[1]...)
			all = append(all, 0)
		}
		return sha256.Sum256(all)
	}
	return styles(htmlA) != styles(htmlB), nil
}
