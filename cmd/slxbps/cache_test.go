package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"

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

// cacheOf fills the cache of the root r with a file for each of names
// and says how to list it.
func cacheOf(t *testing.T, r string, names ...string) func() string {
	t.Helper()
	cache := filepath.Join(r, "var/cache/xbps")
	os.MkdirAll(cache, 0o755)
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(cache, n), []byte("12345"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return func() string {
		ents, _ := os.ReadDir(cache)
		var names []string
		for _, de := range ents {
			names = append(names, strings.TrimSuffix(de.Name(), ".noarch.xbps"))
		}
		return strings.Join(names, " ")
	}
}

// --keep-newest spares versions by their order as versions: 1.10 is
// newer than 1.9. Two files of one version are one version, and those
// kept for going back count with the cache.
func TestDeleteCacheKeepNewest(t *testing.T) {
	t.Setenv("XBPS_ARCH", "x86_64")
	files := []string{"a-1.2_1.noarch.xbps", "a-1.9_1.noarch.xbps", "a-1.10_1.noarch.xbps", "a-1.10_1.x86_64.xbps", "z-1.0_1.noarch.xbps"}
	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"--keep-newest", "1"}, "a-1.10_1 a-1.10_1.x86_64.xbps z-1.0_1"},
		{[]string{"--keep-newest", "2"}, "a-1.10_1 a-1.10_1.x86_64.xbps a-1.9_1 z-1.0_1"},
		{[]string{"--all", "--keep-newest", "1"}, "a-1.10_1 a-1.10_1.x86_64.xbps z-1.0_1"},
	} {
		r := root(t)
		list := cacheOf(t, r, files...)
		kept := filepath.Join(r, "var/db/slxbps/files")
		os.MkdirAll(kept, 0o755)
		for _, n := range []string{"z-0.9_1.noarch.xbps", "k-1.0_1.noarch.xbps", "k-2.0_1.noarch.xbps", "k-3.0_1.noarch.xbps"} {
			os.WriteFile(filepath.Join(kept, n), []byte("12345"), 0o644)
		}
		before := list()
		if _, stderr, rv := slx(t, &fake{}, append([]string{"-r", r, "-n", "delete-cache"}, tt.args...)...); rv != 0 || list() != before {
			t.Fatalf("dry run of %q: status %d, %q, cache %s", tt.args, rv, stderr, list())
		}
		f := &fake{}
		out, stderr, rv := slx(t, f, append([]string{"-r", r, "delete-cache"}, tt.args...)...)
		if rv != 0 || list() != tt.want || len(f.calls) != 0 || !strings.Contains(out, "of the newest versions, as --keep-newest says.") {
			t.Errorf("%q: status %d, %q, ran %q, cache %s, want %s\n%s", tt.args, rv, stderr, f.calls, list(), tt.want, out)
		}
		_, one := os.Stat(filepath.Join(kept, "k-1.0_1.noarch.xbps"))
		_, three := os.Stat(filepath.Join(kept, "k-3.0_1.noarch.xbps"))
		if !os.IsNotExist(one) || three != nil {
			t.Errorf("%q: kept files: k-1.0_1 %v, k-3.0_1 %v", tt.args, one, three)
		}
	}
	r := root(t)
	list := cacheOf(t, r, files...)
	for _, bad := range []string{"0", "-1", "two", ""} {
		if _, stderr, rv := slx(t, &fake{}, "-r", r, "delete-cache", "--keep-newest="+bad); rv != exitUsage || !strings.Contains(stderr, "is a number of versions") {
			t.Errorf("--keep-newest=%s: status %d, %q", bad, rv, stderr)
		}
	}
	if n := len(strings.Fields(list())); n != len(files) {
		t.Errorf("%d files left of %d after options that are refused", n, len(files))
	}
}

