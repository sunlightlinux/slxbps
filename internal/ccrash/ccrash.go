// Package ccrash ends a tool the way a C program ends when it calls
// abort(3), fails an assert(3) or dereferences a bad pointer: killed by
// a signal, so that the shell reports "Aborted" or "Segmentation fault"
// and the exit status is 128 plus the signal.
//
// A few paths of the C tools end like that on bad input, always in the
// same way. A drop-in replacement keeps the status; see the callers.
package ccrash

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// die kills the process with sig, with the default action in place of
// the Go runtime's handler (which would print a goroutine dump and exit
// with status 2). Buffered standard output is lost, as it is in C.
func die(sig syscall.Signal) {
	// struct sigaction of the kernel, all zero: SIG_DFL, no flags, an
	// empty mask. Large enough for every architecture's layout.
	var sa [8]uint64
	unix.RawSyscall6(unix.SYS_RT_SIGACTION, uintptr(sig),
		uintptr(unsafe.Pointer(&sa)), 0, 8, 0, 0)
	syscall.Kill(syscall.Getpid(), sig)
	// Not reached unless the signal is blocked.
	os.Exit(128 + int(sig))
}

// Abort is abort().
func Abort() { die(syscall.SIGABRT) }

// Segfault is what reading through an invalid pointer does.
func Segfault() { die(syscall.SIGSEGV) }

// AssertFail is a failed assert(expr): glibc's message, then abort().
// file, line and fn are those of the C source the Go code is a port of,
// since the message names them.
func AssertFail(file string, line int, fn, expr string) {
	fmt.Fprintf(os.Stderr, "%s: %s:%d: %s: Assertion `%s' failed.\n",
		filepath.Base(os.Args[0]), file, line, fn, expr)
	Abort()
}
