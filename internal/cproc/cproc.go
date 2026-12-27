// Package cproc has what xbps-uchroot and xbps-uunshare need to behave
// like C programs that create namespaces, wait for a child and exec a
// command: glibc's execvp(3), death by a signal with its default
// action, and strerror(3) for every errno.
//
// The death by a signal is that of the other tools too, through ccrash,
// and of slxbps.
//
// The Go runtime is multithreaded from the start, so those two cannot
// fork without exec, nor unshare(2) a user namespace in the running
// process. They re-execute themselves into the new namespaces instead;
// see the comment at the top of each tool.
package cproc

import (
	"encoding/binary"
	"os"
	"os/signal"
	"runtime"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/unix"

	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// Strerror is strerror(3) of glibc, including errno 0 ("Success") and
// numbers it has no text for.
func Strerror(e syscall.Errno) string { return xbps.Strerror(e) }

// Errno is the errno an error from the syscall or os packages carries,
// or EINVAL for one that carries none.
func Errno(err error) syscall.Errno {
	if err == nil {
		return 0
	}
	if e := xbps.Errno(err); e != 0 {
		return e
	}
	return syscall.EINVAL
}

// MarkEnv is the environment for a re-executed child: this process's,
// with variable name set to val, and in the same place. What name held
// before follows val after a newline, for Unmark to put back.
func MarkEnv(name, val string) []string {
	v := name + "=" + val + "\n"
	if orig, ok := os.LookupEnv(name); ok {
		v += "=" + orig
	}
	env := os.Environ()
	for i, kv := range env {
		if strings.HasPrefix(kv, name+"=") {
			env[i] = v
			return env
		}
	}
	return append(env, v)
}

// Mark returns the val MarkEnv put in variable name, if it holds one.
func Mark(name string) (string, bool) {
	v, ok := os.LookupEnv(name)
	if !ok {
		return "", false
	}
	val, _, ok := strings.Cut(v, "\n")
	return val, ok
}

// Unmark gives variable name back what it held before MarkEnv, or
// removes it, so that the command gets the caller's environment.
func Unmark(name string) {
	_, orig, _ := strings.Cut(os.Getenv(name), "\n")
	if strings.HasPrefix(orig, "=") {
		os.Setenv(name, orig[1:])
	} else {
		os.Unsetenv(name)
	}
}

// csPath is _CS_PATH of glibc, the search path execvp() uses when PATH
// is not set.
const csPath = "/bin:/usr/bin"

// execve is the system call; a variable for the tests.
var execve = syscall.Exec

// Execvp is execvp(3) of glibc (posix/execvpe.c): the command is looked
// up in PATH unless it has a slash (glibc's NAME_MAX check cannot fail:
// it measures the name with strnlen(file, NAME_MAX)), a file without a known binary
// format is run by /bin/sh, and the errno of a failed search is EACCES
// if some candidate was not executable, else that of the last attempt.
// It returns only on failure. The caller locks its OS thread first if
// per-thread state (prctl, capabilities) must reach the command.
func Execvp(file string, argv []string) syscall.Errno {
	env := os.Environ()
	if file == "" {
		return syscall.ENOENT
	}
	if strings.IndexByte(file, '/') >= 0 {
		e := Errno(execve(file, argv, env))
		if e == syscall.ENOEXEC {
			e = scriptExecute(file, argv, env)
		}
		return e
	}
	path, ok := os.LookupEnv("PATH")
	if !ok {
		path = csPath
	}
	gotEacces := false
	var e syscall.Errno
	for _, dir := range strings.Split(path, ":") {
		if len(dir) >= 4095 { // PATH_MAX - 1: glibc skips the element
			continue
		}
		cand := file
		if dir != "" {
			cand = dir + "/" + file
		}
		e = Errno(execve(cand, argv, env))
		if e == syscall.ENOEXEC {
			e = scriptExecute(cand, argv, env)
		}
		switch e {
		case syscall.EACCES:
			gotEacces = true
		case syscall.ENOENT, syscall.ESTALE, syscall.ENOTDIR, syscall.ENODEV, syscall.ETIMEDOUT:
		default:
			return e
		}
	}
	if gotEacces {
		return syscall.EACCES
	}
	return e
}

// scriptExecute is maybe_script_execute(): run file by /bin/sh, with
// the arguments after argv[0].
func scriptExecute(file string, argv []string, env []string) syscall.Errno {
	nargv := []string{"/bin/sh", file}
	if len(argv) > 1 {
		nargv = append(nargv, argv[1:]...)
	}
	return Errno(execve("/bin/sh", nargv, env))
}

// DieBySignal ends the process as the default action of sig would end a
// C program, so that the caller sees "killed by sig": the handler the Go
// runtime installed is replaced by SIG_DFL, the signal unblocked and
// raised on this thread. Should it be ignored by default it exits
// 128+sig.
func DieBySignal(sig syscall.Signal) {
	runtime.LockOSThread()
	// struct sigaction of every layout, all zero: sa_handler SIG_DFL.
	var sa [64]byte
	syscall.RawSyscall6(syscall.SYS_RT_SIGACTION, uintptr(sig),
		uintptr(unsafe.Pointer(&sa[0])), 0, 8, 0, 0)
	set := uint64(1) << (uint(sig) - 1)
	const sigUnblock = 1
	syscall.RawSyscall6(syscall.SYS_RT_SIGPROCMASK, sigUnblock,
		uintptr(unsafe.Pointer(&set)), 0, 8, 0, 0)
	syscall.Tgkill(syscall.Getpid(), syscall.Gettid(), sig)
	os.Exit(128 + int(sig))
}

// cTerminate are the signals whose default action ends a C program but
// which the Go runtime, without signal.Notify, ignores or turns into a
// stack dump and exit status 2.
var cTerminate = []os.Signal{
	syscall.SIGQUIT, syscall.SIGILL, syscall.SIGTRAP, syscall.SIGABRT,
	syscall.SIGUSR1, syscall.SIGUSR2, syscall.SIGPIPE, syscall.SIGALRM,
	syscall.SIGSTKFLT, syscall.SIGXCPU, syscall.SIGXFSZ, syscall.SIGVTALRM,
	syscall.SIGIO, syscall.SIGPWR, syscall.SIGSYS,
}

// CDefaults gives the signals of cTerminate their C default action in a
// process that only waits: on arrival the process dies by the signal.
// Signals in except are left alone, for the caller to handle.
func CDefaults(except ...os.Signal) {
	var sigs []os.Signal
outer:
	for _, s := range cTerminate {
		for _, x := range except {
			if s == x {
				continue outer
			}
		}
		sigs = append(sigs, s)
	}
	c := make(chan os.Signal, 1)
	signal.Notify(c, sigs...)
	go func() {
		DieBySignal((<-c).(syscall.Signal))
	}()
}

// DieLike ends the process the way the child whose wait status is ws
// ended: with its exit status, or by its signal.
func DieLike(ws syscall.WaitStatus) {
	if ws.Signaled() {
		DieBySignal(ws.Signal())
	}
	os.Exit(ws.ExitStatus())
}

// Wait is waitpid(pid, &status, 0), again after EINTR.
func Wait(pid int) (syscall.WaitStatus, error) {
	var ws syscall.WaitStatus
	for {
		_, err := syscall.Wait4(pid, &ws, 0, nil)
		if err != syscall.EINTR {
			return ws, err
		}
	}
}

// kill is the system call; a variable for the tests.
var kill = syscall.Kill

// WaitRelay is Wait, which meanwhile passes the signals that arrive on
// c on to pid. The end of the child is seen without reaping it, and it
// is reaped only when no signal is passed on any more: until then its
// pid is its own, afterwards it may be that of any other process.
func WaitRelay(pid int, c <-chan os.Signal) (syscall.WaitStatus, error) {
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		for unix.Waitid(unix.P_PID, pid, nil, unix.WEXITED|unix.WNOWAIT, nil) == unix.EINTR {
		}
	}()
	for {
		select {
		case s := <-c:
			kill(pid, s.(syscall.Signal))
		case <-ended:
			return Wait(pid)
		}
	}
}

