// Package diff compares two versions of a deck: slide by slide, element by
// element (matched on their data-sid and their text), word by word inside an
// element, and line by line on the Markdown source.
package diff

import (
	"fmt"
	"strings"

	"github.com/mmornati/peitho/internal/render"
)

// Status of a slide or an element between two versions.
const (
	Same     = "same"
	Added    = "added"
	Removed  = "removed"
	Modified = "modified"
	// Moved is a slide or an element whose content did not change but whose
	// position (and, for an element, maybe its sid) did.
	Moved = "moved"
)

// Seg is a run of words that are in both texts ("="), only in the new one
// ("+") or only in the old one ("-").
type Seg struct {
	Op   string `json:"op"`
	Text string `json:"text"`
}

// Element is the change of one element of a slide.
type Element struct {
	Status  string `json:"status"`
	Kind    string `json:"kind"`
	FromSID string `json:"fromSid,omitempty"`
	ToSID   string `json:"toSid,omitempty"`
	Before  string `json:"before,omitempty"`
	After   string `json:"after,omitempty"`
	Words   []Seg  `json:"words,omitempty"`
}

// Slide is the change of one slide.
type Slide struct {
	Status string `json:"status"`
	ID     string `json:"id"`
	FromID string `json:"fromId,omitempty"` // when the slide id changed
	Title  string `json:"title"`
	// From and To are the 1-based positions of the slide (0: not in that version).
	From       int       `json:"from"`
	To         int       `json:"to"`
	FromLayout string    `json:"fromLayout,omitempty"`
	ToLayout   string    `json:"toLayout,omitempty"`
	Notes      []Seg     `json:"notes,omitempty"` // set when the speaker notes changed
	Elements   []Element `json:"elements"`
}

// Changed reports whether anything in the slide changed.
func (s Slide) Changed() bool { return s.Status != Same }

// Summary counts the changes.
type Summary struct {
	Slides          int `json:"slides"` // slides in the new version
	SlidesChanged   int `json:"slidesChanged"`
	SlidesAdded     int `json:"slidesAdded"`
	SlidesRemoved   int `json:"slidesRemoved"`
	SlidesMoved     int `json:"slidesMoved"`
	ElementsAdded   int `json:"elementsAdded"`
	ElementsRemoved int `json:"elementsRemoved"`
	ElementsChanged int `json:"elementsChanged"`
}

// Text is a short sentence such as "3 slides changed: cover, chiffre, fin".
func (s Summary) Text(slides []Slide) string {
	var ids []string
	for _, sl := range slides {
		if sl.Changed() {
			ids = append(ids, sl.ID)
		}
	}
	switch len(ids) {
	case 0:
		return "no visible change"
	case 1:
		return "1 slide changed: " + ids[0]
	}
	if len(ids) > 6 {
		ids = append(ids[:6], "…")
	}
	return fmt.Sprintf("%d slides changed: %s", len(ids), strings.Join(ids, ", "))
}

// Compare diffs the outlines of two versions.
func Compare(from, to []render.SlideOutline) ([]Slide, Summary) {
	pairs := matchSlides(from, to)
	var out []Slide
	sum := Summary{Slides: len(to)}
	for _, p := range pairs {
		var s Slide
		switch {
		case p.a == nil:
			s = Slide{Status: Added, ID: p.b.ID, Title: p.b.Title, To: p.b.Index + 1, ToLayout: p.b.Layout}
			for _, e := range p.b.Elements {
				s.Elements = append(s.Elements, Element{Status: Added, Kind: e.Kind, ToSID: e.SID, After: e.Text, Words: []Seg{{"+", e.Text}}})
			}
			sum.SlidesAdded++
		case p.b == nil:
			s = Slide{Status: Removed, ID: p.a.ID, Title: p.a.Title, From: p.a.Index + 1, FromLayout: p.a.Layout}
			for _, e := range p.a.Elements {
				s.Elements = append(s.Elements, Element{Status: Removed, Kind: e.Kind, FromSID: e.SID, Before: e.Text, Words: []Seg{{"-", e.Text}}})
			}
			sum.SlidesRemoved++
		default:
			s = compareSlide(*p.a, *p.b, p.moved)
			switch s.Status {
			case Moved:
				sum.SlidesMoved++
			case Modified:
				sum.SlidesChanged++
			}
		}
		if s.Elements == nil {
			s.Elements = []Element{}
		}
		for _, e := range s.Elements {
			switch e.Status {
			case Added:
				sum.ElementsAdded++
			case Removed:
				sum.ElementsRemoved++
			case Modified:
				sum.ElementsChanged++
			}
		}
		out = append(out, s)
	}
	if out == nil {
		out = []Slide{}
	}
	return out, sum
}

func compareSlide(a, b render.SlideOutline, moved bool) Slide {
	s := Slide{Status: Same, ID: b.ID, Title: b.Title, From: a.Index + 1, To: b.Index + 1}
	if a.ID != b.ID {
		s.FromID = a.ID
	}
	changed := false
	if a.Layout != b.Layout {
		s.FromLayout, s.ToLayout = a.Layout, b.Layout
		changed = true
	}
	if a.Notes != b.Notes {
		s.Notes = Words(a.Notes, b.Notes)
		changed = true
	}
	s.Elements = compareElements(a.Elements, b.Elements)
	for _, e := range s.Elements {
		if e.Status != Same {
			changed = true
		}
	}
	switch {
	case changed:
		s.Status = Modified
	case moved:
		s.Status = Moved
	}
	return s
}

