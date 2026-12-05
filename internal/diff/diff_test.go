package diff

import (
	"os"
	"strings"
	"testing"

	"github.com/mmornati/peitho/internal/deck"
	"github.com/mmornati/peitho/internal/render"
)

func outline(t *testing.T, src string) []render.SlideOutline {
	t.Helper()
	d, err := deck.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	o, err := render.Outline(d)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

// demoV2 is the review of the demo deck that the website shows.
func demoV2(v1 string) string {
	return strings.NewReplacer(
		"La déesse grecque de la persuasion, et pourquoi elle donne son nom à un outil de slides", "La déesse grecque de la persuasion, et l’outil de slides qui porte son nom",
		"leviers, un seul objectif : convaincre", "**Ethos · Pathos · Logos**\n\nleviers, un seul objectif : convaincre",
		"Appuyez sur **C** pour ouvrir la revue et laisser un commentaire", "Appuyez sur **C** pour ouvrir la revue et laisser un commentaire\n\n**github.com/mmornati/peitho**",
	).Replace(v1)
}

func TestDemoReview(t *testing.T) {
	src, err := os.ReadFile("../../examples/demo/slides.md")
	if err != nil {
		t.Fatal(err)
	}
	v1, v2 := string(src), demoV2(string(src))
	slides, sum := Compare(outline(t, v1), outline(t, v2))
	if got := sum.Text(slides); got != "3 slides changed: cover, chiffre, fin" {
		t.Errorf("summary = %q", got)
	}
	if sum.SlidesChanged != 3 || sum.ElementsAdded != 2 || sum.ElementsChanged != 1 || sum.ElementsRemoved != 0 {
		t.Errorf("summary = %+v", sum)
	}
	byID := map[string]Slide{}
	for _, s := range slides {
		byID[s.ID] = s
	}
	if byID["qui"].Status != Same {
		t.Errorf("qui = %+v", byID["qui"])
	}

	// The cover subtitle is the same element, reworded.
	var cover Element
	for _, e := range byID["cover"].Elements {
		if e.ToSID == "cover.p1" {
			cover = e
		}
	}
	want := []Seg{{"=", "La déesse grecque de la persuasion, et "}, {"-", "pourquoi elle donne son nom à un outil de slides"}, {"+", "l’outil de slides qui porte son nom"}}
	if cover.Status != Modified || !equalSegs(cover.Words, want) {
		t.Errorf("cover.p1 = %+v", cover)
	}

	// A paragraph added above another one renumbers it without changing it.
	els := byID["chiffre"].Elements
	if len(els) != 3 {
		t.Fatalf("chiffre elements = %+v", els)
	}
	if els[1].Status != Added || els[1].ToSID != "chiffre.p1" || els[1].After != "Ethos · Pathos · Logos" {
		t.Errorf("added = %+v", els[1])
	}
	if els[2].Status != Moved || els[2].FromSID != "chiffre.p1" || els[2].ToSID != "chiffre.p2" {
		t.Errorf("renumbered = %+v", els[2])
	}
}

func TestSlidesAddedRemovedMoved(t *testing.T) {
	v1 := "# A\n\none\n\n---\n\n# B\n\ntwo\n\n---\n\n# C\n\nthree\n\n---\n\n# D\n\nfour\n"
	v2 := "# C\n\nthree\n\n---\n\n# A\n\none\n\n---\n\n# D\n\nfour\n\n---\n\n# E\n\nfive\n"
	slides, sum := Compare(outline(t, v1), outline(t, v2))
	var got []string
	for _, s := range slides {
		got = append(got, s.ID+":"+s.Status)
	}
	// Either a or c moved: both readings keep the most slides in order.
	if g := strings.Join(got, " "); g != "c:moved a:same b:removed d:same e:added" && g != "c:same a:moved b:removed d:same e:added" {
		t.Errorf("slides = %v", got)
	}
	if sum.SlidesAdded != 1 || sum.SlidesRemoved != 1 || sum.SlidesMoved != 1 {
		t.Errorf("summary = %+v", sum)
	}
}

func TestRenamedSlideMatchesByContent(t *testing.T) {
	v1 := "# Our results\n\n- revenue up 12%\n- costs down 3%\n- churn stable at 2%\n"
	v2 := "# Results of the year\n\n- revenue up 12%\n- costs down 3%\n- churn stable at 2%\n"
	slides, _ := Compare(outline(t, v1), outline(t, v2))
	if len(slides) != 1 || slides[0].Status != Modified || slides[0].FromID != "our-results" {
		t.Fatalf("slides = %+v", slides)
	}
}

func TestNotesAndLayout(t *testing.T) {
	v1 := "<!-- layout: center -->\n# A\n\n<!-- notes:\nsay hello\n-->\n"
	v2 := "<!-- layout: cover -->\n# A\n\n<!-- notes:\nsay goodbye\n-->\n"
	slides, _ := Compare(outline(t, v1), outline(t, v2))
	s := slides[0]
	if s.Status != Modified || s.FromLayout != "center" || s.ToLayout != "cover" || len(s.Notes) == 0 {
		t.Fatalf("slide = %+v", s)
	}
}

func TestWords(t *testing.T) {
	cases := []struct {
		a, b string
		want []Seg
	}{
		{"same text", "same text", []Seg{{"=", "same text"}}},
		{"", "new", []Seg{{"+", "new"}}},
		{"the quick fox", "the slow brown fox", []Seg{{"=", "the "}, {"-", "quick"}, {"+", "slow brown"}, {"=", " fox"}}},
		{"a b c d", "a x y d", []Seg{{"=", "a "}, {"-", "b c"}, {"+", "x y"}, {"=", " d"}}},
	}
	for _, c := range cases {
		if got := Words(c.a, c.b); !equalSegs(got, c.want) {
			t.Errorf("Words(%q, %q) = %+v, want %+v", c.a, c.b, got, c.want)
		}
	}
}

func TestLines(t *testing.T) {
	a := "1\n2\n3\n4\n5\n6\n7\n8\n9\n10\n11\n12\n13\n14\n15\n16\n17\n18\n19\n20\n"
	b := strings.Replace(strings.Replace(a, "2\n", "two\n", 1), "18\n", "18\n18b\n", 1)
	hunks := Lines(a, b, 3)
	if len(hunks) != 2 {
		t.Fatalf("hunks = %+v", hunks)
	}
	if hunks[0].Header() != "@@ -1,5 +1,5 @@" || hunks[1].Header() != "@@ -16,5 +16,6 @@" {
		t.Errorf("headers = %q, %q", hunks[0].Header(), hunks[1].Header())
	}
	u := Unified("a", "b", hunks)
	if !strings.Contains(u, "-2\n+two\n") || !strings.Contains(u, "+18b\n") {
		t.Errorf("unified:\n%s", u)
	}
	if Lines(a, a, 3) == nil || len(Lines(a, a, 3)) != 0 || Unified("a", "b", nil) != "" {
		t.Error("no change must give no hunk")
	}
	// Changes close to each other share one hunk.
	c := strings.Replace(strings.Replace(a, "5\n", "five\n", 1), "9\n", "nine\n", 1)
	if h := Lines(a, c, 3); len(h) != 1 {
		t.Errorf("close changes: %d hunks", len(h))
	}
	// Pure additions at the end and the start.
	if h := Lines("", "x\n", 3); len(h) != 1 || h[0].Header() != "@@ -0,0 +1,1 @@" {
		t.Errorf("from empty: %+v", h)
	}
}

func TestLCSFallback(t *testing.T) {
	// Past maxCells the middle is replaced as a whole, and still correct.
	n := 5000
	a, b := make([]string, n), make([]string, n)
	for i := range a {
		a[i], b[i] = "a"+strings.Repeat("x", i%7), "b"+strings.Repeat("y", i%5)
	}
	ops := lcs(a, b)
	dels, adds := 0, 0
	for _, o := range ops {
		switch o.kind {
		case '-':
			dels++
		case '+':
			adds++
		}
	}
	if dels != n || adds != n {
		t.Errorf("dels=%d adds=%d", dels, adds)
	}
}

func equalSegs(a, b []Seg) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
