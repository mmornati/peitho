package deck

import (
	"fmt"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v3"
)

// Slidev compatibility: a deck written for Slidev (https://sli.dev) is read
// as it is. Its per-slide frontmatter blocks become directives, its layouts
// are mapped to Peitho's, the comment at the end of a slide becomes the
// speaker notes, and what Peitho cannot show is reported in Slide.Compat.

// slidevKeys are the per-slide frontmatter keys of Slidev. A block made only
// of "key: value" lines with these keys, between two "---" lines, is the
// frontmatter of the next slide, not a slide.
var slidevKeys = map[string]bool{
	"layout": true, "class": true, "image": true, "background": true, "backgroundSize": true,
	"hide": true, "disabled": true, "hideInToc": true, "level": true, "title": true,
	"transition": true, "clicks": true, "clicksStart": true, "preload": true, "routeAlias": true,
	"src": true, "zoom": true, "dragPos": true, "id": true, "url": true, "color": true, "dir": true,
	"layoutClass": true, "lang": true, "mdc": true,
}

// slidevHeadKeys only exist in a Slidev headmatter: one of them marks the deck
// as a Slidev deck.
var slidevHeadKeys = []string{
	"highlighter", "drawings", "transition", "mdc", "info", "colorSchema", "aspectRatio",
	"canvasWidth", "routerMode", "fonts", "favicon", "download", "exportFilename", "lineNumbers",
	"monaco", "addons", "seoMeta", "background", "hideInToc", "themeConfig", "selectable",
	"record", "presenter", "remoteAssets", "defaults", "htmlAttrs", "class", "layout", "format",
}

// SlidevLayouts maps Slidev's built-in layouts to Peitho's.
var SlidevLayouts = map[string]string{
	"default": "default", "center": "center", "cover": "cover", "intro": "cover",
	"end": "center", "statement": "center", "fact": "big-number", "quote": "quote",
	"section": "section", "two-cols": "two-cols", "two-cols-header": "two-cols",
	"image-right": "image-right", "image-left": "image-right", "image": "image-right",
	"full": "default", "none": "default", "iframe": "default", "iframe-left": "default", "iframe-right": "default",
}

var (
	frontmatterLineRe = regexp.MustCompile(`^([A-Za-z][\w-]*)\s*:(\s.*)?$`)
	slotRe            = regexp.MustCompile(`(?m)^::(left|default)::\s*$\n?`)
	trailingCommentRe = regexp.MustCompile(`(?s)\n?<!--(.*?)-->\s*$`)
	vueTagRe          = regexp.MustCompile(`<([A-Z][A-Za-z0-9]*|v-[a-z-]+)[\s>/]`)
	vueAttrRe         = regexp.MustCompile(`\sv-(click|after|motion|mark|drag|if|for|show|bind|on)\b|\s:[a-zA-Z-]+="`)
)

// slideFrontmatter reports whether a chunk is a Slidev per-slide frontmatter
// block and returns its values.
func slideFrontmatter(text string) (map[string]any, bool) {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) == 0 || lines[0] == "" {
		return nil, false
	}
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "#") || strings.HasPrefix(l, " ") || strings.HasPrefix(l, "\t") || strings.HasPrefix(t, "- ") {
			continue // blank, YAML comment, nested value
		}
		m := frontmatterLineRe.FindStringSubmatch(l)
		if m == nil || !slidevKeys[m[1]] {
			return nil, false
		}
	}
	var fm map[string]any
	if err := yaml.Unmarshal([]byte(text), &fm); err != nil || len(fm) == 0 {
		return nil, false
	}
	return fm, true
}

// isSlidevHead reports whether the headmatter uses keys that only Slidev knows.
func isSlidevHead(raw string) bool {
	var m map[string]any
	if yaml.Unmarshal([]byte(raw), &m) != nil {
		return false
	}
	if f, ok := m["format"].(string); ok {
		return strings.EqualFold(f, "slidev")
	}
	for _, k := range slidevHeadKeys {
		if _, ok := m[k]; ok {
			return true
		}
	}
	return false
}

// headSlideValues are the headmatter values Slidev applies to the first slide.
func headSlideValues(raw string) map[string]any {
	var m map[string]any
	if yaml.Unmarshal([]byte(raw), &m) != nil {
		return nil
	}
	out := map[string]any{}
	for _, k := range []string{"layout", "class", "image", "background"} {
		if v, ok := m[k]; ok {
			out[k] = v
		}
	}
	return out
}

