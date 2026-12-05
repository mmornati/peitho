package safepath

import (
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
