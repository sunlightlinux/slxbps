package cstdio

import (
	"bufio"
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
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

// What was read ahead of a file is there for the next one that reads it.
func TestExitGivesBackStdin(t *testing.T) {
	if os.Getenv("SLXBPS_CSTDIO_TEST") != "" {
		In.ReadString('\n')
		Exit(7)
	}
	name := filepath.Join(t.TempDir(), "in")
	if err := os.WriteFile(name, []byte("y\nn\nrest\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for _, want := range []int64{2, 4} {
		cmd := exec.Command(os.Args[0], "-test.run=^TestExitGivesBackStdin$")
		cmd.Env = append(os.Environ(), "SLXBPS_CSTDIO_TEST=1")
		cmd.Stdin = f
		cmd.Run()
		if at, err := f.Seek(0, io.SeekCurrent); cmd.ProcessState.ExitCode() != 7 || at != want || err != nil {
			t.Errorf("%v, the file is at %d, want %d", cmd.ProcessState, at, want)
		}
	}
}