// applySlidev turns a Slidev slide (its frontmatter values, if any) into a
// Peitho slide.
func applySlidev(s *Slide, fm map[string]any) {
	str := func(k string) string {
		v, ok := fm[k]
		if !ok || v == nil {
			return ""
		}
		return strings.TrimSpace(fmt.Sprint(v))
	}
	keys := make([]string, 0, len(fm))
	for k := range fm {
		keys = append(keys, k)
	}
	for _, k := range keys {
		s.Directives[strings.ToLower(k)] = str(k)
	}
	if l := str("layout"); l != "" {
		mapped, ok := SlidevLayouts[l]
		switch {
		case !ok:
			s.Layout = l // a theme layout: Build warns if Peitho does not have it
		default:
			if mapped != l {
				s.Compat = append(s.Compat, fmt.Sprintf("Slidev layout %q is shown with Peitho's %q", l, mapped))
			}
			s.Layout = mapped
		}
	}
	if c := str("class"); c != "" {
		s.Class = c
	}
	img := str("image")
	if img == "" && (s.Layout == "image-right") {
		img = str("background")
	}
	if img != "" {
		// Slidev serves "/x.png" from the public folder.
		if strings.HasPrefix(img, "/") && !strings.HasPrefix(img, "//") {
			img = "public" + img
		}
		s.Directives["image"] = img
	} else if str("background") != "" {
		s.Compat = append(s.Compat, "Slidev 'background' is not shown")
	}
	if id := str("id"); id != "" && idRe.MatchString(id) {
		s.ID = id
	}
	if str("src") != "" {
		s.Compat = append(s.Compat, "Slidev 'src' imports are not supported: paste the slides in this file")
	}
	for _, k := range []string{"transition", "clicks", "zoom", "dragPos"} {
		if str(k) != "" {
			s.Compat = append(s.Compat, fmt.Sprintf("Slidev '%s' is ignored", k))
		}
	}
	if s.Layout == "two-cols" {
		s.Body = strings.TrimSpace(slotRe.ReplaceAllString(s.Body, ""))
	}
}

// slidevNotes takes the comment at the very end of a slide as its notes.
func slidevNotes(s *Slide) {
	if s.Notes != "" {
		return
	}
	m := trailingCommentRe.FindStringSubmatchIndex(s.Body)
	if m == nil {
		return
	}
	note := strings.TrimSpace(s.Body[m[2]:m[3]])
	if directiveRe.MatchString("<!--" + s.Body[m[2]:m[3]] + "-->") {
		return // a directive, not a note
	}
	s.Notes = note
	s.Body = strings.TrimSpace(s.Body[:m[0]])
}

// slidevFeatures lists Vue components and directives that Peitho shows as
// plain HTML.
func slidevFeatures(s *Slide) {
	seen := map[string]bool{}
	for _, m := range vueTagRe.FindAllStringSubmatch(s.Body, -1) {
		if !seen[m[1]] {
			seen[m[1]] = true
			s.Compat = append(s.Compat, fmt.Sprintf("Vue component <%s> is not rendered", m[1]))
		}
	}
	if m := vueAttrRe.FindString(s.Body); m != "" {
		s.Compat = append(s.Compat, fmt.Sprintf("Vue attribute %q is ignored (no click animations in Peitho)", strings.TrimSpace(strings.TrimSuffix(m, "=\""))))
	}
}

// SlidevTheme reports whether a theme reference is a Slidev theme name (such
// as "seriph" or "@org/slidev-theme-x"), which a Slidev deck may name and
// Peitho replaces with its default theme, rather than a path to a theme.
func SlidevTheme(ref string) bool {
	if ref == "" || strings.HasPrefix(ref, ".") || strings.HasPrefix(ref, "/") {
		return false
	}
	if strings.HasPrefix(ref, "@") {
		return true
	}
	return !strings.ContainsAny(ref, `/\`)
}

// Markdown writes the deck in Peitho's own format: directives in HTML
// comments, notes in a "notes:" comment. It is how "peitho convert" moves a
// Slidev deck to Peitho for good.
func (d *Deck) Markdown() (string, error) {
	meta := d.Meta
	if d.Slidev && SlidevTheme(meta.Theme) && !builtinTheme(meta.Theme) {
		meta.Theme = ""
	}
	var b strings.Builder
	head, err := yaml.Marshal(meta)
	if err != nil {
		return "", err
	}
	if h := strings.TrimSpace(string(head)); h != "" && h != "{}" {
		b.WriteString("---\n" + h + "\n---\n\n")
	}
	for i, s := range d.Slides {
		if i > 0 {
			b.WriteString("\n---\n\n")
		}
		var dirs []string
		if s.Layout != "" && s.Layout != DefaultLayout {
			dirs = append(dirs, "<!-- layout: "+s.Layout+" -->")
		}
		if s.Class != "" {
			dirs = append(dirs, "<!-- class: "+s.Class+" -->")
		}
		if img := s.Directives["image"]; img != "" {
			dirs = append(dirs, "<!-- image: "+img+" -->")
		}
		if id := s.Directives["id"]; id != "" && id == s.ID {
			dirs = append(dirs, "<!-- id: "+id+" -->")
		}
		if len(dirs) > 0 {
			b.WriteString(strings.Join(dirs, "\n") + "\n\n")
		}
		b.WriteString(s.Body + "\n")
		if s.Notes != "" {
			b.WriteString("\n<!-- notes:\n" + s.Notes + "\n-->\n")
		}
	}
	return b.String(), nil
}

// builtinTheme is the list of themes shipped with Peitho (kept here to avoid
// importing the theme package).
func builtinTheme(name string) bool {
	switch name {
	case "agora", "nyx", "fresco":
		return true
	}
	return false
}
