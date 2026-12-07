package cproc

import (
	"os"
	"strings"
	"syscall"
	"testing"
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