// --uninstalled lets go of what a repository has and the system does
// not, but not of what the history goes back with.
func TestDeleteCacheUninstalled(t *testing.T) {
	t.Setenv("XBPS_ARCH", "x86_64")
	repo := localRepo(t, "here-1.0_1", "was-1.0_1", "never-1.0_1")
	r := root(t, "here-1.0_1", "was-1.0_1")
	slx(t, &fake{}, "-r", r, "history", "-s")
	setPkgdb(t, r, "here-1.0_1")
	list := cacheOf(t, r)
	for _, p := range []string{"here-1.0_1", "was-1.0_1", "never-1.0_1"} {
		data, err := os.ReadFile(filepath.Join(repo, p+".noarch.xbps"))
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(r, "var/cache/xbps", p+".noarch.xbps"), data, 0o644)
	}
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "-R", repo, "delete-cache"); rv != 0 || list() != "here-1.0_1 never-1.0_1 was-1.0_1" {
		t.Fatalf("without it: status %d, %q, cache %s", rv, stderr, list())
	}
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "-R", repo, "delete-cache", "-U", "--keep-newest", "1"); rv != 0 || list() != "here-1.0_1 never-1.0_1 was-1.0_1" {
		t.Fatalf("with --keep-newest: status %d, %q, cache %s", rv, stderr, list())
	}
	out, stderr, rv := slx(t, &fake{}, "-r", r, "-R", repo, "delete-cache", "--uninstalled")
	if rv != 0 || list() != "here-1.0_1 was-1.0_1" || !strings.Contains(out, "Kept 1 that the history can go back with;") {
		t.Fatalf("status %d, %q, cache %s\n%s", rv, stderr, list(), out)
	}
	// The one installed stays without the record as well, though a newer
	// one is spared.
	cacheOf(t, r, "here-2.0_1.noarch.xbps")
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "-R", repo, "delete-cache", "-aU", "--keep-newest", "1"); rv != 0 || list() != "here-1.0_1 here-2.0_1 was-1.0_1" {
		t.Fatalf("-aU --keep-newest 1: status %d, %q, cache %s", rv, stderr, list())
	}
	// And so does the file of a package that no repository has, as with
	// the tool; not another file of that version.
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	for _, c := range []struct{ sum, want string }{
		{"5994471abb01112afcc18159f6cc74b4f511b99806da59b3caf5a9c173cacfc5", "here-1.0_1 mine-1.0_1"},
		{"00", "here-1.0_1"},
	} {
		setPkgdb(t, r, "here-1.0_1", "mine-1.0_1")
		data, _ := os.ReadFile(db)
		os.WriteFile(db, []byte(strings.Replace(string(data), "<key>pkgver</key><string>mine", "<key>filename-sha256</key><string>"+c.sum+"</string><key>pkgver</key><string>mine", 1)), 0o644)
		cacheOf(t, r, "mine-1.0_1.noarch.xbps")
		if _, stderr, rv := slx(t, &fake{}, "-r", r, "-R", repo, "delete-cache", "-aU"); rv != 0 || list() != c.want {
			t.Fatalf("-aU of a package no repository has: status %d, %q, cache %s, want %s", rv, stderr, list(), c.want)
		}
	}
	f := &fake{}
	if _, _, rv := slx(t, f, "-r", r, "delete-cache", "--all", "--uninstalled"); rv != 0 || len(f.calls) != 1 || f.calls[0] != "xbps-remove -r "+r+" -O -O" {
		t.Fatalf("--all --uninstalled: status %d, ran %q", rv, f.calls)
	}
}

