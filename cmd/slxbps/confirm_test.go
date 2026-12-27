package main

import (
	"bytes"
	"io"
	"os"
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

// Answers that come in one piece are each for their own question, and
// what is behind the line is left for a tool that runs next.
func TestConfirmTwice(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	w.WriteString("y\nyes\nn\nfor the tool\n")
	w.Close()
	e := &env{opts: options{}, stdin: r, stdout: io.Discard, stderr: io.Discard}
	for i, want := range []bool{true, true, false} {
		if got := confirm(e, "Go?"); got != want {
			t.Errorf("question %d: %v, want %v", i+1, got, want)
		}
	}
	if rest, _ := io.ReadAll(r); string(rest) != "for the tool\n" {
		t.Errorf("left for the tool: %q", rest)
	}
}
