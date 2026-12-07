// Package cstdio gives a tool the standard output of a C program.
//
// C's stdout is buffered: by line on a terminal, by block otherwise,
// while stderr is not. A tool that prints to both therefore interleaves
// them differently when its output is piped, and "tool 2>&1 | ..." is
// how scripts and logs see it. Writing straight to os.Stdout would put
// the lines in another order than the C tool does.
package cstdio

import (
	"bufio"
	"bytes"
	"fmt"
	"os"

	"github.com/sunlightlinux/slxbps/internal/term"
)

// bufSize is glibc's buffer for a pipe or a regular file (st_blksize).
const bufSize = 4096

var (
	out = bufio.NewWriterSize(os.Stdout, bufSize)
	tty = term.IsTTY(os.Stdout)
)

type writer struct{}

func (writer) Write(p []byte) (int, error) {
	n, err := out.Write(p)
	if err == nil && tty && bytes.IndexByte(p, '\n') >= 0 {
		err = out.Flush()
	}
	return n, err
}

// Out is stdout as C buffers it. Use it for everything a C tool sends
// to stdout with printf or puts.
var Out writer

// Printf is printf().
func Printf(format string, a ...any) { fmt.Fprintf(Out, format, a...) }

// Flush is fflush(stdout).
func Flush() { out.Flush() }

// Exit is exit(): flush, then leave.
func Exit(code int) {
	out.Flush()
	os.Exit(code)
}
