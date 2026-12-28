// Package ccrash ends a tool the way a C program ends when it calls
// abort(3), fails an assert(3) or dereferences a bad pointer: killed by
// a signal, so that the shell reports "Aborted" or "Segmentation fault"
// and the exit status is 128 plus the signal.
//
// A few paths of the C tools end like that on bad input, always in the
// same way. A drop-in replacement keeps the status; see the callers.
//
// LikeC and Panics are for the start of a program: what the Go runtime
// answers itself, a signal or a panic, ends it in that way too.
package ccrash

import (
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/sunlightlinux/slxbps/internal/cproc"
)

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
// For the signals below, SIGQUIT is Ctrl-\, the runtime has a handler
// that prints a dump of the goroutines and exits with status 2. C has
// none, and they end the process.
//
// SIGUSR1, SIGUSR2, SIGALRM, SIGVTALRM, SIGXCPU, SIGIO and SIGPWR end a C
// program too, unless it was started with them ignored (trap "" USR1),
// and the runtime does nothing for them. That stays so: its handlers
// were installed before main(), and what was there before them only the
// runtime knows. A tool that was told to ignore one would die of it.
//
// SIGPIPE and SIGXFSZ stay the runtime's as well: a write then fails
// with its errno, which the tools report, and libfetch sends with
// MSG_NOSIGNAL. signal.Notify does nothing for the signals below after
// this; for SIGQUIT there is NotifyDefault.
func LikeC() {
	Panics()
	for _, sig := range []syscall.Signal{
		syscall.SIGQUIT, syscall.SIGILL, syscall.SIGTRAP, syscall.SIGABRT,
		syscall.SIGSTKFLT, syscall.SIGSYS,
	} {
		setDefault(sig)
	}
}

// NotifyDefault has c get signals that have no handler of the runtime,
// SIGQUIT after LikeC or SIGTSTP, until stop is called, which puts back
// what was there before: their default action, or that they are ignored.
// signal.Stop alone leaves the handler of the runtime, which does nothing
// for SIGTSTP then, and prints a dump for SIGQUIT.
func NotifyDefault(c chan<- os.Signal, sigs ...os.Signal) (stop func()) {
	// struct sigaction of the kernel, see setDefault.
	old := make([][8]uint64, len(sigs))
	for i, s := range sigs {
		unix.RawSyscall6(unix.SYS_RT_SIGACTION, uintptr(s.(syscall.Signal)),
			0, uintptr(unsafe.Pointer(&old[i])), 8, 0, 0)
	}
	// The runtime may take its handler to be there still and would not
	// install it; it does for a signal that was ignored.
	signal.Ignore(sigs...)
	signal.Notify(c, sigs...)
	return func() {
		for i, s := range sigs {
			unix.RawSyscall6(unix.SYS_RT_SIGACTION, uintptr(s.(syscall.Signal)),
				uintptr(unsafe.Pointer(&old[i])), 0, 8, 0, 0)
		}
		signal.Stop(c)
	}
}

// Panics has a panic, in any goroutine, end the process by SIGABRT once
// it has printed the traceback, and not with status 2, which is ENOENT
// from these tools.
//
// SIGSEGV, SIGBUS and SIGFPE that another process sent are no fault of
// the program: they end it as they end a C one, and print nothing. The
// runtime would print a traceback and, told to "crash", send SIGQUIT to
// the process to have its other threads print theirs: with the default
// action of SIGQUIT the process would end by that. A fault never gets
// to the channel, it is a panic. (One inside the runtime itself is
// none, and is left to end by SIGQUIT.)
//
// The price is the runtime's "all goroutines are asleep - deadlock!":
// while signal.Notify is in use a goroutine waits for signals, and the
// runtime does not look any more. A deadlock hangs without a word, as in
// a C program. So nothing that starts goroutines may leave one that others
// wait for on an error path.
func Panics() {
	debug.SetTraceback("crash")
	c := make(chan os.Signal, 1)
	signal.Notify(c, syscall.SIGSEGV, syscall.SIGBUS, syscall.SIGFPE)
	go func() { cproc.DieBySignal((<-c).(syscall.Signal)) }()
}

// Abort is abort().
func Abort() { cproc.DieBySignal(syscall.SIGABRT) }

// Segfault is what reading through an invalid pointer does.
func Segfault() { cproc.DieBySignal(syscall.SIGSEGV) }

// AssertFail is a failed assert(expr): glibc's message, then abort().
// file, line and fn are those of the C source the Go code is a port of,
// since the message names them.
func AssertFail(file string, line int, fn, expr string) {
	fmt.Fprintf(os.Stderr, "%s: %s:%d: %s: Assertion `%s' failed.\n",
		filepath.Base(os.Args[0]), file, line, fn, expr)
	Abort()
}
