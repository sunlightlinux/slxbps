// Package term holds the terminal queries shared by the tools.
package term

import (
	"os"

	"golang.org/x/sys/unix"
)

// IsTTY reports whether f is a terminal, like isatty(3).
func IsTTY(f *os.File) bool {
	_, err := unix.IoctlGetTermios(int(f.Fd()), unix.TCGETS)
	return err == nil
}

// MaxCols is get_maxcols() from the xbps tools: 0 when standard output
// is not a terminal (no truncation), otherwise its width, 80 when the
// width cannot be read.
func MaxCols() int {
	if !IsTTY(os.Stdout) {
		return 0
	}
	ws, err := unix.IoctlGetWinsize(int(os.Stdout.Fd()), unix.TIOCGWINSZ)
	if err != nil {
		return 80
	}
	return int(ws.Col)
}