// compareElements aligns the elements of two versions of a slide. Elements
// with the same kind and text are matched first, in order, whatever their
// sid: adding a paragraph renumbers the next ones ("p1" becomes "p2") without
// changing them. What is left between two matches is paired by sid or by
// similar text, and shown as modified; the rest is added or removed.
func compareElements(a, b []render.Element) []Element {
	key := func(e render.Element) string { return e.Kind + "\x00" + e.Text }
	ka, kb := make([]string, len(a)), make([]string, len(b))
	for i, e := range a {
		ka[i] = key(e)
	}
	for j, e := range b {
		kb[j] = key(e)
	}
	var out []Element
	var dels, ins []int
	flush := func() {
		out = append(out, pairUp(a, b, dels, ins)...)
		dels, ins = nil, nil
	}
	for _, op := range lcs(ka, kb) {
		switch op.kind {
		case '=':
			flush()
			ea, eb := a[op.a], b[op.b]
			st := Same
			if ea.SID != eb.SID {
				st = Moved
			}
			out = append(out, Element{Status: st, Kind: eb.Kind, FromSID: ea.SID, ToSID: eb.SID, After: eb.Text})
		case '-':
			dels = append(dels, op.a)
		case '+':
			ins = append(ins, op.b)
		}
	}
	flush()
	if out == nil {
		out = []Element{}
	}
	return out
}

// pairUp pairs removed and added elements of the same kind that are the same
// element edited, and lists them in the order of the new version, removed
// elements first.
func pairUp(a, b []render.Element, dels, ins []int) []Element {
	if len(dels) == 0 && len(ins) == 0 {
		return nil
	}
	pairOf := map[int]int{} // index in ins -> index in dels
	used := map[int]bool{}
	// First the same sid, then the most similar text.
	for i, bj := range ins {
		for _, ai := range dels {
			if !used[ai] && a[ai].SID == b[bj].SID && a[ai].Kind == b[bj].Kind && similarity(a[ai].Text, b[bj].Text) >= 0.3 {
				pairOf[i], used[ai] = ai, true
				break
			}
		}
	}
	for i, bj := range ins {
		if _, ok := pairOf[i]; ok {
			continue
		}
		best, bestScore := -1, 0.5
		for _, ai := range dels {
			if used[ai] || a[ai].Kind != b[bj].Kind {
				continue
			}
			if sc := similarity(a[ai].Text, b[bj].Text); sc >= bestScore {
				best, bestScore = ai, sc
			}
		}
		if best >= 0 {
			pairOf[i], used[best] = best, true
		}
	}
	var out []Element
	for _, ai := range dels {
		if !used[ai] {
			out = append(out, Element{Status: Removed, Kind: a[ai].Kind, FromSID: a[ai].SID, Before: a[ai].Text, Words: []Seg{{"-", a[ai].Text}}})
		}
	}
	for i, bj := range ins {
		e := b[bj]
		if ai, ok := pairOf[i]; ok {
			out = append(out, Element{Status: Modified, Kind: e.Kind, FromSID: a[ai].SID, ToSID: e.SID, Before: a[ai].Text, After: e.Text, Words: Words(a[ai].Text, e.Text)})
			continue
		}
		out = append(out, Element{Status: Added, Kind: e.Kind, ToSID: e.SID, After: e.Text, Words: []Seg{{"+", e.Text}}})
	}
	return out
}

type slidePair struct {
	a, b  *render.SlideOutline
	moved bool
}

// matchSlides pairs the slides of two versions by id, then the slides left
// over by content (a slide whose id comes from a heading that was reworded).
// The pairs come in the order of the new version, with removed slides where
// they used to be.
func matchSlides(from, to []render.SlideOutline) []slidePair {
	toOf := map[int]int{} // index in from -> index in to
	fromOf := map[int]int{}
	byID := map[string]int{}
	for j, s := range to {
		byID[s.ID] = j
	}
	for i, s := range from {
		if j, ok := byID[s.ID]; ok {
			toOf[i], fromOf[j] = j, i
		}
	}
	for j := range to {
		if _, ok := fromOf[j]; ok {
			continue
		}
		best, bestScore := -1, 0.6
		for i := range from {
			if _, ok := toOf[i]; ok {
				continue
			}
			if sc := similarity(slideText(from[i]), slideText(to[j])); sc >= bestScore {
				best, bestScore = i, sc
			}
		}
		if best >= 0 {
			toOf[best], fromOf[j] = j, best
		}
	}
	// A matched slide moved if it is not part of the longest run of matched
	// slides kept in order.
	var seqA, seqB []string
	for i := range from {
		if j, ok := toOf[i]; ok {
			seqA = append(seqA, fmt.Sprint(j))
		}
	}
	for j := range to {
		if _, ok := fromOf[j]; ok {
			seqB = append(seqB, fmt.Sprint(j))
		}
	}
	inOrder := map[string]bool{}
	for _, op := range lcs(seqA, seqB) {
		if op.kind == '=' {
			inOrder[seqB[op.b]] = true
		}
	}

	// Removed slides come right after the slide that preceded them.
	var out []slidePair
	removedAfter := func(i int) {
		for k := i + 1; k < len(from); k++ {
			if _, ok := toOf[k]; ok {
				return
			}
			out = append(out, slidePair{a: &from[k]})
		}
	}
	removedAfter(-1)
	for j := range to {
		if i, ok := fromOf[j]; ok {
			out = append(out, slidePair{a: &from[i], b: &to[j], moved: !inOrder[fmt.Sprint(j)]})
			removedAfter(i)
			continue
		}
		out = append(out, slidePair{b: &to[j]})
	}
	return out
}

func slideText(s render.SlideOutline) string {
	var b strings.Builder
	for _, e := range s.Elements {
		b.WriteString(e.Text)
		b.WriteByte('\n')
	}
	return b.String()
}
