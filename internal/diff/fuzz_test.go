package diff

import (
	"strings"
	"testing"
)

// The word diff must give back both texts: "=" and "-" runs make the old one,
// "=" and "+" runs the new one.
func FuzzWords(f *testing.F) {
	f.Add("the quick fox", "the slow brown fox")
	f.Add("La déesse grecque, et pourquoi", "La déesse grecque, et l’outil")
	f.Add("", "a\nb")
	f.Fuzz(func(t *testing.T, a, b string) {
		var oldText, newText strings.Builder
		for _, s := range Words(a, b) {
			switch s.Op {
			case "=":
				oldText.WriteString(s.Text)
				newText.WriteString(s.Text)
			case "-":
				oldText.WriteString(s.Text)
			case "+":
				newText.WriteString(s.Text)
			default:
				t.Fatalf("unknown op %q", s.Op)
			}
		}
		// Tokens cover every character of valid UTF-8 input.
		if strings.ToValidUTF8(a, "") == a && oldText.String() != a {
			t.Errorf("old text %q != %q", oldText.String(), a)
		}
		if strings.ToValidUTF8(b, "") == b && newText.String() != b {
			t.Errorf("new text %q != %q", newText.String(), b)
		}
	})
}

// Every line of both texts appears in the hunks exactly where the line
// numbers say, and the hunk headers count them right.
func FuzzLines(f *testing.F) {
	f.Add("a\nb\nc\n", "a\nx\nc\n")
	f.Add("", "x\n")
	f.Add("1\n2\n3\n4\n5\n6\n7\n8\n9\n", "0\n1\n2\n3\n5\n6\n7\n8\n9\n10\n")
	f.Fuzz(func(t *testing.T, a, b string) {
		la, lb := splitLines(a), splitLines(b)
		for _, h := range Lines(a, b, 3) {
			from, to := 0, 0
			for _, l := range h.Lines {
				if l.Op != "+" {
					if l.From < 1 || l.From > len(la) || la[l.From-1] != l.Text {
						t.Fatalf("old line %d is not %q", l.From, l.Text)
					}
					from++
				}
				if l.Op != "-" {
					if l.To < 1 || l.To > len(lb) || lb[l.To-1] != l.Text {
						t.Fatalf("new line %d is not %q", l.To, l.Text)
					}
					to++
				}
			}
			if from != h.FromCount || to != h.ToCount {
				t.Fatalf("header %s for %d/%d lines", h.Header(), from, to)
			}
		}
	})
}
