// Package publish builds a deck from its source files, as the review server
// and the MCP server receive them, and collects a local deck folder.
package publish

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"

	"github.com/mmornati/peitho/internal/deck"
	"github.com/mmornati/peitho/internal/lint"
	"github.com/mmornati/peitho/internal/render"
	"github.com/mmornati/peitho/internal/store"
)

// Result of a build from source files.
type Result struct {
	Title    string
	Theme    string
	Slides   int
	HTML     []byte
	Issues   []lint.Issue
	Warnings []render.Warning
}

// Build writes the files to a temporary folder, lints and builds entry.
// Lint errors fail the build.
func Build(files map[string][]byte, entry string) (*Result, error) {
	entry, err := store.CleanPath(entry)
	if err != nil {
		return nil, err
	}
	if _, ok := files[entry]; !ok {
		return nil, fmt.Errorf("entry %s is not among the source files", entry)
	}
	dir, err := os.MkdirTemp("", "peitho-build-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	for name, data := range files {
		clean, err := store.CleanPath(name)
		if err != nil {
			return nil, err
		}
		// Writes go through an os.Root, so no entry can land outside dir.
		if err := root.MkdirAll(path.Dir(clean), 0o750); err != nil {
			return nil, err
		}
		if err := root.WriteFile(clean, data, 0o600); err != nil {
			return nil, err
		}
	}
	entryPath := filepath.Join(dir, filepath.FromSlash(entry))
	d, err := deck.Parse(files[entry])
	if err != nil {
		return nil, err
	}
	base := filepath.Dir(entryPath)
	issues := lint.CheckIn(d, base, dir)
	if lint.HasErrors(issues) {
		var msgs []string
		for _, i := range issues {
			if i.Severity == lint.Error {
				msgs = append(msgs, i.String())
			}
		}
		return nil, fmt.Errorf("lint errors:\n%s", strings.Join(msgs, "\n"))
	}
	res, err := render.Build(d, render.Options{BaseDir: base, Root: dir})
	if err != nil {
		return nil, err
	}
	return &Result{Title: d.Meta.Title, Theme: res.Theme, Slides: len(d.Slides), HTML: res.HTML, Issues: issues, Warnings: res.Warnings}, nil
}

// MaxFileSize is the largest file collected from a deck folder.
const MaxFileSize = 20 << 20

var skipDirs = map[string]bool{"dist": true, ".git": true, "node_modules": true, ".peitho": true, "theme-preview": true, "peitho-data": true}

// Collect reads a deck folder into a file map. It returns the files and the
// entry path (the deck file, relative to the folder).
func Collect(deckFile string) (map[string][]byte, string, error) {
	root := filepath.Dir(deckFile)
	entry := filepath.ToSlash(filepath.Base(deckFile))
	files := map[string][]byte{}
	var total int64
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p != root && (skipDirs[d.Name()] || strings.HasPrefix(d.Name(), ".")) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Size() > MaxFileSize {
			return nil
		}
		total += info.Size()
		if total > store.MaxSourceSize {
			return errors.New("deck folder is too large to publish (64 MB max)")
		}
		b, err := os.ReadFile(p) //nolint:gosec // walking the user's own deck folder
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = b
		return nil
	})
	if err != nil {
		return nil, "", err
	}
	if _, ok := files[entry]; !ok {
		return nil, "", fmt.Errorf("%s not found", deckFile)
	}
	return files, entry, nil
}

// Names returns the sorted file names of a file map.
func Names(files map[string][]byte) []string {
	out := make([]string, 0, len(files))
	for n := range files {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}
