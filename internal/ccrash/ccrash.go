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
	"runtime/debug"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"
)

// die kills the process with sig, with the default action in place of
// the Go runtime's handler (which would print a goroutine dump and exit
// with status 2). Buffered standard output is lost, as it is in C.
func die(sig syscall.Signal) {
	setDefault(sig)
	syscall.Kill(syscall.Getpid(), sig)
	// Not reached unless the signal is blocked.
	os.Exit(128 + int(sig))
}

// setDefault gives sig its default action in place of the Go runtime's
// handler.
func setDefault(sig syscall.Signal) {
	// struct sigaction of the kernel, all zero: SIG_DFL, no flags, an
	// empty mask. Large enough for every architecture's layout.
	var sa [8]uint64
	unix.RawSyscall6(unix.SYS_RT_SIGACTION, uintptr(sig),
		uintptr(unsafe.Pointer(&sa)), 0, 8, 0, 0)
}

// LikeC is for the start of a tool: a signal and a fault in the program
// end it as they end a C program.
//
// For the signals below the runtime has a handler that prints a dump of
// the goroutines and exits with status 2 (SIGQUIT, which is Ctrl-\, and
// the others up to SIGSYS) or does nothing (the rest). C has none, and
// they end the process. SIGPIPE and SIGXFSZ stay the runtime's: a write
// then fails with its errno, which the tools report, and libfetch sends
// with MSG_NOSIGNAL. A tool that takes one of them with signal.Notify
// must not call this.
func LikeC() {
	Panics()
	for _, sig := range []syscall.Signal{
		syscall.SIGQUIT, syscall.SIGILL, syscall.SIGTRAP, syscall.SIGABRT,
		syscall.SIGSTKFLT, syscall.SIGSYS,
		syscall.SIGUSR1, syscall.SIGUSR2, syscall.SIGALRM, syscall.SIGXCPU,
		syscall.SIGVTALRM, syscall.SIGIO, syscall.SIGPWR,
	} {
		setDefault(sig)
	}
}

// Panics has a panic, in any goroutine, end the process by SIGABRT once
// it has printed the traceback, and not with status 2, which is ENOENT
// from these tools.
func Panics() { debug.SetTraceback("crash") }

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
