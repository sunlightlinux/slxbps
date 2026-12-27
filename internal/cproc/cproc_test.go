package cproc

import (
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func TestStrerror(t *testing.T) {
	for e, want := range map[syscall.Errno]string{
		0:                   "Success",
		syscall.EPERM:       "Operation not permitted",
		syscall.ENOENT:      "No such file or directory",
		syscall.Errno(4000): "Unknown error 4000",
	} {
		if got := Strerror(e); got != want {
			t.Errorf("Strerror(%d) = %q, want %q", int(e), got, want)
		}
	}
}

// fakeExec answers execve() from a table of paths; anything else is
// ENOENT. It records the calls.
type fakeExec struct {
	errs  map[string]syscall.Errno
	calls []string
}

func (f *fakeExec) exec(path string, argv, env []string) error {
	f.calls = append(f.calls, path+" "+strings.Join(argv, " "))
	if e, ok := f.errs[path]; ok {
		return e
	}
	return syscall.ENOENT
}

func TestExecvp(t *testing.T) {
	defer func(old func(string, []string, []string) error) { execve = old }(execve)
	for _, c := range []struct {
		path  string // "-" for unset
		file  string
		errs  map[string]syscall.Errno
		want  syscall.Errno
		calls string
	}{
		{"/a:/b", "", nil, syscall.ENOENT, ""},
		{"/a:/b", "x", nil, syscall.ENOENT, "/a/x x y|/b/x x y"},
		{"-", "x", nil, syscall.ENOENT, "/bin/x x y|/usr/bin/x x y"},
		{"", "x", nil, syscall.ENOENT, "x x y"},
		{"/a::/b", "x", nil, syscall.ENOENT, "/a/x x y|x x y|/b/x x y"},
		// EACCES is remembered, the search goes on
		{"/a:/b", "x", map[string]syscall.Errno{"/a/x": syscall.EACCES}, syscall.EACCES, "/a/x x y|/b/x x y"},
		// another error ends it
		{"/a:/b", "x", map[string]syscall.Errno{"/a/x": syscall.ENAMETOOLONG}, syscall.ENAMETOOLONG, "/a/x x y"},
		// no binary format: /bin/sh runs it, argv[0] replaced by the path
		{"/a:/b", "x", map[string]syscall.Errno{"/a/x": syscall.ENOEXEC, "/bin/sh": syscall.E2BIG}, syscall.E2BIG, "/a/x x y|/bin/sh /bin/sh /a/x y"},
		{"/a", "/p/x", map[string]syscall.Errno{"/p/x": syscall.ENOEXEC}, syscall.ENOENT, "/p/x x y|/bin/sh /bin/sh /p/x y"},
		{"/a", "d/x", nil, syscall.ENOENT, "d/x x y"},
	} {
		f := &fakeExec{errs: c.errs}
		execve = f.exec
		if c.path == "-" {
			t.Setenv("PATH", "")
			os.Unsetenv("PATH")
		} else {
			t.Setenv("PATH", c.path)
		}
		argv := []string{"x", "y"}
		if got := Execvp(c.file, argv); got != c.want || strings.Join(f.calls, "|") != c.calls {
			t.Errorf("PATH=%q Execvp(%q) = %v, calls %q; want %v, %q",
				c.path, c.file, got, f.calls, c.want, c.calls)
		}
	}
}

func TestMarkEnv(t *testing.T) {
	const n = "SLXBPS_CPROC_TEST"
	os.Unsetenv(n)
	env := MarkEnv(n, "7")
	if env[len(env)-1] != n+"=7\n" {
		t.Fatalf("unset: last entry %q", env[len(env)-1])
	}
	t.Setenv(n, "orig\nvalue")
	env = MarkEnv(n, "7")
	found := false
	for _, kv := range env {
		if kv == n+"=7\n=orig\nvalue" {
			found = true
		}
	}
	if !found {
		t.Fatalf("set: no marked entry in %q", env)
	}
	// What the child sees.
	os.Setenv(n, "7\n=orig\nvalue")
	if v, ok := Mark(n); !ok || v != "7" {
		t.Errorf("Mark = %q, %v", v, ok)
	}
	Unmark(n)
	if v, ok := os.LookupEnv(n); !ok || v != "orig\nvalue" {
		t.Errorf("Unmark left %q, %v", v, ok)
	}
	os.Setenv(n, "7\n")
	Unmark(n)
	if _, ok := os.LookupEnv(n); ok {
		t.Errorf("Unmark kept a variable that was not set")
	}
	// Set by someone else: not a mark.
	os.Setenv(n, "7")
	if _, ok := Mark(n); ok {
		t.Errorf("Mark accepted a value without newline")
	}
}

// No signal is passed on once the child was reaped: its pid may be
// another process's by then. The signals come without a pause here, and
// none is sent.
func TestWaitRelay(t *testing.T) {
	defer func(old func(int, syscall.Signal) error) { kill = old }(kill)
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	pid, err := syscall.ForkExec("/bin/sh", []string{"sh", "-c", "read x; exit 7"},
		&syscall.ProcAttr{Files: []uintptr{r.Fd(), 1, 2}})
	if err != nil {
		t.Fatal(err)
	}
	var calls, late atomic.Int32
	kill = func(p int, s syscall.Signal) error {
		if p != pid || s != syscall.SIGTERM {
			t.Errorf("kill(%d, %v), the child is %d", p, s, pid)
		}
		calls.Add(1)
		if unix.Waitid(unix.P_PID, pid, nil, unix.WEXITED|unix.WNOWAIT|unix.WNOHANG, nil) == unix.ECHILD {
			late.Add(1)
		}
		return nil
	}
	c, stop, pumped := make(chan os.Signal), make(chan struct{}), make(chan struct{})
	go func() {
		defer close(pumped)
		for {
			select {
			case c <- syscall.SIGTERM:
			case <-stop:
				return
			}
		}
	}()
	// The child ends when its standard input does.
	time.AfterFunc(50*time.Millisecond, func() { w.Close() })
	ws, err := WaitRelay(pid, c)
	time.Sleep(50 * time.Millisecond)
	close(stop)
	<-pumped
	if err != nil || !ws.Exited() || ws.ExitStatus() != 7 {
		t.Errorf("WaitRelay = %#x, %v; want exit status 7", ws, err)
	}
	if calls.Load() == 0 {
		t.Error("no signal was passed on while the child ran")
	}
	if n := late.Load(); n != 0 {
		t.Errorf("%d signals were sent to the pid of a child that was reaped", n)
	}
}

// What the command of a set-uid xbps-uchroot gets: the caller's
// environment as glibc leaves it for a set-uid program.
func TestSecureEnviron(t *testing.T) {
	raw := "A=1\x00LD_PRELOAD=/x.so\x00GOTRACEBACK=crash\x00LD_LIBRARY_PATH=/x\x00" +
		"TMPDIR=/x\x00B=\x00LD_PRELOAD=/y.so\x00A=2\x00novalue\x00=x\x00" +
		"GLIBC_TUNABLES=x\x00LD_PRELOADX=kept\x00SLXBPS_UCHROOT_FD=5\n=orig\x00"
	want := []string{"A=1", "GOTRACEBACK=crash", "B=", "LD_PRELOADX=kept", "SLXBPS_UCHROOT_FD=5\n=orig"}
	got := secureEnviron([]byte(raw))
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("secureEnviron = %q, want %q", got, want)
	}
	if got := secureEnviron(nil); len(got) != 0 {
		t.Errorf("secureEnviron(nil) = %q", got)
	}
	// Every name of glibc's list, alone.
	for name := range unsecureEnvvars {
		if got := secureEnviron([]byte(name + "=1\x00")); len(got) != 0 {
			t.Errorf("%s was kept", name)
		}
	}
}

// A program that is not set-uid keeps its environment as it is.
func TestSecureEnvNotSetuid(t *testing.T) {
	if atSecure() {
		t.Skip("the test binary runs set-uid")
	}
	t.Setenv("LD_LIBRARY_PATH", "/x")
	t.Setenv("TMPDIR", os.Getenv("TMPDIR"))
	SecureEnv()
	if v := os.Getenv("LD_LIBRARY_PATH"); v != "/x" {
		t.Errorf("LD_LIBRARY_PATH = %q after SecureEnv in a program that is not set-uid", v)
	}
}
