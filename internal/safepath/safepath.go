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

// open returns an os.Root and p relative to it. The root is the given folder,
// or the root of the file system when it is empty (the local CLI, where
// decks may use any file of the author's machine). Every read goes through
// an os.Root, so a confined deck cannot escape its folder, even through
// symbolic links.
func open(root, p string) (*os.Root, string, error) {
	absP, err := filepath.Abs(p)
	if err != nil {
		return nil, "", err
	}
	if root == "" {
		root, err = fsRoot(absP)
		if err != nil {
			return nil, "", err
		}
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, "", err
	}
	rel, err := filepath.Rel(absRoot, absP)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", p, err)
	}
	r, err := os.OpenRoot(absRoot)
	if err != nil {
		return nil, "", err
	}
	return r, rel, nil
}

// ReadFile reads p, a path returned by Resolve with the same root.
func ReadFile(root, p string) ([]byte, error) {
	r, rel, err := open(root, p)
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	return r.ReadFile(rel)
}

// Stat stats p, a path returned by Resolve with the same root.
func Stat(root, p string) (fs.FileInfo, error) {
	r, rel, err := open(root, p)
	if err != nil {
		return nil, err
	}
	defer func() { _ = r.Close() }()
	return r.Stat(rel)
}

// DirFS returns the folder p, a path returned by Resolve with the same root.
func DirFS(root, p string) (fs.FS, error) {
	r, rel, err := open(root, p)
	if err != nil {
		return nil, err
	}
	if rel == "." {
		return r.FS(), nil
	}
	return fs.Sub(r.FS(), filepath.ToSlash(rel))
}

// fsRoot returns the root of the file system that holds the absolute path p:
// "/" on Unix, the drive ("C:\\") on Windows. It is built from constants
// rather than from p.
func fsRoot(p string) (string, error) {
	vol := filepath.VolumeName(p)
	if vol == "" {
		return string(filepath.Separator), nil
	}
	for c := 'A'; c <= 'Z'; c++ {
		drive := string(c) + ":"
		if strings.EqualFold(vol, drive) {
			return drive + string(filepath.Separator), nil
		}
	}
	return "", fmt.Errorf("%s: network paths are not supported", p)
}
