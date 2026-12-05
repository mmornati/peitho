package diff

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

type op struct {
	kind byte // '=', '-', '+'
	a, b int  // index in a (for '=' and '-') and in b (for '=' and '+')
}

// maxCells bounds the LCS table; past it the middle part is shown as replaced.
const maxCells = 16 << 20

// lcs returns the edit script that turns a into b, keeping the longest common
// subsequence.
func lcs(a, b []string) []op {
	var out []op
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		out = append(out, op{'=', pre, pre})
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	ma, mb := a[pre:len(a)-suf], b[pre:len(b)-suf]
	n, m := len(ma), len(mb)
	switch {
	case n == 0 || m == 0 || (n+1)*(m+1) > maxCells:
		for i := range ma {
			out = append(out, op{'-', pre + i, 0})
		}
		for j := range mb {
			out = append(out, op{'+', 0, pre + j})
		}
	default:
		// t[i][j] is the LCS length of ma[i:] and mb[j:].
		t := make([]int32, (n+1)*(m+1))
		w := m + 1
		for i := n - 1; i >= 0; i-- {
			for j := m - 1; j >= 0; j-- {
				if ma[i] == mb[j] {
					t[i*w+j] = t[(i+1)*w+j+1] + 1
				} else {
					t[i*w+j] = max(t[(i+1)*w+j], t[i*w+j+1])
				}
			}
		}
		i, j := 0, 0
		for i < n && j < m {
			switch {
			case ma[i] == mb[j]:
				out = append(out, op{'=', pre + i, pre + j})
				i++
				j++
			case t[(i+1)*w+j] >= t[i*w+j+1]:
				out = append(out, op{'-', pre + i, 0})
				i++
			default:
				out = append(out, op{'+', 0, pre + j})
				j++
			}
		}
		for ; i < n; i++ {
			out = append(out, op{'-', pre + i, 0})
		}
		for ; j < m; j++ {
			out = append(out, op{'+', 0, pre + j})
		}
	}
	for k := 0; k < suf; k++ {
		out = append(out, op{'=', len(a) - suf + k, len(b) - suf + k})
	}
	return out
}

var tokenRe = regexp.MustCompile(`\s+|[\p{L}\p{N}_’'-]+|[^\s\p{L}\p{N}_]`)

// Words is the word-level diff of two texts. Inside a run of changes, the
// removed words come first, then the added ones.
func Words(a, b string) []Seg {
	ta, tb := tokenRe.FindAllString(a, -1), tokenRe.FindAllString(b, -1)
	var raw []Seg
	for _, o := range lcs(ta, tb) {
		switch o.kind {
		case '=':
			raw = append(raw, Seg{"=", ta[o.a]})
		case '-':
			raw = append(raw, Seg{"-", ta[o.a]})
		case '+':
			raw = append(raw, Seg{"+", tb[o.b]})
		}
	}
	// A lone space between two changes belongs to the change: "a b" -> "c d"
	// reads better as one replacement than as two.
	for i := 1; i < len(raw)-1; i++ {
		if raw[i].Op == "=" && strings.TrimSpace(raw[i].Text) == "" && raw[i-1].Op != "=" && raw[i+1].Op != "=" {
			raw[i].Op = "~"
		}
	}
	var out []Seg
	var del, ins strings.Builder
	flush := func() {
		if del.Len() > 0 {
			out = append(out, Seg{"-", del.String()})
		}
		if ins.Len() > 0 {
			out = append(out, Seg{"+", ins.String()})
		}
		del.Reset()
		ins.Reset()
	}
	for _, s := range raw {
		switch s.Op {
		case "=":
			flush()
			if n := len(out); n > 0 && out[n-1].Op == "=" {
				out[n-1].Text += s.Text
			} else {
				out = append(out, s)
			}
		case "-":
			del.WriteString(s.Text)
		case "+":
			ins.WriteString(s.Text)
		case "~":
			del.WriteString(s.Text)
			ins.WriteString(s.Text)
		}
	}
	flush()
	if out == nil {
		out = []Seg{}
	}
	return out
}