// unsecureEnvvars is UNSECURE_ENVVARS of glibc 2.41
// (sysdeps/generic/unsecvars.h): what the dynamic loader removes from
// the environment of a program that runs with more privilege than its
// caller, before main(). A case of uchroot.pcases sets them all, and
// LD_PROFILE_OUTPUT, which is not one of them.
var unsecureEnvvars = map[string]bool{
	"GCONV_PATH": true, "GETCONF_DIR": true, "GLIBC_TUNABLES": true,
	"HOSTALIASES": true, "LD_AUDIT": true, "LD_BIND_NOT": true,
	"LD_BIND_NOW": true, "LD_DEBUG": true, "LD_DEBUG_OUTPUT": true,
	"LD_DYNAMIC_WEAK": true, "LD_LIBRARY_PATH": true,
	"LD_ORIGIN_PATH": true, "LD_PRELOAD": true, "LD_PROFILE": true,
	"LD_SHOW_AUXV": true, "LD_VERBOSE": true,
	"LD_WARN": true, "LOCALDOMAIN": true, "LOCPATH": true,
	"MALLOC_ARENA_MAX": true, "MALLOC_ARENA_TEST": true,
	"MALLOC_MMAP_MAX_": true, "MALLOC_MMAP_THRESHOLD_": true,
	"MALLOC_PERTURB_": true, "MALLOC_TOP_PAD_": true,
	"MALLOC_TRACE": true, "MALLOC_TRIM_THRESHOLD_": true,
	"NIS_PATH": true, "NLSPATH": true, "RESOLV_HOST_CONF": true,
	"RES_OPTIONS": true, "TMPDIR": true, "TZDIR": true,
}

