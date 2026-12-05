// Package scaffold creates a new deck folder.
package scaffold

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

//go:embed template
var templateFS embed.FS

// ErrNotEmpty is returned when the target folder already holds a deck.
var ErrNotEmpty = errors.New("target folder already contains slides.md")

// New writes a starter deck in dir using the given theme name.
// It returns the list of files written.
func New(dir, themeName string) ([]string, error) {
	if _, err := os.Stat(filepath.Join(dir, "slides.md")); err == nil {
		return nil, ErrNotEmpty
	}
	var written []string
	err := fs.WalkDir(templateFS, "template", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel := strings.TrimPrefix(strings.TrimPrefix(p, "template"), "/")
		target := filepath.Join(dir, filepath.FromSlash(rel))
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := templateFS.ReadFile(p)
		if err != nil {
			return err
		}
		if rel == "slides.md" {
			data = []byte(strings.ReplaceAll(string(data), "{{THEME}}", themeName))
		}
		if err := os.WriteFile(target, data, 0o644); err != nil { //nolint:gosec // deck files are meant to be readable
			return fmt.Errorf("write %s: %w", target, err)
		}
		written = append(written, target)
		return nil
	})
	return written, err
}
