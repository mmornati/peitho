// Package theme loads Peitho design systems (themes).
//
// A theme is a folder that contains:
//
//   - theme.yaml: name, description, optional parent theme ("extends") and the
//     syntax-highlighting style used for code blocks;
//   - tokens.json: design tokens in the W3C Design Tokens format, turned into
//     CSS custom properties (--pt-<group>-<name>);
//   - theme.css: the styles of the shared, named layouts;
//   - any asset referenced by the CSS (inlined at build time is up to the CSS).
//
// Built-in themes are embedded in the binary. A theme can also be loaded from
// a local folder by passing its path instead of a name.
package theme

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"

	"github.com/mmornati/peitho/internal/safepath"
)

//go:embed builtin
var builtinFS embed.FS

// Default is the theme used when a deck does not choose one.
const Default = "agora"

// Layouts lists the layouts every theme must support.
var Layouts = []string{"default", "cover", "section", "two-cols", "image-right", "quote", "big-number", "center"}

// Theme is a resolved theme, with its parents merged in.
type Theme struct {
	Name        string `yaml:"name"`
	Description string `yaml:"description"`
	Extends     string `yaml:"extends"`
	CodeStyle   string `yaml:"codeStyle"`
	Dark        bool   `yaml:"dark"`

	// Tokens maps CSS custom property names (without the leading "--") to values.
	Tokens map[string]string `yaml:"-"`
	// CSS is the concatenated stylesheet of the theme and its parents.
	CSS string `yaml:"-"`
}

// Info is a short description of an available theme.
type Info struct {
	Name        string
	Description string
}

// Builtins lists the embedded themes, sorted by name.
func Builtins() ([]Info, error) {
	entries, err := fs.ReadDir(builtinFS, "builtin")
	if err != nil {
		return nil, err
	}
	var out []Info
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		t, err := Load(e.Name(), "")
		if err != nil {
			return nil, err
		}
		out = append(out, Info{Name: t.Name, Description: t.Description})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// Load resolves a theme by built-in name or by folder path. Relative folder
// paths are resolved against baseDir.
func Load(ref, baseDir string) (*Theme, error) {
	return load(ref, baseDir, "", map[string]bool{})
}

// LoadIn is Load with theme folders confined to root (see safepath).
func LoadIn(ref, baseDir, root string) (*Theme, error) {
	return load(ref, baseDir, root, map[string]bool{})
}

func load(ref, baseDir, root string, seen map[string]bool) (*Theme, error) {
	if ref == "" {
		ref = Default
	}
	if seen[ref] {
		return nil, fmt.Errorf("theme %q extends itself", ref)
	}
	seen[ref] = true

	fsys, dir, err := locate(ref, baseDir, root)
	if err != nil {
		return nil, err
	}

	t := &Theme{}
	raw, err := fs.ReadFile(fsys, "theme.yaml")
	if err != nil {
		return nil, fmt.Errorf("theme %q: missing theme.yaml: %w", ref, err)
	}
	if err := yaml.Unmarshal(raw, t); err != nil {
		return nil, fmt.Errorf("theme %q: invalid theme.yaml: %w", ref, err)
	}
	if t.Name == "" {
		t.Name = filepath.Base(ref)
	}

	tokens := map[string]string{}
	css := ""
	if t.Extends != "" {
		parent, err := load(t.Extends, dir, root, seen)
		if err != nil {
			return nil, err
		}
		for k, v := range parent.Tokens {
			tokens[k] = v
		}
		css = parent.CSS + "\n"
		if t.CodeStyle == "" {
			t.CodeStyle = parent.CodeStyle
		}
	}

	if raw, err := fs.ReadFile(fsys, "tokens.json"); err == nil {
		own, err := FlattenTokens(raw)
		if err != nil {
			return nil, fmt.Errorf("theme %q: %w", ref, err)
		}
		for k, v := range own {
			tokens[k] = v
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	if raw, err := fs.ReadFile(fsys, "theme.css"); err == nil {
		css += string(raw)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}

	if t.CodeStyle == "" {
		t.CodeStyle = "github"
	}
	t.Tokens = tokens
	t.CSS = css
	return t, nil
}

func locate(ref, baseDir, root string) (fs.FS, string, error) {
	if !strings.ContainsAny(ref, `/\`) && !strings.HasPrefix(ref, ".") {
		sub, err := fs.Sub(builtinFS, "builtin/"+ref)
		if err == nil {
			if _, err := fs.Stat(sub, "theme.yaml"); err == nil {
				return sub, baseDir, nil
			}
		}
	}
	dir, err := safepath.Resolve(root, baseDir, ref)
	if err != nil {
		return nil, "", err
	}
	if st, err := safepath.Stat(root, dir); err == nil && st.IsDir() {
		fsys, err := safepath.DirFS(root, dir)
		if err != nil {
			return nil, "", err
		}
		return fsys, dir, nil
	}
	names := []string{}
	if infos, err := fs.ReadDir(builtinFS, "builtin"); err == nil {
		for _, i := range infos {
			names = append(names, i.Name())
		}
	}
	return nil, "", fmt.Errorf("unknown theme %q (built-in themes: %s, or a path to a theme folder)", ref, strings.Join(names, ", "))
}

// FlattenTokens turns a W3C Design Tokens document into CSS custom property
// names and values. Groups are joined with "-": {"color":{"primary":{"$value":"#000"}}}
// becomes "pt-color-primary": "#000". References such as "{color.primary}" are
// turned into var(--pt-color-primary).
func FlattenTokens(raw []byte) (map[string]string, error) {
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("invalid tokens.json: %w", err)
	}
	out := map[string]string{}
	var walk func(prefix []string, node map[string]any) error
	walk = func(prefix []string, node map[string]any) error {
		if v, ok := node["$value"]; ok {
			s, err := tokenValue(v)
			if err != nil {
				return fmt.Errorf("token %s: %w", strings.Join(prefix, "."), err)
			}
			out["pt-"+strings.Join(prefix, "-")] = s
			return nil
		}
		for k, child := range node {
			if strings.HasPrefix(k, "$") {
				continue
			}
			m, ok := child.(map[string]any)
			if !ok {
				return fmt.Errorf("token group %s: %q must be an object", strings.Join(prefix, "."), k)
			}
			if err := walk(append(append([]string{}, prefix...), k), m); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(nil, doc); err != nil {
		return nil, err
	}
	return out, nil
}

func tokenValue(v any) (string, error) {
	switch x := v.(type) {
	case string:
		if strings.HasPrefix(x, "{") && strings.HasSuffix(x, "}") {
			return "var(--pt-" + strings.ReplaceAll(x[1:len(x)-1], ".", "-") + ")", nil
		}
		return x, nil
	case float64:
		return fmt.Sprintf("%g", x), nil
	case []any:
		parts := make([]string, 0, len(x))
		for _, p := range x {
			s, err := tokenValue(p)
			if err != nil {
				return "", err
			}
			if strings.ContainsAny(s, " ") && !strings.HasPrefix(s, "var(") {
				s = `"` + s + `"`
			}
			parts = append(parts, s)
		}
		return strings.Join(parts, ", "), nil
	default:
		return "", fmt.Errorf("unsupported value type %T", v)
	}
}

// CSSVariables renders tokens as a :root block, sorted for stable output.
func CSSVariables(tokens map[string]string) string {
	keys := make([]string, 0, len(tokens))
	for k := range tokens {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(":root {\n")
	for _, k := range keys {
		fmt.Fprintf(&b, "  --%s: %s;\n", k, tokens[k])
	}
	b.WriteString("}\n")
	return b.String()
}
