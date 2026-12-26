package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// The cache keeps what the history can go back with, and loses the
// rest of what no repository has. There are no repositories here, so
// no package is one that a repository has.
func TestDeleteCache(t *testing.T) {
	r := root(t, "a-1.0_1", "b-1.0_1")
	slx(t, &fake{}, "-r", r, "history", "-s")
	setPkgdb(t, r, "a-1.1_1", "b-1.0_1")
	slx(t, &fake{}, "-r", r, "history", "-s")
	t.Setenv("XBPS_ARCH", "x86_64")
	cache := filepath.Join(r, "var/cache/xbps")
	os.MkdirAll(cache, 0o755)
	files := []string{
		"a-1.0_1.x86_64.xbps", "a-1.0_1.x86_64.xbps.sig2", // of the first state
		"a-1.1_1.x86_64.xbps",                             // of the second
		"b-1.0_1.noarch.xbps",                             // of both
		"a-0.9_1.x86_64.xbps", "a-0.9_1.x86_64.xbps.sig2", // of none
		"gone-2.0_1.noarch.xbps",
		"a-1.0_1.aarch64.xbps", // another architecture: not this system's to judge
		"notes.txt", "odd.xbps", "a-0.9_1.x86_64.xbps.part",
	}
	for _, f := range files {
		os.WriteFile(filepath.Join(cache, f), []byte("12345"), 0o644)
	}
	os.Mkdir(filepath.Join(cache, "dir-1.0_1.noarch.xbps"), 0o755)
	list := func() string {
		ents, _ := os.ReadDir(cache)
		var names []string
		for _, e := range ents {
			names = append(names, e.Name())
		}
		sort.Strings(names)
		return strings.Join(names, " ")
	}
	before := list()

	out, _, rv := slx(t, &fake{}, "-r", r, "-n", "delete-cache")
	if rv != 0 || list() != before || !strings.Contains(out, "a-0.9_1.x86_64.xbps would be removed") ||
		!strings.Contains(out, "Would remove 2 packages from the cache (10 B).") {
		t.Fatalf("dry run: status %d\n%s\n%s", rv, out, list())
	}
	f := &fake{}
	out, stderr, rv := slx(t, f, "-r", r, "delete-cache")
	want := "a-0.9_1.x86_64.xbps.part a-1.0_1.aarch64.xbps a-1.0_1.x86_64.xbps a-1.0_1.x86_64.xbps.sig2 " +
		"a-1.1_1.x86_64.xbps b-1.0_1.noarch.xbps dir-1.0_1.noarch.xbps notes.txt odd.xbps"
	if rv != 0 || list() != want || len(f.calls) != 0 {
		t.Fatalf("status %d, stderr %q, ran %q\n%s\n%s", rv, stderr, f.calls, out, list())
	}
	if !strings.Contains(out, "Removed 2 packages from the cache (10 B).") || !strings.Contains(out, "Kept 3 that no repository has") {
		t.Fatalf("summary:\n%s", out)
	}
	// A shorter record lets go of what only the removed entries had.
	slx(t, &fake{}, "-r", r, "history", "--keep", "1")
	out, _, _ = slx(t, &fake{}, "-r", r, "-v", "dc")
	if !strings.Contains(out, "Removed a-1.0_1.x86_64.xbps\n") || !strings.Contains(out, "Kept 2 ") ||
		strings.Contains(list(), "a-1.0_1.x86_64.xbps") {
		t.Fatalf("after --keep 1:\n%s\n%s", out, list())
	}
	// --all is the tool's own cleaning.
	f = &fake{}
	if _, _, rv := slx(t, f, "-r", r, "dc", "--all"); rv != 0 || len(f.calls) != 1 || f.calls[0] != "xbps-remove -r "+r+" -O" {
		t.Fatalf("--all ran %q", f.calls)
	}
}

func TestSize(t *testing.T) {
	for n, want := range map[int64]string{0: "0 B", 1023: "1023 B", 1024: "1.0 KB", 1536: "1.5 KB", 5 << 20: "5.0 MB", 3 << 30: "3.0 GB"} {
		if got := size(n); got != want {
			t.Errorf("size(%d) = %q", n, got)
		}
	}
}

