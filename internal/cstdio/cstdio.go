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
	"io"
	"os"
	"syscall"

	"github.com/sunlightlinux/slxbps/internal/term"
)

// bufSize is glibc's buffer for a pipe or a regular file (st_blksize).
const bufSize = 4096

// Writer is a stdout: on a terminal each line goes out when it is
// whole, what comes after the last newline waits, and in a pipe or a
// file everything does until the buffer is full.
type Writer struct {
	b   *bufio.Writer
	tty bool
}

// New is the standard output with a buffer of size bytes.
func New(size int) *Writer {
	return &Writer{b: bufio.NewWriterSize(os.Stdout, size), tty: term.IsTTY(os.Stdout)}
}

func (w *Writer) Write(p []byte) (int, error) {
	i := -1
	if w.tty {
		i = bytes.LastIndexByte(p, '\n')
	}
	if i < 0 {
		return w.b.Write(p)
	}
	n, err := w.b.Write(p[:i+1])
	if err == nil {
		err = w.b.Flush()
	}
	if err != nil {
		return n, err
	}
	m, err := w.b.Write(p[i+1:])
	return n + m, err
}

func (w *Writer) WriteString(s string) (int, error) { return w.Write([]byte(s)) }

func (w *Writer) WriteByte(c byte) error {
	_, err := w.Write([]byte{c})
	return err
}

// Flush is fflush().
func (w *Writer) Flush() error { return w.b.Flush() }

// Out is stdout as C buffers it. Use it for everything a C tool sends
// to stdout with printf or puts.
var Out = New(bufSize)

// Printf is printf().
func Printf(format string, a ...any) { fmt.Fprintf(Out, format, a...) }

// Flush is fflush(stdout).
func Flush() { Out.Flush() }

// In is stdin as C buffers it.
var In = bufio.NewReaderSize(os.Stdin, bufSize)

// Exit is exit(): flush, then leave. What was read ahead of a standard
// input that is a file is given back, for who reads it next: the next
// tool of a script with its answers. A pipe has no way back.
func Exit(code int) {
	Out.Flush()
	if n := In.Buffered(); n > 0 {
		syscall.Seek(0, -int64(n), io.SeekCurrent)
	}
	os.Exit(code)
}