// What a repository given with --repository has stays with --all too:
// the tool, which cannot be told of it, is not run.
func TestDeleteCacheAllAsksTheRepositoryGiven(t *testing.T) {
	t.Setenv("XBPS_ARCH", "x86_64")
	repo := localRepo(t, "here-1.0_1")
	r := root(t, "old-1.0_1")
	list := cacheOf(t, r, "old-1.0_1.noarch.xbps")
	data, err := os.ReadFile(filepath.Join(repo, "here-1.0_1.noarch.xbps"))
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(r, "var/cache/xbps/here-1.0_1.noarch.xbps"), data, 0o644)
	f := &fake{}
	if _, stderr, rv := slx(t, f, "-r", r, "-R", repo, "delete-cache", "--all"); rv != 0 || len(f.calls) != 0 || list() != "here-1.0_1" {
		t.Fatalf("status %d, ran %q, %q, cache %q", rv, f.calls, stderr, list())
	}
}

// The files a dry run names are those that a run removes, each of them.
func TestDeleteCacheDryRunNamesWhatGoes(t *testing.T) {
	t.Setenv("XBPS_ARCH", "x86_64")
	for _, args := range [][]string{nil, {"--keep-newest", "1"}, {"--all", "--keep-newest", "1"}} {
		r := root(t, "in-1.0_1")
		cacheOf(t, r, "in-1.0_1.noarch.xbps", "in-1.0_1.noarch.xbps.sig2", "a-1.0_1.noarch.xbps", "a-1.0_1.noarch.xbps.sig", "a-1.0_1.noarch.xbps.sig2",
			"a-2.0_1.noarch.xbps", "a-2.0_1.noarch.xbps.sig2", "b-1.0_1.noarch.xbps", "b-1.0_1.aarch64.xbps", "alone.sig2")
		kept := filepath.Join(r, "var/db/slxbps/files")
		os.MkdirAll(kept, 0o755)
		for _, n := range []string{"a-0.9_1.noarch.xbps", "in-1.0_1.noarch.xbps"} {
			os.WriteFile(filepath.Join(kept, n), []byte("12345"), 0o644)
		}
		files := func() map[string]bool {
			all := map[string]bool{}
			for _, dir := range []string{filepath.Join(r, "var/cache/xbps"), kept} {
				ents, _ := os.ReadDir(dir)
				for _, de := range ents {
					all[filepath.Join(dir, de.Name())] = true
				}
			}
			return all
		}
		out, _, rv := slx(t, &fake{}, append([]string{"-r", r, "-n", "delete-cache"}, args...)...)
		if rv != 0 {
			t.Fatalf("%q: status %d", args, rv)
		}
		var said []string
		for _, l := range strings.Split(out, "\n") {
			if name, ok := strings.CutSuffix(l, " would be removed"); ok {
				if !filepath.IsAbs(name) {
					name = filepath.Join(r, "var/cache/xbps", name)
				}
				said = append(said, name)
			}
		}
		had := files()
		if _, stderr, rv := slx(t, &fake{}, append([]string{"-r", r, "delete-cache"}, args...)...); rv != 0 {
			t.Fatalf("%q: status %d, %q", args, rv, stderr)
		}
		var gone []string
		now := files()
		for f := range had {
			if !now[f] {
				gone = append(gone, f)
			}
		}
		sort.Strings(said)
		sort.Strings(gone)
		if len(gone) < 4 || strings.Join(said, "\n") != strings.Join(gone, "\n") {
			t.Errorf("%q: the dry run named\n%s\nand these went\n%s", args, strings.Join(said, "\n"), strings.Join(gone, "\n"))
		}
	}
}

// The versions that stay anyway are among the newest that are kept.
func TestDeleteCacheKeepNewestCounts(t *testing.T) {
	t.Setenv("XBPS_ARCH", "x86_64")
	for n, want := range map[string]string{"1": "foo-3_1", "2": "foo-2_1 foo-3_1"} {
		repo := localRepo(t, "foo-3_1")
		r := root(t)
		list := cacheOf(t, r, "foo-1_1.noarch.xbps", "foo-2_1.noarch.xbps")
		data, err := os.ReadFile(filepath.Join(repo, "foo-3_1.noarch.xbps"))
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(r, "var/cache/xbps/foo-3_1.noarch.xbps"), data, 0o644)
		if _, stderr, rv := slx(t, &fake{}, "-r", r, "-R", repo, "delete-cache", "--keep-newest", n); rv != 0 || list() != want {
			t.Errorf("--keep-newest %s: status %d, %q, cache %q, want %q", n, rv, stderr, list(), want)
		}
	}
}

