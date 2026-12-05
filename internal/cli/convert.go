package cli

import (
	"fmt"
	"io"
)

// cmdConvert rewrites a deck (typically a Slidev one) in Peitho's own format.
func cmdConvert(args []string, stdout, stderr io.Writer) error {
	fs := newFlags("convert")
	out := fs.String("o", "", "output file (default: standard output)")
	pos, err := parse(fs, args)
	if err != nil {
		return usageError(err.Error())
	}
	if len(pos) != 1 {
		return usageError("convert needs exactly one deck file")
	}
	d, _, err := load(pos[0])
	if err != nil {
		return err
	}
	md, err := d.Markdown()
	if err != nil {
		return err
	}
	for _, s := range d.Slides {
		for _, c := range s.Compat {
			fmt.Fprintf(stderr, "slide %q: %s\n", s.ID, c)
		}
	}
	if *out == "" {
		_, err := io.WriteString(stdout, md)
		return err
	}
	if err := writeFile(*out, []byte(md)); err != nil {
		return err
	}
	from := "Peitho"
	if d.Slidev {
		from = "Slidev"
	}
	fmt.Fprintf(stdout, "converted %s (%s, %d slides) to %s\n", pos[0], from, len(d.Slides), *out)
	return nil
}
