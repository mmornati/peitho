// Package lint checks a deck for problems that make it harder to review,
// theme or regenerate: hard-coded styles, missing images, unknown layouts...
package lint

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/mmornati/peitho/internal/deck"
	"github.com/mmornati/peitho/internal/safepath"
	"github.com/mmornati/peitho/internal/theme"
)

// Severity of an issue.
type Severity string

// Severities.
const (
	Error   Severity = "error"
	Warning Severity = "warning"
)

// Issue is one finding.
type Issue struct {
	Slide    string   `json:"slide"`
	Line     int      `json:"line"`
	Rule     string   `json:"rule"`
	Severity Severity `json:"severity"`
	Message  string   `json:"message"`
}

func (i Issue) String() string {
	return fmt.Sprintf("%s: line %d, slide %q [%s] %s", i.Severity, i.Line, i.Slide, i.Rule, i.Message)
}

// MaxWords is the word count above which a slide is reported as too dense.
const MaxWords = 120

var (
	imageRe     = regexp.MustCompile(`!\[[^\]]*\]\(\s*<?([^)\s>]+)>?(?:\s+"[^"]*")?\s*\)`)
	htmlImgRe   = regexp.MustCompile(`(?i)<img[^>]+src=["']([^"']+)["']`)
	styleAttrRe = regexp.MustCompile(`(?i)\sstyle\s*=\s*["'][^"']*["']`)
	colorRe     = regexp.MustCompile(`(?i)(#[0-9a-f]{3,8}\b|\brgba?\(|\bhsla?\()`)
	fontRe      = regexp.MustCompile(`(?i)font-family\s*:`)
	styleTagRe  = regexp.MustCompile(`(?i)<style[\s>]`)
	wordRe      = regexp.MustCompile(`[\p{L}\p{N}]+`)
	fenceRe     = regexp.MustCompile("(?s)(```|~~~).*?(```|~~~)")
	commentRe   = regexp.MustCompile(`(?s)<!--.*?-->`)
)

// Check lints a parsed deck. baseDir resolves relative image paths.
func Check(d *deck.Deck, baseDir string) []Issue {
	return CheckIn(d, baseDir, "")
}

// CheckIn is Check with image and theme paths confined to root (see safepath).
func CheckIn(d *deck.Deck, baseDir, root string) []Issue {
	var out []Issue
	add := func(s deck.Slide, rule string, sev Severity, msg string) {
		out = append(out, Issue{Slide: s.ID, Line: s.Line, Rule: rule, Severity: sev, Message: msg})
	}

	if _, err := theme.LoadIn(d.Meta.Theme, baseDir, root); err != nil {
		if d.Slidev && deck.SlidevTheme(d.Meta.Theme) {
			out = append(out, Issue{Line: 1, Rule: "slidev", Severity: Warning, Message: fmt.Sprintf("Slidev theme %q is not available in Peitho: the default theme is used", d.Meta.Theme)})
		} else {
			out = append(out, Issue{Line: 1, Rule: "theme", Severity: Error, Message: err.Error()})
		}
	}
	for _, s := range d.Slides {
		for _, c := range s.Compat {
			add(s, "slidev", Warning, c)
		}
	}

	known := map[string]bool{}
	for _, l := range theme.Layouts {
		known[l] = true
	}
	explicit := map[string]int{}

	for _, s := range d.Slides {
		if id, ok := s.Directives["id"]; ok {
			explicit[id]++
			if explicit[id] == 2 {
				add(s, "duplicate-id", Error, fmt.Sprintf("slide id %q is used more than once", id))
			}
		}
		if !known[s.Layout] {
			add(s, "layout", Error, fmt.Sprintf("unknown layout %q (known: %s)", s.Layout, strings.Join(theme.Layouts, ", ")))
		}
		if s.Layout == "image-right" && s.Directives["image"] == "" {
			add(s, "layout", Warning, "image-right layout needs an <!-- image: path --> directive")
		}

		refs := []string{}
		for _, m := range imageRe.FindAllStringSubmatch(s.Body, -1) {
			refs = append(refs, m[1])
		}
		for _, m := range htmlImgRe.FindAllStringSubmatch(s.Body, -1) {
			refs = append(refs, m[1])
			add(s, "raw-img", Warning, "raw <img> tags are not inlined: use Markdown image syntax")
		}
		if img := s.Directives["image"]; img != "" {
			refs = append(refs, img)
		}
		for _, r := range refs {
			switch {
			case strings.HasPrefix(r, "data:"):
			case strings.HasPrefix(r, "http://"), strings.HasPrefix(r, "https://"):
				add(s, "remote-image", Warning, fmt.Sprintf("%s is remote: the single-file HTML will need network access", r))
			default:
				p, err := safepath.Resolve(root, baseDir, r)
				if err != nil {
					add(s, "missing-image", Error, fmt.Sprintf("image %s: %v", r, err))
					continue
				}
				if _, err := safepath.Stat(root, p); err != nil {
					add(s, "missing-image", Error, fmt.Sprintf("image %s not found", r))
				}
			}
		}

		prose := commentRe.ReplaceAllString(fenceRe.ReplaceAllString(s.Body, ""), "")
		for _, m := range styleAttrRe.FindAllString(prose, -1) {
			if colorRe.MatchString(m) || fontRe.MatchString(m) {
				add(s, "hardcoded-style", Warning, "inline style sets a color or font: use the theme tokens or a brand override instead")
				break
			}
		}
		if styleTagRe.MatchString(prose) {
			add(s, "hardcoded-style", Warning, "<style> block in a slide: put styles in a theme")
		}
		if n := len(wordRe.FindAllString(prose, -1)); n > MaxWords {
			add(s, "too-dense", Warning, fmt.Sprintf("%d words on one slide (more than %d): consider splitting it", n, MaxWords))
		}
		if strings.TrimSpace(s.Body) == "" && s.Layout != "image-right" {
			add(s, "empty", Warning, "slide has no content")
		}
	}

	sort.SliceStable(out, func(i, j int) bool { return out[i].Line < out[j].Line })
	return out
}

// HasErrors reports whether any issue is an error.
func HasErrors(issues []Issue) bool {
	for _, i := range issues {
		if i.Severity == Error {
			return true
		}
	}
	return false
}
