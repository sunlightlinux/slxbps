// Package term has what the tools and slxbps ask of a terminal, whether
// one is there and how wide it is, and the terminals that slxbps opens to
// run a tool in.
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
	if tool, err = openPeer(fd); err != nil {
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

// openPeer opens the other end of the terminal pair that fd is of. The
// kernel is asked for it, for in a chroot /dev/pts may be that of
// another instance, where the number is of somebody else's terminal; one
// before 4.13 has no such request, and it is opened by its path.
func openPeer(fd int) (*os.File, error) {
	const flags = unix.O_RDWR | unix.O_NOCTTY | unix.O_CLOEXEC
	if peer, _, e := unix.Syscall(unix.SYS_IOCTL, uintptr(fd), unix.TIOCGPTPEER, flags); e == 0 {
		return os.NewFile(peer, "pty"), nil
	}
	n, err := unix.IoctlGetInt(fd, unix.TIOCGPTN)
	if err != nil {
		return nil, err
	}
	return os.OpenFile("/dev/pts/"+strconv.Itoa(n), flags, 0)
}

// CopySize gives the terminal to the size of the terminal from. One
// that is none leaves it as it is.
func CopySize(to, from *os.File) {
	if ws, err := unix.IoctlGetWinsize(int(from.Fd()), unix.TIOCGWINSZ); err == nil {
		unix.IoctlSetWinsize(int(to.Fd()), unix.TIOCSWINSZ, ws)
	}
}
