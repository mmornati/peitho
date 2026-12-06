// Package deck parses a Peitho Markdown deck into a structured model.
//
// A deck is a Markdown file with an optional YAML frontmatter block, whose
// slides are separated by a line containing only "---". Each slide can start
// with directive comments such as <!-- layout: two-cols --> and can carry
// speaker notes in a <!-- notes: ... --> comment.
package deck

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Brand holds the per-deck overrides applied on top of a theme.
type Brand struct {
	Primary string `yaml:"primary,omitempty" json:"primary,omitempty"`
	Accent  string `yaml:"accent,omitempty" json:"accent,omitempty"`
	Font    string `yaml:"font,omitempty" json:"font,omitempty"`
	Logo    string `yaml:"logo,omitempty" json:"logo,omitempty"`
}

// Meta is the deck-level frontmatter.
type Meta struct {
	Title  string `yaml:"title,omitempty" json:"title,omitempty"`
	Author string `yaml:"author,omitempty" json:"author,omitempty"`
	Theme  string `yaml:"theme,omitempty" json:"theme,omitempty"`
	Lang   string `yaml:"lang,omitempty" json:"lang,omitempty"`
	Brand  Brand  `yaml:"brand,omitempty" json:"brand,omitempty"`
}

// Slide is one slide of the deck, still in Markdown form.
type Slide struct {
	// Index is the 0-based position of the slide in the deck.
	Index int
	// ID is the stable identifier of the slide (explicit or derived).
	ID string
	// Layout is the named layout requested by the slide ("default" if none).
	Layout string
	// Class holds optional extra CSS classes.
	Class string
	// Directives holds every directive found at the top of the slide.
	Directives map[string]string
	// Body is the Markdown content of the slide, without directives and notes.
	Body string
	// Notes are the speaker notes, in Markdown.
	Notes string
	// Line is the 1-based line of the source where the slide starts.
	Line int
	// Compat lists what a Slidev slide uses that Peitho does not show.
	Compat []string
}

// Deck is a parsed Peitho deck.
type Deck struct {
	Meta   Meta
	Slides []Slide
	// Slidev is set when the source is written for Slidev (per-slide
	// frontmatter, Slidev-only headmatter keys, or "format: slidev").
	Slidev bool
}

// DefaultLayout is used when a slide does not ask for a layout.
const DefaultLayout = "default"

var (
	directiveRe = regexp.MustCompile(`^<!--\s*([a-zA-Z][\w-]*)\s*:\s*(.*?)\s*-->$`)
	notesRe     = regexp.MustCompile(`(?s)<!--\s*notes\s*:(.*?)-->`)
	fenceRe     = regexp.MustCompile("^(\\s{0,3})(`{3,}|~{3,})")
	slugRe      = regexp.MustCompile(`[^a-z0-9]+`)
	headingRe   = regexp.MustCompile(`^#{1,6}\s+(.+?)\s*(\{#([\w-]+)\})?\s*$`)
	idRe        = regexp.MustCompile(`^[a-zA-Z][\w-]*$`)
)

// Parse parses a deck from its Markdown source.
func Parse(src []byte) (*Deck, error) {
	src = bytes.ReplaceAll(src, []byte("\r\n"), []byte("\n"))
	d := &Deck{}

	body, bodyLine, head, err := splitFrontmatter(src, &d.Meta)
	if err != nil {
		return nil, err
	}

	chunks := splitSlides(body, bodyLine)
	// Slidev: a chunk made only of frontmatter keys belongs to the next slide.
	fms := make([]map[string]any, len(chunks))
	var kept []chunk
	var keptFM []map[string]any
	for i := 0; i < len(chunks); i++ {
		if i+1 < len(chunks) {
			if fm, ok := slideFrontmatter(chunks[i].text); ok {
				d.Slidev = true
				fms[i+1] = fm
				continue
			}
		}
		kept = append(kept, chunks[i])
		keptFM = append(keptFM, fms[i])
	}
	if d.Slidev || isSlidevHead(head) {
		d.Slidev = true
		if len(keptFM) > 0 && keptFM[0] == nil {
			keptFM[0] = headSlideValues(head)
		}
	}
	used := map[string]int{}
	for i, c := range kept {
		s, err := parseSlide(c.text, c.line)
		if err != nil {
			return nil, fmt.Errorf("slide %d (line %d): %w", i+1, c.line, err)
		}
		if d.Slidev {
			slidevNotes(&s)
			if keptFM[i] != nil {
				applySlidev(&s, keptFM[i])
				if s.Directives["hide"] == "true" || s.Directives["disabled"] == "true" {
					continue
				}
			}
			slidevFeatures(&s)
		}
		s.Index = len(d.Slides)
		s.ID = uniqueID(s.ID, s.Index, used)
		d.Slides = append(d.Slides, s)
	}
	if len(d.Slides) == 0 {
		return nil, errors.New("deck has no slides")
	}
	if d.Meta.Title == "" {
		d.Meta.Title = firstHeading(d.Slides[0].Body)
	}
	return d, nil
}

func splitFrontmatter(src []byte, meta *Meta) (body string, line int, raw string, err error) {
	text := string(src)
	if !strings.HasPrefix(text, "---\n") {
		return text, 1, "", nil
	}
	rest := text[4:]
	end := strings.Index(rest, "\n---\n")
	closing := 5
	if end < 0 {
		if strings.HasSuffix(rest, "\n---") {
			end = len(rest) - 4
			closing = 4
		} else {
			return "", 0, "", errors.New("frontmatter is not closed by a '---' line")
		}
	}
	fm := rest[:end]
	if err := yaml.Unmarshal([]byte(fm), meta); err != nil {
		return "", 0, "", fmt.Errorf("invalid frontmatter: %w", err)
	}
	consumed := 4 + end + closing
	line = 1 + strings.Count(text[:consumed], "\n")
	if consumed > len(text) {
		consumed = len(text)
	}
	return text[consumed:], line, fm, nil
}