// secureEnviron is the environment a C program started with raw (the
// strings of its environment, each ended by a NUL) has in main() when
// it is set-uid: without the variables of unsecureEnvvars. Of a name
// given twice the first is kept, the one getenv() finds; a string
// without '=' or with nothing before it is no variable and is dropped.
func secureEnviron(raw []byte) []string {
	var env []string
	seen := map[string]bool{}
	for _, kv := range strings.Split(string(raw), "\x00") {
		name, _, ok := strings.Cut(kv, "=")
		if !ok || name == "" || unsecureEnvvars[name] || seen[name] {
			continue
		}
		seen[name] = true
		env = append(env, kv)
	}
	return env
}

// atSecure is AT_SECURE of the auxiliary vector, which is what glibc
// goes by: set by the kernel for a set-uid or set-gid program and for
// one with file capabilities. Without /proc it is the first two.
func atSecure() bool {
	const tag = 23 // AT_SECURE
	word := int(unsafe.Sizeof(uintptr(0)))
	get := func(b []byte) uint64 {
		if word == 4 {
			return uint64(binary.NativeEndian.Uint32(b))
		}
		return binary.NativeEndian.Uint64(b)
	}
	if aux, err := os.ReadFile("/proc/self/auxv"); err == nil {
		for ; len(aux) >= 2*word; aux = aux[2*word:] {
			if get(aux) == tag {
				return get(aux[word:]) != 0
			}
		}
	}
	return os.Getuid() != os.Geteuid() || os.Getgid() != os.Getegid()
}

// SecureEnv gives a tool that is installed set-uid the environment the
// C tool has, which is also the one its command gets. glibc removes
// the variables of unsecureEnvvars from a set-uid program's
// environment; the Go runtime removes none, and puts GOTRACEBACK=none
// in the place of whatever the caller had there. So the environment is
// made again from what the kernel was given, /proc/self/environ. The
// runtime read its own variables before main() and keeps
// GOTRACEBACK=none for this process. Nothing is done for a program
// that is not set-uid.
func SecureEnv() {
	if !atSecure() {
		return
	}
	raw, err := os.ReadFile("/proc/self/environ")
	if err != nil {
		// What can be done without it.
		for name := range unsecureEnvvars {
			os.Unsetenv(name)
		}
		return
	}
	os.Clearenv()
	for _, kv := range secureEnviron(raw) {
		name, val, _ := strings.Cut(kv, "=")
		os.Setenv(name, val)
	}
}
