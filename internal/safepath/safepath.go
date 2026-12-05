// Package safepath resolves file references found in a deck (images, theme
// folders) and, when a root is set, refuses any that point outside it. The
// review server sets the root to the uploaded source folder, so a published
// deck can never read files from the server's disk.
package safepath

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Resolve joins ref to baseDir. With a non-empty root, absolute references
// and references that leave root are rejected.
func Resolve(root, baseDir, ref string) (string, error) {
	ref = filepath.FromSlash(ref)
	if root == "" {
		if filepath.IsAbs(ref) {
			return ref, nil
		}
		return filepath.Join(baseDir, ref), nil
	}
	if filepath.IsAbs(ref) || filepath.VolumeName(ref) != "" || strings.HasPrefix(ref, string(filepath.Separator)) {
		return "", fmt.Errorf("%s: absolute paths are not allowed here", ref)
	}
	if strings.Contains(ref, "..") {
		for _, seg := range strings.Split(filepath.ToSlash(ref), "/") {
			if seg == ".." {
				return "", fmt.Errorf("%s: paths outside the deck folder are not allowed here", ref)
			}
		}
	}
	p := filepath.Join(baseDir, ref)
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	absP, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(absRoot, absP)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", fmt.Errorf("%s: paths outside the deck folder are not allowed here", ref)
	}
	return absP, nil
}

// open returns root opened as an os.Root and p relative to it. Reads through
// an os.Root cannot escape it, even through symbolic links.
func open(root, p string) (*os.Root, string, error) {
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, "", err
	}
	rel, err := filepath.Rel(absRoot, p)
	if err != nil {
		return nil, "", err
	}
	r, err := os.OpenRoot(absRoot)
	if err != nil {
		return nil, "", err
	}
	return r, rel, nil
}

// ReadFile reads p, a path returned by Resolve with the same root.
func ReadFile(root, p string) ([]byte, error) {
	if root == "" {
		return os.ReadFile(p) //nolint:gosec // local CLI: reading the author's own files is the point
	}
	r, rel, err := open(root, p)
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	return r.ReadFile(rel)
}

// Stat stats p, a path returned by Resolve with the same root.
func Stat(root, p string) (fs.FileInfo, error) {
	if root == "" {
		return os.Stat(p)
	}
	r, rel, err := open(root, p)
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	return r.Stat(rel)
}

// DirFS returns the folder p, a path returned by Resolve with the same root.
func DirFS(root, p string) (fs.FS, error) {
	if root == "" {
		return os.DirFS(p), nil
	}
	r, rel, err := open(root, p)
	if err != nil {
		return nil, err
	}
	if rel == "." {
		return r.FS(), nil
	}
	return fs.Sub(r.FS(), filepath.ToSlash(rel))
}
