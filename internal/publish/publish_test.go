package publish

import (
	"strings"
	"testing"
)

func TestBuildRefusesFilesOutsideTheSource(t *testing.T) {
	cases := map[string]string{
		"image":    "---\ntitle: T\n---\n\n# A\n\n![x](../../../../etc/hosts)\n",
		"absolute": "---\ntitle: T\n---\n\n# A\n\n![x](/etc/hosts)\n",
		"theme":    "---\ntitle: T\ntheme: ../../..\n---\n\n# A\n",
	}
	for name, src := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Build(map[string][]byte{"slides.md": []byte(src)}, "slides.md")
			if err == nil {
				t.Fatal("expected the build to fail")
			}
			if !strings.Contains(err.Error(), "not allowed") {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestBuildInlinesLocalImages(t *testing.T) {
	files := map[string][]byte{
		"slides.md":    []byte("---\ntitle: T\n---\n\n# A\n\n![x](assets/a.svg)\n"),
		"assets/a.svg": []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`),
	}
	res, err := Build(files, "slides.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(res.HTML), "data:image/svg+xml;base64,") {
		t.Fatal("image was not inlined")
	}
}
