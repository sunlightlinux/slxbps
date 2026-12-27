package main

import (
	"bytes"
	"strings"
	"testing"
)

// A question goes to standard error, whatever standard output is. The
// answer is read from standard input, a terminal or not; its end is a
// no, and with -y nothing is asked.
func TestConfirm(t *testing.T) {
	for _, c := range []struct {
		in   string
		yes  bool
		want bool
	}{{"y\n", false, true}, {"YES\n", false, true}, {"y", false, true}, {"n\n", false, false}, {"\n", false, false}, {"", false, false}, {"", true, true}} {
		var out, stderr bytes.Buffer
		e := &env{opts: options{}, stdin: strings.NewReader(c.in), stdout: &out, stderr: &stderr}
		asked := "Go? [y/N] "
		if c.yes {
			e.opts["yes"], asked = []string{""}, ""
		}
		if got := confirm(e, "Go?"); got != c.want || out.String() != "" || stderr.String() != asked {
			t.Errorf("%q, yes %v: %v, wrote %q and %q", c.in, c.yes, got, out.String(), stderr.String())
		}
	}
}
