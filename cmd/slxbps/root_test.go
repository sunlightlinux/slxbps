package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// Most tests run commands on "/" over tools that do nothing, as a
// user who may not write there: they are let through. TestWritable
// puts the real check back.
func TestMain(m *testing.M) {
	mayWrite = func(string) error { return nil }
	os.Exit(m.Run())
}

// A command that changes what this user may not write says so before
// it asks or runs anything: as root, with sudo.
func TestWritable(t *testing.T) {
	mayWrite = func(dir string) error { return unix.Access(dir, unix.W_OK) }
	t.Cleanup(func() { mayWrite = func(string) error { return nil } })
	if os.Geteuid() == 0 {
		t.Skip("root may write anywhere")
	}
	r := root(t, "foo-1.0_1")
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "history", "--snapshot"); rv != 0 {
		t.Fatal(stderr)
	}
	setPkgdb(t, r, "foo-1.0_1", "bar-1.0_1")
	os.MkdirAll(filepath.Join(r, "etc"), 0o755)
	os.MkdirAll(filepath.Join(r, "var/cache/xbps"), 0o755)
	lock := func(dirs ...string) {
		for _, d := range dirs {
			if err := os.Chmod(filepath.Join(r, d), 0o555); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(filepath.Join(r, d), 0o755) })
		}
	}
	lock(".", "etc", "var/cache/xbps", "var/db/xbps")
	for line, dir := range map[string]string{
		"-y install vim":    r + "/var/db/xbps",
		"-y remove foo":     r + "/var/db/xbps",
		"hold foo":          r + "/var/db/xbps",
		"-y history --undo": r + "/var/db/xbps",
		"add-repo x /srv/x": r + "/etc",
		"-y delete-cache":   r + "/var/cache/xbps",
		"remove-key " + strings.Repeat("00:", 15) + "00": r + "/var/db/xbps",
	} {
		f := &fake{}
		_, stderr, rv := slx(t, f, append([]string{"-r", r}, strings.Fields(line)...)...)
		name := strings.Fields(strings.TrimPrefix(line, "-y "))[0]
		want := "slxbps: " + name + " changes " + dir + ", which this user cannot write: run it as root (\"sudo slxbps ...\")\n"
		if rv != exitFailure || len(f.calls) != 0 || stderr != want {
			t.Errorf("%s: status %d, ran %q\n%q\nwant %q", line, rv, f.calls, stderr, want)
		}
	}
	// What only reads, or is a dry run, goes on.
	for _, line := range []string{"list-installed", "-n remove foo", "history", "-n history --undo"} {
		if _, stderr, rv := slx(t, &fake{}, append([]string{"-r", r}, strings.Fields(line)...)...); strings.Contains(stderr, "cannot write") || rv == exitUsage {
			t.Errorf("%s: status %d, %q", line, rv, stderr)
		}
	}
	// A download into a cache of the user's own needs no root, as
	// with XBPS; into the system's cache it does.
	mine := t.TempDir()
	if _, stderr, _ := slx(t, &fake{}, "-r", r, "-c", mine, "-y", "install", "--download-only", "vim"); strings.Contains(stderr, "cannot write") {
		t.Errorf("download into the user's cache: %q", stderr)
	}
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "-y", "install", "--download-only", "vim"); rv != exitFailure || !strings.Contains(stderr, "changes "+r+"/var/cache/xbps, which this user cannot write") {
		t.Errorf("download into the system's cache: %d %q", rv, stderr)
	}
}

// An empty root directory, a variable of a script that is not set, is a
// mistake and not the running system.
func TestEmptyRootdir(t *testing.T) {
	for _, args := range [][]string{
		{"-r", "", "-y", "remove", "a"}, {"--rootdir=", "list-installed"}, {"upgrade", "-y", "-r", ""}, {"-r", "/x", "-r", "", "status"},
	} {
		f := &fake{}
		if out, stderr, rv := slx(t, f, args...); rv != exitUsage || len(f.calls) != 0 || out != "" || !strings.Contains(stderr, ": --rootdir is empty: ") {
			t.Errorf("%q: status %d, ran %q, %q", args, rv, f.calls, stderr)
		}
	}
}
