package safepath

import (
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestResolve(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "talk")
	ok := []string{"img/a.png", "./a.png", "a..b.png"}
	for _, r := range ok {
		if _, err := Resolve(root, base, r); err != nil {
			t.Errorf("%s: unexpected error %v", r, err)
		}
	}
	bad := []string{"../../etc/passwd", "../x.png", "/etc/passwd", "img/../../x"}
	for _, r := range bad {
		if _, err := Resolve(root, base, r); err == nil {
			t.Errorf("%s: expected an error", r)
		}
	}
	abs := filepath.Join(root, "x.png")
	if p, err := Resolve("", base, abs); err != nil || p != abs {
		t.Errorf("no root: got %q %v", p, err)
	}
	if _, err := Resolve(root, base, "../shared/logo.png"); err == nil {
		t.Error("expected parent folder to be refused")
	}
}

func TestReadOutsideRootIsRefused(t *testing.T) {
	outer := t.TempDir()
	root := filepath.Join(outer, "deck")
	if err := os.MkdirAll(root, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(outer, "secret.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "ok.txt"), []byte("ok"), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, err := ReadFile(root, filepath.Join(root, "ok.txt")); err != nil || string(b) != "ok" {
		t.Fatalf("got %q %v", b, err)
	}
	if _, err := ReadFile(root, filepath.Join(outer, "secret.txt")); err == nil {
		t.Fatal("read outside the root should fail")
	}
	// Without a root, any file of the machine can be read (local CLI).
	if b, err := ReadFile("", filepath.Join(outer, "secret.txt")); err != nil || string(b) != "x" {
		t.Fatalf("got %q %v", b, err)
	}
	if fsys, err := DirFS("", outer); err != nil {
		t.Fatal(err)
	} else if _, err := fs.Stat(fsys, "deck/ok.txt"); err != nil {
		t.Fatal(err)
	}
}
