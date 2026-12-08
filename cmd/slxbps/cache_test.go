package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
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
