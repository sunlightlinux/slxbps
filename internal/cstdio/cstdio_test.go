package cstdio

import (
	"bufio"
	"bytes"
	"testing"
)

// On a terminal a line is written when it is whole and what follows it
// waits, however the text is put together; in a pipe all of it does.
func TestByLine(t *testing.T) {
	for _, tty := range []bool{true, false} {
		var got bytes.Buffer
		w := &Writer{b: bufio.NewWriterSize(&got, 64), tty: tty}
		for _, s := range []struct{ text, want string }{
			{"one", ""}, {" two\nthree", "one two\n"}, {"\n", "one two\nthree\n"}, {"\n\nfour", "one two\nthree\n\n\n"},
		} {
			if n, err := w.WriteString(s.text); n != len(s.text) || err != nil {
				t.Errorf("%q: %d, %v", s.text, n, err)
			}
			if want := s.want; tty && got.String() != want || !tty && got.Len() != 0 {
				t.Errorf("terminal %v, after %q: %q", tty, s.text, got.String())
			}
		}
		w.WriteByte('\n')
		w.Flush()
		if got.String() != "one two\nthree\n\n\nfour\n" {
			t.Errorf("terminal %v: %q", tty, got.String())
		}
	}
}
