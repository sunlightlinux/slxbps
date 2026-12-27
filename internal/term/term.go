// Package term holds the terminal queries shared by the tools.
package term

import (
	"os"
	"strconv"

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

// OpenPair opens a terminal of its own, that no session has: what is
// written to tool can be read from here, as it was written.
func OpenPair() (here, tool *os.File, err error) {
	here, err = os.OpenFile("/dev/ptmx", os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		return nil, nil, err
	}
	fail := func(err error) (*os.File, *os.File, error) {
		here.Close()
		return nil, nil, err
	}
	fd := int(here.Fd())
	if err := unix.IoctlSetPointerInt(fd, unix.TIOCSPTLCK, 0); err != nil {
		return fail(err)
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		return fail(err)
	}
	tool, err = os.OpenFile("/dev/pts/"+strconv.Itoa(n), os.O_RDWR|unix.O_NOCTTY, 0)
	if err != nil {
		return fail(err)
	}
	// Without OPOST a "\n" is not made "\r\n".
	t, err := unix.IoctlGetTermios(int(tool.Fd()), unix.TCGETS)
	if err == nil {
		t.Oflag &^= unix.OPOST
		t.Lflag &^= unix.ECHO
		err = unix.IoctlSetTermios(int(tool.Fd()), unix.TCSETS, t)
	}
	if err != nil {
		tool.Close()
		return fail(err)
	}
	return here, tool, nil
}