// Without the index of one repository, what that repository has is not
// known: nothing is removed, whichever way is asked, and it is named.
func TestDeleteCacheWithoutAnIndex(t *testing.T) {
	t.Setenv("XBPS_ARCH", "x86_64")
	repo := localRepo(t, "here-1.0_1")
	gone := localRepo(t, "here-1.0_1")
	if err := os.Remove(filepath.Join(gone, "x86_64-repodata")); err != nil {
		t.Fatal(err)
	}
	const never, remote = "/no/such/directory", "http://127.0.0.1:9/r"
	for _, c := range []struct {
		name  string
		repos []string
		bad   string
	}{
		{"no directory", []string{never}, never},
		{"never fetched", []string{remote}, remote},
		{"index gone", []string{gone}, gone},
		{"one of two", []string{repo, never}, never},
		{"the first of two", []string{never, repo}, never},
	} {
		for _, inConf := range []bool{false, true} {
			for _, args := range [][]string{nil, {"--all"}, {"-U"}, {"--keep-newest", "1"}, {"--all", "--keep-newest", "1"}, {"-n"}, {"-n", "--all"}} {
				r := root(t, "here-1.0_1")
				list := cacheOf(t, r, "here-1.0_1.noarch.xbps", "old-1.0_1.noarch.xbps", "old-2.0_1.noarch.xbps")
				kept := filepath.Join(r, "var/db/slxbps/files/old-0.9_1.noarch.xbps")
				os.MkdirAll(filepath.Dir(kept), 0o755)
				os.WriteFile(kept, []byte("12345"), 0o644)
				line := []string{"-r", r}
				if inConf {
					conf := filepath.Join(r, "etc/xbps.d")
					os.MkdirAll(conf, 0o755)
					os.WriteFile(filepath.Join(conf, "a.conf"), []byte("repository="+strings.Join(c.repos, "\nrepository=")+"\n"), 0o644)
				} else {
					for _, u := range c.repos {
						line = append(line, "-R", u)
					}
				}
				before := list()
				f := &fake{}
				out, stderr, rv := slx(t, f, append(append(line, "delete-cache"), args...)...)
				_, err := os.Stat(kept)
				if rv != exitFailure || len(f.calls) != 0 || out != "" || list() != before || err != nil ||
					!strings.Contains(stderr, c.bad+" has no index here") || !strings.Contains(stderr, "nothing was removed") {
					t.Errorf("%s, in xbps.d %v, %q: status %d, ran %q, %q, %q, cache %q, kept %v", c.name, inConf, args, rv, f.calls, out, stderr, list(), err)
				}
			}
		}
	}
	// -OO asks no repository.
	r := root(t)
	cacheOf(t, r, "old-1.0_1.noarch.xbps")
	os.MkdirAll(filepath.Join(r, "etc/xbps.d"), 0o755)
	os.WriteFile(filepath.Join(r, "etc/xbps.d/a.conf"), []byte("repository="+never+"\n"), 0o644)
	f := &fake{}
	if _, stderr, rv := slx(t, f, "-r", r, "delete-cache", "-aU"); rv != 0 || len(f.calls) != 1 {
		t.Errorf("-aU: status %d, ran %q, %q", rv, f.calls, stderr)
	}
}

