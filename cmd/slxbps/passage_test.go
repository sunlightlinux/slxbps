package main

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"
)

// upper is a filter that is seen: it writes in capitals, and holds back
// the last byte until there is another or the end.
func upper(w io.Writer) (io.Writer, func()) {
	u := &upperWriter{w: w}
	return u, func() { w.Write(bytes.ToUpper(u.rest)) }
}

type upperWriter struct {
	w    io.Writer
	rest []byte
}

func (u *upperWriter) Write(p []byte) (int, error) {
	all := append(u.rest, p...)
	u.w.Write(bytes.ToUpper(all[:len(all)-1]))
	u.rest = []byte{all[len(all)-1]}
	return len(p), nil
}

// A filter of what the user sees does not change the order, takes the
// terminal from the tool, or gets into what slxbps reads.
func TestFilteredOutputInOrder(t *testing.T) {
	fakeTool(t, "[ -t 1 ] && echo terminal\ni=0; while [ $i -lt 200 ]; do echo out; echo err >&2; i=$((i+1)); done\n")
	want := strings.Repeat("OUT\nERR\n", 200)
	for _, terminal := range []bool{true, false} {
		for _, out := range []io.Writer{nil, &teeErr{}} {
			got := shownIn(t, terminal, func() { runFiltered("xbps-install", nil, out, upper) })
			if rest, ok := strings.CutPrefix(got, "TERMINAL\n"); ok != terminal || rest != want {
				t.Errorf("terminal %v, %T: %.300q", terminal, out, got)
			}
			if b, ok := out.(*teeErr); ok && !strings.Contains(b.String(), "out\nerr\n") {
				t.Errorf("terminal %v: the copy: %.300q", terminal, b.String())
			}
		}
	}
	var both both
	if got := shownIn(t, false, func() { runFiltered("xbps-install", nil, &both, upper) }); got != "" || both.String() != strings.ToLower(want) {
		t.Errorf("read, not shown: %q, %.300q", got, both.String())
	}
	// Held back, to be shown later: what is read is as it was written.
	var read, held bytes.Buffer
	runFiltered("xbps-install", nil, &apart{&read, &held}, upper)
	if read.String() != strings.Repeat("out\n", 200) || held.String() != strings.Repeat("ERR\n", 200) {
		t.Errorf("apart: %.100q, %.100q", read.String(), held.String())
	}
}

// Where the two are not one place, what went to standard output comes
// before what was written to standard error after it: no question is
// shown before its list.
func TestListBeforeQuestion(t *testing.T) {
	fakeTool(t, "i=0; while [ $i -lt 300 ]; do echo list; printf '?' >&2; i=$((i+1)); done\n")
	stdout, stderr := os.Stdout, os.Stderr
	defer func() { os.Stdout, os.Stderr = stdout, stderr }()
	null, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	other, err := os.Create(t.TempDir() + "/stderr")
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	os.Stdout, os.Stderr = null, other
	var got bytes.Buffer
	runFiltered("xbps-install", nil, nil, func(io.Writer) (io.Writer, func()) { return &got, func() {} })
	lists, questions := 0, 0
	for _, c := range got.String() {
		switch c {
		case '\n':
			lists++
		case '?':
			if questions++; questions > lists {
				t.Fatalf("question %d is shown after %d lists", questions, lists)
			}
		}
	}
	if questions != 300 || lists != 300 {
		t.Errorf("%d questions, %d lists", questions, lists)
	}
}

// When nobody reads the output any more (| head), the tool finds that
// out as by itself, and slxbps goes on: it has an operation to record.
func TestOutputNobodyReads(t *testing.T) {
	fakeTool(t, "while :; do echo out; done\n")
	here, ours, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	here.Close()
	defer ours.Close()
	stdout, stderr := os.Stdout, os.Stderr
	defer func() { os.Stdout, os.Stderr = stdout, stderr }()
	os.Stdout, os.Stderr = ours, ours
	if rv := runTool("xbps-install", nil, &teeErr{}); rv != 141 {
		t.Errorf("status %d, want that of SIGPIPE", rv)
	}
}