// The present state is one the history can go back with, whether an
// entry has it yet or not; and what cannot be used is not counted as
// kept.
func TestDeleteCacheKeepsThePresent(t *testing.T) {
	t.Setenv("XBPS_ARCH", "x86_64")
	r := root(t, "a-1.0_1")
	cache := filepath.Join(r, "var/cache/xbps")
	os.MkdirAll(cache, 0o755)
	os.WriteFile(filepath.Join(cache, "a-1.0_1.x86_64.xbps"), []byte("12345"), 0o644)
	os.WriteFile(filepath.Join(cache, "b-1.0_1.x86_64.xbps"), []byte("12345"), 0o644)
	// No record at all.
	out, _, rv := slx(t, &fake{}, "-r", r, "delete-cache")
	if _, err := os.Stat(filepath.Join(cache, "a-1.0_1.x86_64.xbps")); rv != 0 || err != nil || !strings.Contains(out, "Removed 1 packages") || !strings.Contains(out, "Kept 1 ") {
		t.Fatalf("no record: status %d, %v\n%s", rv, err, out)
	}
	// A record that is behind: a-1.1 came without slxbps.
	slx(t, &fake{}, "-r", r, "history", "-s")
	setPkgdb(t, r, "a-1.1_1")
	os.WriteFile(filepath.Join(cache, "a-1.1_1.x86_64.xbps"), []byte("12345"), 0o644)
	os.Symlink("/etc/passwd", filepath.Join(cache, "a-1.1_1.noarch.xbps"))
	os.Mkdir(filepath.Join(cache, "a-1.0_1.noarch.xbps"), 0o755)
	out, _, rv = slx(t, &fake{}, "-r", r, "delete-cache")
	if _, err := os.Stat(filepath.Join(cache, "a-1.1_1.x86_64.xbps")); rv != 0 || err != nil || !strings.Contains(out, "Removed 0 packages") || !strings.Contains(out, "Kept 2 ") {
		t.Fatalf("record behind: status %d, %v\n%s", rv, err, out)
	}
	if _, err := os.Lstat(filepath.Join(cache, "a-1.1_1.noarch.xbps")); err != nil {
		t.Fatal("the symlink is gone")
	}
}

// An entry that cannot be read may need anything: nothing is removed.
func TestDeleteCacheUnreadableEntry(t *testing.T) {
	t.Setenv("XBPS_ARCH", "x86_64")
	r := root(t, "a-1.0_1")
	slx(t, &fake{}, "-r", r, "history", "-s")
	setPkgdb(t, r, "a-1.1_1")
	slx(t, &fake{}, "-r", r, "history", "-s")
	first := filepath.Join(r, "var/db/slxbps/history/00000001.plist")
	data, _ := os.ReadFile(first)
	os.WriteFile(first, []byte(strings.Replace(string(data), "<integer>1</integer>", "<integer>99</integer>", 1)), 0o644)
	if _, _, rv := slx(t, &fake{}, "-r", r, "history", "1"); rv == 0 {
		t.Fatal("the entry is still readable: the test tests nothing")
	}
	cache := filepath.Join(r, "var/cache/xbps")
	os.MkdirAll(cache, 0o755)
	for _, n := range []string{"a-1.0_1.x86_64.xbps", "z-9_1.x86_64.xbps"} {
		os.WriteFile(filepath.Join(cache, n), []byte("12345"), 0o644)
	}
	out, stderr, rv := slx(t, &fake{}, "-r", r, "delete-cache")
	ents, _ := os.ReadDir(cache)
	if rv != exitFailure || len(ents) != 2 || out != "" || !strings.Contains(stderr, "operation 1 of the history cannot be read") || !strings.Contains(stderr, "nothing was removed") {
		t.Fatalf("status %d, %d files, out %q, stderr %q", rv, len(ents), out, stderr)
	}
	// And the oldest readable entry does not call itself the oldest.
	out, _, _ = slx(t, &fake{}, "-r", r, "history", "2")
	if !strings.Contains(out, "no entry before it can be read") || strings.Contains(out, "The oldest entry") {
		t.Fatalf("history 2:\n%s", out)
	}
}

// Somebody who cleans a cache of their own cleans that: the package
// files the system keeps for going back, which they may not remove,
// are said to be left, and the command has not failed.
func TestDeleteCacheOfAUsersOwn(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root may write anywhere")
	}
	mayWrite = func(dir string) error { return unix.Access(dir, unix.W_OK) }
	t.Cleanup(func() { mayWrite = func(string) error { return nil } })
	r := root(t, "a-1.0_1")
	kept := filepath.Join(r, "var/db/slxbps/files")
	os.MkdirAll(kept, 0o755)
	for _, n := range []string{"z-9_1.noarch.xbps", "y-8_1.noarch.xbps"} {
		os.WriteFile(filepath.Join(kept, n), []byte("12345"), 0o600)
	}
	os.Chmod(kept, 0o555)
	t.Cleanup(func() { os.Chmod(kept, 0o755) })
	cache := t.TempDir()
	os.WriteFile(filepath.Join(cache, "z-9_1.noarch.xbps"), []byte("12345"), 0o644)
	for _, dry := range []string{"-n", "-y"} {
		out, stderr, rv := slx(t, &fake{}, "-r", r, "-c", cache, dry, "delete-cache")
		if rv != exitOK || strings.Contains(out, "kept for going back") ||
			!strings.Contains(stderr, "2 package files kept for going back are left in "+kept) || strings.Contains(stderr, "permission denied") {
			t.Errorf("%s: status %d, out %q, stderr %q", dry, rv, out, stderr)
		}
	}
	if exists(filepath.Join(cache, "z-9_1.noarch.xbps")) {
		t.Error("the user's own cache was not cleaned")
	}
}