type chunk struct {
	text string
	line int
}

// splitSlides splits on "---" lines that are not inside a fenced code block.
func splitSlides(body string, firstLine int) []chunk {
	var out []chunk
	var cur strings.Builder
	start := firstLine
	lineNo := firstLine - 1
	fence := ""
	sc := bufio.NewScanner(strings.NewReader(body))
	sc.Buffer(make([]byte, 1024*1024), 16*1024*1024)
	flush := func(next int) {
		if strings.TrimSpace(cur.String()) != "" {
			out = append(out, chunk{text: cur.String(), line: start})
		}
		cur.Reset()
		start = next
	}
	for sc.Scan() {
		lineNo++
		l := sc.Text()
		if m := fenceRe.FindStringSubmatch(l); m != nil {
			marker := m[2]
			switch {
			case fence == "":
				fence = marker
			case strings.HasPrefix(marker, fence[:1]) && len(marker) >= len(fence) && strings.TrimSpace(l[len(m[0]):]) == "":
				fence = ""
			}
		}
		if fence == "" && strings.TrimSpace(l) == "---" {
			flush(lineNo + 1)
			continue
		}
		cur.WriteString(l)
		cur.WriteByte('\n')
	}
	flush(lineNo + 1)
	return out
}

func parseSlide(text string, line int) (Slide, error) {
	for strings.HasPrefix(text, "\n") {
		text = text[1:]
		line++
	}
	s := Slide{Layout: DefaultLayout, Directives: map[string]string{}, Line: line}

	if m := notesRe.FindStringSubmatchIndex(text); m != nil {
		s.Notes = strings.TrimSpace(text[m[2]:m[3]])
		text = text[:m[0]] + text[m[1]:]
	}

	lines := strings.Split(text, "\n")
	i := 0
	for ; i < len(lines); i++ {
		l := strings.TrimSpace(lines[i])
		if l == "" {
			continue
		}
		m := directiveRe.FindStringSubmatch(l)
		if m == nil {
			break
		}
		key := strings.ToLower(m[1])
		s.Directives[key] = m[2]
		switch key {
		case "layout":
			s.Layout = strings.TrimSpace(m[2])
		case "class":
			s.Class = strings.TrimSpace(m[2])
		case "id":
			id := strings.TrimSpace(m[2])
			if !idRe.MatchString(id) {
				return s, fmt.Errorf("invalid slide id %q: use letters, digits, '-' and '_', starting with a letter", id)
			}
			s.ID = id
		}
	}
	s.Body = strings.TrimSpace(strings.Join(lines[i:], "\n"))
	if s.ID == "" {
		s.ID = headingID(s.Body)
	}
	if s.ID == "" {
		s.ID = Slugify(firstHeading(s.Body))
	}
	return s, nil
}

// headingID returns the explicit {#id} of the first heading, if any.
func headingID(body string) string {
	for _, l := range strings.Split(body, "\n") {
		if m := headingRe.FindStringSubmatch(strings.TrimSpace(l)); m != nil {
			return m[3]
		}
	}
	return ""
}

func firstHeading(body string) string {
	fence := false
	for _, l := range strings.Split(body, "\n") {
		if fenceRe.MatchString(l) {
			fence = !fence
			continue
		}
		if fence {
			continue
		}
		if m := headingRe.FindStringSubmatch(strings.TrimSpace(l)); m != nil {
			return m[1]
		}
	}
	return ""
}

// Slugify turns a heading into a lowercase ASCII identifier.
func Slugify(s string) string {
	s = strings.ToLower(foldAccents(s))
	s = slugRe.ReplaceAllString(s, "-")
	s = strings.Trim(s, "-")
	if len(s) > 48 {
		s = strings.Trim(s[:48], "-")
	}
	if s != "" && (s[0] >= '0' && s[0] <= '9') {
		s = "s-" + s
	}
	return s
}

func uniqueID(id string, index int, used map[string]int) string {
	if id == "" {
		id = fmt.Sprintf("slide-%d", index+1)
	}
	used[id]++
	n := used[id]
	if n == 1 {
		return id
	}
	// "intro-2" may already be taken, by a heading that reads "Intro 2":
	// count on until the id is free.
	for ; ; n++ {
		if c := fmt.Sprintf("%s-%d", id, n); used[c] == 0 {
			used[c]++
			return c
		}
	}
}

var accentMap = map[rune]string{
	'à': "a", 'á': "a", 'â': "a", 'ä': "a", 'ã': "a", 'å': "a",
	'ç': "c", 'è': "e", 'é': "e", 'ê': "e", 'ë': "e",
	'ì': "i", 'í': "i", 'î': "i", 'ï': "i", 'ñ': "n",
	'ò': "o", 'ó': "o", 'ô': "o", 'ö': "o", 'õ': "o",
	'ù': "u", 'ú': "u", 'û': "u", 'ü': "u", 'ý': "y", 'ÿ': "y",
	'œ': "oe", 'æ': "ae", 'ß': "ss",
}

func foldAccents(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if rep, ok := accentMap[r]; ok {
			b.WriteString(rep)
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}
