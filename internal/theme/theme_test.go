package theme

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestBuiltinsHaveRequiredTokens(t *testing.T) {
	infos, err := Builtins()
	if err != nil {
		t.Fatal(err)
	}
	if len(infos) < 3 {
		t.Fatalf("want at least 3 built-in themes, got %d", len(infos))
	}
	required := []string{
		"pt-color-bg", "pt-color-text", "pt-color-primary", "pt-color-muted", "pt-color-border", "pt-color-code-bg",
		"pt-font-heading", "pt-font-body", "pt-font-mono",
		"pt-size-base", "pt-size-h1", "pt-size-h2", "pt-size-h3", "pt-size-cover", "pt-size-quote", "pt-size-number", "pt-size-code",
		"pt-space-slide-x", "pt-space-slide-y", "pt-space-gap", "pt-radius-md",
	}
	for _, i := range infos {
		th, err := Load(i.Name, "")
		if err != nil {
			t.Fatalf("%s: %v", i.Name, err)
		}
		if th.Description == "" {
			t.Errorf("%s: missing description", i.Name)
		}
		for _, k := range required {
			if th.Tokens[k] == "" {
				t.Errorf("%s: missing token %s", i.Name, k)
			}
		}
		if th.CSS == "" {
			t.Errorf("%s: empty theme.css", i.Name)
		}
	}
}

func TestDefaultTheme(t *testing.T) {
	th, err := Load("", "")
	if err != nil {
		t.Fatal(err)
	}
	if th.Name != Default {
		t.Errorf("default theme = %s", th.Name)
	}
}

func TestUnknownTheme(t *testing.T) {
	_, err := Load("does-not-exist", t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "agora") {
		t.Fatalf("expected an error listing built-in themes, got %v", err)
	}
}

func TestLocalThemeExtendsBuiltin(t *testing.T) {
	dir := t.TempDir()
	mine := filepath.Join(dir, "mine")
	if err := os.MkdirAll(mine, 0o755); err != nil {
		t.Fatal(err)
	}
	write := func(name, content string) {
		if err := os.WriteFile(filepath.Join(mine, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("theme.yaml", "name: mine\ndescription: test\nextends: nyx\n")
	write("tokens.json", `{"color":{"primary":{"$value":"#123456"},"link":{"$value":"{color.primary}"}}}`)
	write("theme.css", ".mine{}")

	th, err := Load("./mine", dir)
	if err != nil {
		t.Fatal(err)
	}
	if th.Tokens["pt-color-primary"] != "#123456" {
		t.Errorf("override not applied: %s", th.Tokens["pt-color-primary"])
	}
	if th.Tokens["pt-color-bg"] == "" {
		t.Error("parent tokens not inherited")
	}
	if th.Tokens["pt-color-link"] != "var(--pt-color-primary)" {
		t.Errorf("reference not resolved: %s", th.Tokens["pt-color-link"])
	}
	if !strings.Contains(th.CSS, ".mine{}") || !strings.Contains(th.CSS, "Nyx") {
		t.Error("css not concatenated with the parent's")
	}
	if th.CodeStyle != "dracula" {
		t.Errorf("code style not inherited: %s", th.CodeStyle)
	}
}

func TestExtendsCycle(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a")
	_ = os.MkdirAll(a, 0o755)
	_ = os.WriteFile(filepath.Join(a, "theme.yaml"), []byte("name: a\nextends: ./a\n"), 0o644)
	if _, err := Load("./a", dir); err == nil {
		t.Fatal("expected a cycle error")
	}
}

func TestFlattenTokens(t *testing.T) {
	got, err := FlattenTokens([]byte(`{
	  "font": {"$type": "fontFamily", "body": {"$value": ["Source Sans 3", "Arial", "sans-serif"]}},
	  "size": {"base": {"$value": "30px"}, "weight": {"$value": 600}}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	if got["pt-font-body"] != `"Source Sans 3", Arial, sans-serif` {
		t.Errorf("font = %s", got["pt-font-body"])
	}
	if got["pt-size-base"] != "30px" || got["pt-size-weight"] != "600" {
		t.Errorf("got %v", got)
	}
	if _, err := FlattenTokens([]byte(`{"a": 1}`)); err == nil {
		t.Error("expected an error for a non-object group")
	}
	if _, err := FlattenTokens([]byte(`{`)); err == nil {
		t.Error("expected an error for invalid JSON")
	}
}

func TestCSSVariablesSorted(t *testing.T) {
	css := CSSVariables(map[string]string{"pt-b": "2", "pt-a": "1"})
	if strings.Index(css, "--pt-a") > strings.Index(css, "--pt-b") {
		t.Errorf("not sorted: %s", css)
	}
}