// Where there is no package to remove, as in a new root before the
// first update-repo, a missing index is no failure.
func TestDeleteCacheOfNothing(t *testing.T) {
	t.Setenv("XBPS_ARCH", "x86_64")
	for _, files := range [][]string{nil, {}, {"notes.txt"}} {
		for _, args := range [][]string{nil, {"-a"}, {"-U"}, {"-aU"}, {"--keep-newest", "1"}, {"-n"}, {"-n", "-a"}} {
			r := root(t)
			os.MkdirAll(filepath.Join(r, "etc/xbps.d"), 0o755)
			os.WriteFile(filepath.Join(r, "etc/xbps.d/a.conf"), []byte("repository=http://127.0.0.1:9/r\nrepository=/no/such/directory\n"), 0o644)
			if files != nil {
				cacheOf(t, r, files...)
			}
			f := &fake{}
			out, stderr, rv := slx(t, f, append([]string{"-r", r, "delete-cache"}, args...)...)
			if rv != 0 || stderr != "" || len(f.calls) != 0 || out != "No packages are in the cache.\n" {
				t.Errorf("%q, %q: status %d, ran %q, %q, %q", files, args, rv, f.calls, out, stderr)
			}
		}
	}
}

// The ways out are those that can help: nothing is fetched for a
// directory.
func TestDeleteCacheSaysTheWaysOut(t *testing.T) {
	t.Setenv("XBPS_ARCH", "x86_64")
	for uri, want := range map[string]string{"/no/such/directory": "slxbps index", "http://127.0.0.1:9/r": "slxbps update-repo"} {
		r := root(t)
		cacheOf(t, r, "old-1.0_1.noarch.xbps")
		_, stderr, _ := slx(t, &fake{}, "-r", r, "-R", uri, "delete-cache")
		if !strings.Contains(stderr, want) || !strings.Contains(stderr, "disable-repo") ||
			strings.Contains(stderr, "slxbps index") == strings.Contains(stderr, "slxbps update-repo") {
			t.Errorf("%s: %q", uri, stderr)
		}
	}
}

// What a run fetched into memory alone the tool does not know.
func TestDeleteCacheAllWithMemorySync(t *testing.T) {
	t.Setenv("XBPS_ARCH", "x86_64")
	repo := localRepo(t, "here-1.0_1")
	r := root(t)
	os.MkdirAll(filepath.Join(r, "etc/xbps.d"), 0o755)
	os.WriteFile(filepath.Join(r, "etc/xbps.d/a.conf"), []byte("repository="+repo+"\n"), 0o644)
	list := cacheOf(t, r, "old-1.0_1.noarch.xbps")
	f := &fake{}
	if _, stderr, rv := slx(t, f, "-r", r, "--memory-sync", "delete-cache", "--all"); rv != 0 || len(f.calls) != 0 || list() != "" {
		t.Errorf("status %d, ran %q, %q, cache %q", rv, f.calls, stderr, list())
	}
}

// Another user who may write the cache puts a FIFO in the place of a
// file while it is looked at: delete-cache does not wait on it.
func TestDeleteCacheWaitsOnNoFIFO(t *testing.T) {
	t.Setenv("XBPS_ARCH", "x86_64")
	repo := localRepo(t, "here-1.0_1")
	r := root(t, "a-1.0_1")
	list := cacheOf(t, r, "a-1.0_1.noarch.xbps")
	file := filepath.Join(r, "var/cache/xbps/a-1.0_1.noarch.xbps")
	other := filepath.Join(t.TempDir(), "fifo")
	if list() == "" || syscall.Mkfifo(other, 0o644) != nil {
		t.Skip("no FIFO")
	}
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			default:
				// The two change places.
				unix.Renameat2(unix.AT_FDCWD, other, unix.AT_FDCWD, file, unix.RENAME_EXCHANGE)
			}
		}
	}()
	defer func() { close(stop); <-stopped }()
	for range 300 {
		done := make(chan struct{})
		go func() {
			defer close(done)
			slx(t, &fake{}, "-r", r, "-R", repo, "-n", "delete-cache", "-aU")
		}()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("delete-cache waits on a FIFO")
		}
	}
}
