// sockparent runs a command as another user with one end of a
// socketpair as descriptor 3 and the variable NAME set to "3" and a newline, which is how
// internal/cproc marks a child:
//
//	sockparent UID NAME COMMAND [ARG...]
//
// Run as root, it is a parent of root's that hands a socket of its own
// making to a child of the user's. The setuid xbps-uchroot of slxbps
// re-executes itself and tells the child by such a variable and such a
// socket; the cases use this to show that a user cannot pass for that
// child. The other end is closed, so that whoever reads the socket
// reads nothing. The exit status is the command's.
package main

import (
	"fmt"
	"os"
	"strconv"
	"syscall"
)

func main() {
	if len(os.Args) < 4 {
		fmt.Fprintln(os.Stderr, "usage: sockparent UID NAME COMMAND [ARG...]")
		os.Exit(2)
	}
	uid, err := strconv.Atoi(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, "sockparent:", err)
		os.Exit(2)
	}
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		fmt.Fprintln(os.Stderr, "sockparent:", err)
		os.Exit(2)
	}
	pid, err := syscall.ForkExec(os.Args[3], os.Args[3:], &syscall.ProcAttr{
		Env:   append(os.Environ(), os.Args[2]+"=3\n"),
		Files: []uintptr{0, 1, 2, uintptr(fds[1])},
		Sys: &syscall.SysProcAttr{
			Credential: &syscall.Credential{Uid: uint32(uid), Gid: uint32(uid)},
		},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "sockparent:", err)
		os.Exit(2)
	}
	syscall.Close(fds[0])
	syscall.Close(fds[1])
	var ws syscall.WaitStatus
	if _, err := syscall.Wait4(pid, &ws, 0, nil); err != nil || !ws.Exited() {
		os.Exit(255)
	}
	os.Exit(ws.ExitStatus())
}