// similarity is the share of words two texts have in common (Dice), from 0 to 1.
func similarity(a, b string) float64 {
	wa, wb := wordsOf(a), wordsOf(b)
	if len(wa) == 0 && len(wb) == 0 {
		return 1
	}
	count := map[string]int{}
	for _, w := range wa {
		count[w]++
	}
	common := 0
	for _, w := range wb {
		if count[w] > 0 {
			count[w]--
			common++
		}
	}
	return 2 * float64(common) / float64(len(wa)+len(wb))
}

func wordsOf(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
}

// Line is one line of a unified diff.
type Line struct {
	Op   string `json:"op"`             // " ", "-" or "+"
	From int    `json:"from,omitempty"` // 1-based line in the old text
	To   int    `json:"to,omitempty"`   // 1-based line in the new text
	Text string `json:"text"`
}

// Hunk is a group of changed lines with their context.
type Hunk struct {
	FromLine  int    `json:"fromLine"`
	FromCount int    `json:"fromCount"`
	ToLine    int    `json:"toLine"`
	ToCount   int    `json:"toCount"`
	Lines     []Line `json:"lines"`
	// Slide is the id of the slide the first changed line belongs to, when known.
	Slide string `json:"slide,omitempty"`
}

// Header is the "@@ -a,b +c,d @@" line of the hunk.
func (h Hunk) Header() string {
	return fmt.Sprintf("@@ -%d,%d +%d,%d @@", h.FromLine, h.FromCount, h.ToLine, h.ToCount)
}

// Lines diffs two texts line by line, with context lines around each change.
func Lines(a, b string, context int) []Hunk {
	la, lb := splitLines(a), splitLines(b)
	ops := lcs(la, lb)
	var all []Line
	for _, o := range ops {
		switch o.kind {
		case '=':
			all = append(all, Line{" ", o.a + 1, o.b + 1, la[o.a]})
		case '-':
			all = append(all, Line{"-", o.a + 1, 0, la[o.a]})
		case '+':
			all = append(all, Line{"+", 0, o.b + 1, lb[o.b]})
		}
	}
	var hunks []Hunk
	for i := 0; i < len(all); {
		if all[i].Op == " " {
			i++
			continue
		}
		start := max(0, i-context)
		end := i
		// Extend while the next change is close enough to share context.
		for end < len(all) {
			if all[end].Op != " " {
				end++
				continue
			}
			k := end
			for k < len(all) && all[k].Op == " " {
				k++
			}
			if k < len(all) && k-end <= 2*context {
				end = k
				continue
			}
			end = min(len(all), end+context)
			break
		}
		hunks = append(hunks, newHunk(all[start:end], all, start))
		i = end
	}
	if hunks == nil {
		hunks = []Hunk{}
	}
	return hunks
}

func newHunk(lines, all []Line, start int) Hunk {
	h := Hunk{Lines: append([]Line(nil), lines...)}
	// The start lines: the first line that has a number on each side, else
	// the line before the hunk on that side.
	fromAt, toAt := 0, 0
	for k := start - 1; k >= 0 && (fromAt == 0 || toAt == 0); k-- {
		if fromAt == 0 && all[k].From > 0 {
			fromAt = all[k].From
		}
		if toAt == 0 && all[k].To > 0 {
			toAt = all[k].To
		}
	}
	h.FromLine, h.ToLine = fromAt+1, toAt+1
	for _, l := range lines {
		if l.Op != "+" {
			h.FromCount++
		}
		if l.Op != "-" {
			h.ToCount++
		}
	}
	if h.FromCount == 0 {
		h.FromLine--
	}
	if h.ToCount == 0 {
		h.ToLine--
	}
	return h
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Split(strings.TrimSuffix(s, "\n"), "\n")
}

// Unified renders hunks as a git-style unified diff.
func Unified(fromName, toName string, hunks []Hunk) string {
	if len(hunks) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "--- %s\n+++ %s\n", fromName, toName)
	for _, h := range hunks {
		b.WriteString(h.Header())
		if h.Slide != "" {
			b.WriteString(" slide " + h.Slide)
		}
		b.WriteByte('\n')
		for _, l := range h.Lines {
			b.WriteString(l.Op + l.Text + "\n")
		}
	}
	return b.String()
}
