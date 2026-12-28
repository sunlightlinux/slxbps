package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sunlightlinux/slxbps/internal/settings"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// As root, slxbps writes nothing of its own through a symbolic link
// under the root directory: a root directory another user may write
// would otherwise have it create or truncate files anywhere.
func TestStateLinks(t *testing.T) {
	old := asRoot
	asRoot = func() bool { return true }
	t.Cleanup(func() { asRoot = old })
	elsewhere := t.TempDir()
	for _, p := range []string{"var/db/slxbps", heldNotePath, "var/db/slxbps/history"} {
		r := root(t, "foo-1.0_1")
		os.MkdirAll(filepath.Join(r, filepath.Dir(p)), 0o755)
		if err := os.Symlink(elsewhere, filepath.Join(r, p)); err != nil {
			t.Fatal(err)
		}
		// The link is the test's: where that is root, others may have
		// made it only in a directory they may write.
		if os.Geteuid() == 0 {
			if err := os.Chmod(filepath.Join(r, filepath.Dir(p)), 0o777); err != nil {
				t.Fatal(err)
			}
		}
		f := &fake{}
		_, stderr, rv := slx(t, f, "-r", r, "hold", "foo")
		if rv != exitFailure || len(f.calls) != 0 || stderr != "slxbps: "+filepath.Join(r, p)+" is a symbolic link that another user than root may have made: slxbps does not write its state through one; nothing was done\n" {
			t.Errorf("%s: status %d, ran %q, %q", p, rv, f.calls, stderr)
		}
		if _, _, rv := slx(t, &fake{}, "-r", r, "help"); rv != 0 {
			t.Errorf("%s: help: status %d", p, rv)
		}
		asRoot = func() bool { return false }
		if _, _, rv := slx(t, &fake{}, "-r", r, "list-installed"); rv != 0 {
			t.Errorf("%s: as a user: status %d", p, rv)
		}
		asRoot = func() bool { return true }
	}
	if ents, _ := os.ReadDir(elsewhere); len(ents) != 0 {
		t.Errorf("written through the link: %v", ents)
	}

	// A link of root's, in a directory only root may write, is root's
	// choice: /var on another disk.
	t.Cleanup(func() { rootUID = 0 })
	rootUID = uint32(os.Getuid())
	r := root(t, "foo-1.0_1")
	other := t.TempDir()
	os.Rename(filepath.Join(r, "var"), filepath.Join(other, "var"))
	os.Symlink(filepath.Join(other, "var"), filepath.Join(r, "var"))
	os.Chmod(r, 0o755)
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "hold", "foo"); rv != 0 {
		t.Errorf("a link of root's: status %d, %s", rv, stderr)
	}
	// In a directory another user may write, it may be that user's.
	os.Chmod(r, 0o777)
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "hold", "foo"); rv != exitFailure || !strings.Contains(stderr, "another user than root may have made") {
		t.Errorf("in a directory others write: status %d, %s", rv, stderr)
	}
	os.Chmod(r, 0o755)

	// The note of what is held for an upgrade is not written through
	// a link, whatever made it.
	target := filepath.Join(t.TempDir(), "shadow")
	os.WriteFile(target, []byte("keep"), 0o644)
	note := filepath.Join(t.TempDir(), "held-for-upgrade")
	os.Symlink(target, note)
	if err := writeNote(note, []string{"foo"}); err == nil {
		t.Errorf("writeNote wrote through a link")
	}
	if b, _ := os.ReadFile(target); string(b) != "keep" {
		t.Errorf("the target is %q", b)
	}
}

// What root reads of a file that a person or xbps writes may be behind a
// link, but not behind one another user may have made.
func TestReadThroughLinks(t *testing.T) {
	oldRoot, oldUID := asRoot, rootUID
	t.Cleanup(func() { asRoot, rootUID = oldRoot, oldUID })
	asRoot = func() bool { return true }
	mine := t.TempDir()
	os.MkdirAll(filepath.Join(mine, "etc"), 0o755)
	os.WriteFile(filepath.Join(mine, settings.Path), []byte("history-keep=7\n"), 0o644)
	for _, p := range []string{"etc", settings.Path} {
		r := t.TempDir()
		os.Chmod(r, 0o755)
		os.MkdirAll(filepath.Dir(filepath.Join(r, p)), 0o755)
		if err := os.Symlink(filepath.Join(mine, p), filepath.Join(r, p)); err != nil {
			t.Fatal(err)
		}
		rootUID = uint32(os.Getuid()) + 1
		if os.Getuid() != 0 {
			if s, err := readSettings(r); err == nil || s.HistoryKeep != 0 || !strings.Contains(err.Error(), "another user than root may have made") {
				t.Errorf("%s, a link of another user: %+v, %v", p, s, err)
			}
		}
		rootUID = uint32(os.Getuid())
		if s, err := readSettings(r); err != nil || s.HistoryKeep != 7 {
			t.Errorf("%s, a link of root's: %+v, %v", p, s, err)
		}
		os.Chmod(filepath.Dir(filepath.Join(r, p)), 0o777)
		if _, err := readSettings(r); err == nil {
			t.Errorf("%s, a link where everybody writes: read", p)
		}
		asRoot = func() bool { return false }
		if s, err := readSettings(r); err != nil || s.HistoryKeep != 7 {
			t.Errorf("%s, not as root: %+v, %v", p, s, err)
		}
		asRoot = func() bool { return true }
	}
}

// A FIFO that is an index or a notice is not waited on.
func TestReadRegularFilesOnly(t *testing.T) {
	r := root(t, "a-1.0_1")
	h := &xbps.Handle{Rootdir: r, Repositories: []string{"https://example.org/r"}}
	if rv := h.Init(); rv != 0 {
		t.Fatal(rv)
	}
	h.Repositories = []string{"https://example.org/r"}
	index, notice := repodataPath(h, h.Repositories[0]), filepath.Join(r, "notice")
	os.MkdirAll(filepath.Dir(index), 0o755)
	for _, p := range []string{index, notice} {
		if err := syscall.Mkfifo(p, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for path, read := range map[string]func() bool{
		index:  func() bool { l := remoteIndexes(h); return len(l) != 1 || l[0].data != nil },
		notice: func() bool { _, err := readStart(notice, 10); return err == nil },
	} {
		done := make(chan bool, 1)
		go func() { done <- read() }()
		select {
		case was := <-done:
			if was {
				t.Errorf("%s was read", path)
			}
		case <-time.After(5 * time.Second):
			t.Errorf("%s is waited on", path)
			if f, err := os.OpenFile(path, os.O_RDWR, 0); err == nil {
				defer f.Close()
			}
		}
	}
}

// --purge takes no path of the package database out of the root
// directory: not by "..", not through a directory that is a link.
func TestPurgeStaysInRoot(t *testing.T) {
	r := root(t, "p-1.0_1")
	outside := t.TempDir()
	os.WriteFile(filepath.Join(outside, "x.conf.new-1.0_1"), []byte("host"), 0o644)
	os.WriteFile(filepath.Join(outside, "x.conf"), []byte("host"), 0o644)
	rel, _ := filepath.Rel(filepath.Join(r, "etc"), outside)
	os.MkdirAll(filepath.Join(r, "etc"), 0o755)
	os.Symlink(outside, filepath.Join(r, "etc/linked"))
	os.MkdirAll(filepath.Join(r, "etc/p"), 0o755)
	os.WriteFile(filepath.Join(r, "etc/p/p.conf"), []byte("mine"), 0o644)
	os.WriteFile(filepath.Join(r, "etc/p/p.conf.new-1.0_1"), []byte("new"), 0o644)
	files := `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>conf_files</key><array>
<dict><key>file</key><string>/etc/` + rel + `/x.conf</string><key>sha256</key><string>00</string></dict>
<dict><key>file</key><string>/etc/linked/x.conf</string><key>sha256</key><string>00</string></dict>
<dict><key>file</key><string>/etc/p/p.conf</string><key>sha256</key><string>00</string></dict>
</array></dict></plist>
`
	os.WriteFile(filepath.Join(r, "var/db/xbps/.p-files.plist"), []byte(files), 0o644)
	e := &env{stdin: strings.NewReader(""), stdout: &strings.Builder{}, stderr: &strings.Builder{}, run: (&fake{}).run}
	e.opts = options{"rootdir": {r}}
	_, leftover := purgeTargets(e, []string{"p-1.0_1"})
	got := leftover["p"]
	// The link is found as a candidate; purgeLeftover leaves it, its
	// directory being out of the root.
	for _, f := range got {
		if !strings.HasPrefix(f, r+"/") {
			t.Errorf("a path out of the root: %q", got)
		}
	}
	setPkgdb(t, r)
	if rv := purgeLeftover(e, leftover); rv != exitOK {
		t.Errorf("purgeLeftover: %d", rv)
	}
	if _, err := os.Stat(filepath.Join(outside, "x.conf.new-1.0_1")); err != nil {
		t.Errorf("removed outside the root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(r, "etc/p/p.conf.new-1.0_1")); err == nil {
		t.Errorf("the file in the root stays")
	}
}

// The repository installed from at a takeback has copies of the
// cached files another user may change, in slxbps's own directory, not
// links to them; a copy without a signature that stands is refused.
// What root alone may change is linked to.
func TestCacheRepositoryCopies(t *testing.T) {
	r := root(t, "p-1.0_1")
	cache := t.TempDir()
	// Another user may write there, whoever runs the test.
	if err := os.Chmod(cache, 0o777); err != nil {
		t.Fatal(err)
	}
	f := filepath.Join(cache, "p-1.0_1.noarch.xbps")
	binpkg(t, f, "p-1.0_1", "noarch")
	first, _ := os.ReadFile(f)
	tl := &tools{}
	e := &env{stdin: strings.NewReader(""), stdout: &strings.Builder{}, stderr: &strings.Builder{}, run: tl.run}
	e.opts = options{"rootdir": {r}, "unverified": {""}}
	dir, err := cacheRepository(e, []string{f}, nil)
	if err != nil {
		t.Fatal(err)
	}
	copy := filepath.Join(dir, "p-1.0_1.noarch.xbps")
	fi, err := os.Lstat(copy)
	if err != nil || !fi.Mode().IsRegular() || !strings.HasPrefix(dir, filepath.Join(r, "var/db/slxbps")+"/") {
		t.Errorf("%s: %v, %v", copy, fi, err)
	}
	os.WriteFile(f, []byte("another"), 0o644)
	if b, _ := os.ReadFile(copy); string(b) != string(first) {
		t.Errorf("the copy follows the cache: %q", b)
	}
	// It was a package when it was looked at: what is installed is the
	// copy, which is not one.
	if _, err := cacheRepository(e, []string{f}, nil); err == nil || !strings.Contains(err.Error(), "it cannot be read any more: it was changed while it was used") {
		t.Errorf("a copy that is no package: %v", err)
	}
	delete(e.opts, "unverified")
	// Its signature taken away since it was checked.
	if _, err := cacheRepository(e, []string{f}, nil); err == nil || !strings.Contains(err.Error(), "its signature is gone") {
		t.Errorf("no signature: %v", err)
	}
	// A signature beside it that no accepted key made.
	os.WriteFile(f+".sig2", []byte("not a signature"), 0o644)
	if _, err := cacheRepository(e, []string{f}, nil); err == nil || !strings.Contains(err.Error(), "its signature does not stand any more") {
		t.Errorf("unsigned copy: %v", err)
	}
	// Kept files, and a cache root alone may change, are linked to.
	t.Cleanup(func() { rootUID = 0 })
	rootUID = uint32(os.Getuid())
	if err := os.Chmod(cache, 0o755); err != nil {
		t.Fatal(err)
	}
	if rootsAlone(f) != nil {
		t.Skip("the test's directories are not the test's alone")
	}
	kept := filepath.Join(t.TempDir(), "q-1.0_1.noarch.xbps")
	os.WriteFile(kept, []byte("kept"), 0o644)
	dir, err = cacheRepository(e, []string{f}, []string{kept})
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"p-1.0_1.noarch.xbps", "q-1.0_1.noarch.xbps"} {
		if fi, err := os.Lstat(filepath.Join(dir, n)); err != nil || fi.Mode()&os.ModeSymlink == 0 {
			t.Errorf("%s: %v, %v", n, fi, err)
		}
	}
}

// As root, a tool of SLXBPS_TOOLS that another user may replace is
// not run. Whether this is a user namespace is asked of the machine
// first: in one, /usr/bin has an owner it does not map.
func TestToolsForRoot(t *testing.T) {
	old := asRoot
	asRoot = func() bool { return true }
	t.Cleanup(func() { asRoot = old })
	if fi, err := os.Stat("/usr/bin/env"); err != nil || fi.Mode().Perm()&0o022 != 0 {
		t.Skip("no /usr/bin/env of root's")
	}
	t.Setenv("SLXBPS_TOOLS", "/usr/bin")
	if p, err := toolPath("env"); err != nil || p != "/usr/bin/env" {
		t.Errorf("/usr/bin: %q, %v", p, err)
	}
	// Its mode set, not left to the umask: under 002 (a CI agent's) it
	// would be writable by the group, and refused for that.
	mine := t.TempDir()
	if err := os.Chmod(mine, 0o755); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(mine, "xbps-query"), []byte("#!/bin/sh\n"), 0o755)
	t.Setenv("SLXBPS_TOOLS", mine)
	if os.Geteuid() != 0 && !(inUserNamespace() && uint32(os.Geteuid()) == overflowUID()) {
		if _, err := toolPath("xbps-query"); err == nil || !strings.Contains(err.Error(), "may be changed by another user than root: not run as root") {
			t.Errorf("a user's directory: %v", err)
		}
	}
	asRoot = func() bool { return false }
	if p, err := toolPath("xbps-query"); err != nil || p != filepath.Join(mine, "xbps-query") {
		t.Errorf("as a user: %q, %v", p, err)
	}
	// In a user namespace (a container), a directory of another user
	// of it is refused as well; one of an owner the namespace does not
	// map, as the system's root is, is taken.
	asRoot = func() bool { return true }
	// The owners the test gives are of its directory: whoever / is of,
	// in a namespace that does not map them either, stays the system's.
	fi, err := os.Stat("/")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { rootUID = 0 })
	rootUID = fi.Sys().(*syscall.Stat_t).Uid
	if rootUID == uint32(os.Geteuid()) && rootUID != 0 {
		t.Skip("/ is the test's own, or has as unmapped an owner as the test")
	}
	oldNS, oldOver := inUserNamespace, overflowUID
	inUserNamespace = func() bool { return true }
	overflowUID = func() uint32 { return 4000000000 }
	t.Cleanup(func() { inUserNamespace, overflowUID = oldNS, oldOver })
	if os.Geteuid() != 0 {
		// The first directory on the way that is not root's alone is
		// named: with TMPDIR in a home, that is the home.
		first := mine
		for dir := mine; dir != "/"; dir = filepath.Dir(dir) {
			if fi, err := os.Lstat(dir); err != nil {
				t.Fatal(err)
			} else if !rootsOnly(fi) {
				first = dir
			}
		}
		if _, err := toolPath("xbps-query"); err == nil || !strings.Contains(err.Error(), " "+first+" may be changed by another user") {
			t.Errorf("a user's directory in a user namespace: %v, want %s", err, first)
		}
	}
	// The test's own root has a directory of its own: what it does not
	// map is /, as the machine has it.
	overflowUID = oldOver
	if os.Geteuid() != 0 {
		overflowUID = func() uint32 { return uint32(os.Getuid()) }
	}
	if p, err := toolPath("xbps-query"); err != nil || p != filepath.Join(mine, "xbps-query") {
		t.Errorf("an unmapped owner's directory in a user namespace: %q, %v", p, err)
	}
}

// What a killed takeback left under var/db/slxbps is removed by the
// next operation that takes the lock; what a running one has is not.
func TestLeftReposRemoved(t *testing.T) {
	r := root(t, "foo-1.0_1")
	state := filepath.Join(r, "var/db/slxbps")
	// A pid of a process that has ended: a child waited for.
	cmd := exec.Command("true")
	if err := cmd.Run(); err != nil {
		t.Skip(err)
	}
	dead := filepath.Join(state, fmt.Sprintf("tmp-repo-%d-1", cmd.Process.Pid))
	alive := filepath.Join(state, "tmp-repo-1-2") // init's
	mine := filepath.Join(state, fmt.Sprintf("tmp-repo-%d-3", os.Getpid()))
	other := filepath.Join(state, "repo-index")
	for _, d := range []string{dead, alive, mine} {
		os.MkdirAll(d, 0o755)
		os.WriteFile(filepath.Join(d, "p-1.0_1.noarch.xbps"), []byte("copy"), 0o644)
	}
	os.WriteFile(other, []byte("x"), 0o644)
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "hold", "foo"); rv != 0 {
		t.Fatal(stderr)
	}
	for d, want := range map[string]bool{dead: false, alive: true, mine: true, other: true} {
		if _, err := os.Lstat(d); (err == nil) != want {
			t.Errorf("%s: there %v, want %v", filepath.Base(d), err == nil, want)
		}
	}
	// Without the lock held, nothing is removed: another host sharing
	// the root may have its repository in use. The lock file is one
	// this user may not open here, and somebody who is not root goes
	// on without the lock.
	if os.Geteuid() == 0 {
		return
	}
	os.MkdirAll(dead, 0o755)
	lock := filepath.Join(r, lockPath)
	if err := os.Chmod(lock, 0); err != nil {
		t.Fatal(err)
	}
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "unhold", "foo"); rv != 0 {
		t.Fatal(stderr)
	}
	if _, err := os.Lstat(dead); err != nil {
		t.Errorf("removed without the lock: %v", err)
	}
}

// A link on the way to a tool is followed, and where it leads is asked
// the same: a link of root's into a directory others may write is no
// better than that directory.
func TestToolsThroughLinks(t *testing.T) {
	oldRoot := asRoot
	asRoot = func() bool { return true }
	t.Cleanup(func() { asRoot, rootUID = oldRoot, 0 })
	rootUID = uint32(os.Getuid())
	base := t.TempDir()
	if rootsAlone(base) != nil {
		t.Skip("the test's directories are not the test's alone")
	}
	inner := filepath.Join(base, "open/inner/tools")
	os.MkdirAll(inner, 0o755)
	os.WriteFile(filepath.Join(inner, "xbps-query"), []byte("#!/bin/sh\n"), 0o755)
	os.Symlink("open/inner/tools", filepath.Join(base, "tools"))
	t.Setenv("SLXBPS_TOOLS", filepath.Join(base, "tools"))
	if _, err := toolPath("xbps-query"); err != nil {
		t.Errorf("all root's: %v", err)
	}
	os.Chmod(filepath.Join(base, "open"), 0o777)
	defer os.Chmod(filepath.Join(base, "open"), 0o755)
	if _, err := toolPath("xbps-query"); err == nil || !strings.Contains(err.Error(), filepath.Join(base, "open")+" may be changed by another user") {
		t.Errorf("through a link into a directory others write: %v", err)
	}
	// A loop of links ends.
	os.Chmod(filepath.Join(base, "open"), 0o755)
	os.Symlink("loop", filepath.Join(base, "loop"))
	t.Setenv("SLXBPS_TOOLS", filepath.Join(base, "loop"))
	if _, err := toolPath("xbps-query"); err == nil {
		t.Errorf("a loop was taken")
	}
}

// A password in the URL of a repository is shown by no command of
// slxbps's own, in a table, a sentence, an error or the JSON.
func TestNoPasswordShown(t *testing.T) {
	const url = "https://user:secret@example.org/r"
	r := root(t, "foo-1.0_1")
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	b, _ := os.ReadFile(db)
	os.WriteFile(db, []byte(strings.Replace(string(b), "<key>state</key>", "<key>repository</key><string>"+url+"</string><key>state</key>", 1)), 0o644)
	conf := filepath.Join(r, "etc/xbps.d")
	os.MkdirAll(filepath.Join(conf, "inc"), 0o755)
	os.WriteFile(filepath.Join(conf, "90-inc.conf"), []byte("include=inc/*.conf\n"), 0o644)
	os.WriteFile(filepath.Join(conf, "inc/inc.conf"), []byte("repository=https://user:secret@example.org/included\n"), 0o644)
	query := "xbps-query -r " + r + " "
	f := &fake{answers: map[string]struct {
		out string
		rv  int
	}{
		"xbps-install -r " + r + " -u -n":               {out: "foo-1.1_1 update noarch " + url + " 10 5\n"},
		query + "-p repository -- foo":                  {out: url + "\n"},
		query + "-p pkgver -- foo":                      {out: "foo-1.0_1\n"},
		query + "-- foo":                                {out: "pkgver: foo-1.0_1\nrepository: " + url + "\nshort_desc: at git://me@example.org/x\n"},
		query + "-R -- bar":                             {out: "pkgver: bar-1.0_1\nrepository: " + url + "\n"},
		query + "-p pkgver,repository -- foo":           {out: "foo-1.0_1\n" + url + "\n"},
		query + "-p repository,pkgver -- foo":           {out: url + "\n" + "foo-1.0_1\n"},
		query + "--repository=" + url + " -i -R -- foo": {out: "pkgver: foo-1.0_1\nrepository: " + url + "\n"},
	}}
	for _, c := range []struct{ line, shows string }{
		{"add-repo x " + url, "added: x (https://***@example.org/r)"},
		{"add-repo x " + url + "2", "repository x exists: https://***@example.org/r"},
		{"add-repo y " + url + "\x01", "invalid repository URL"},
		{"list-repo", "https://***@example.org/r"},
		{"list-repo -v", "https://***@example.org/included"},
		{"list-repo --json", `"url": "https://***@example.org/r"`},
		{"list-upgrades", "https://***@example.org/r"},
		{"list-upgrades --json", `"repository": "https://***@example.org/r"`},
		{"list-installed -i", "https://***@example.org/r"},
		{"list-installed -i --json", `"repository": "https://***@example.org/r"`},
		{"info foo --json", `"repository": "https://***@example.org/r"`},
		{"info foo", "repository: https://***@example.org/r\nshort_desc: at git://me@example.org/x\n"},
		{"info -a bar", "pkgver: bar-1.0_1\nrepository: https://***@example.org/r\n"},
		{"info -p pkgver,repository foo", "foo-1.0_1\nhttps://***@example.org/r\n"},
		{"info -p repository -p pkgver foo", "https://***@example.org/r\nfoo-1.0_1\n"},
		{"info --from x foo", "repository: https://***@example.org/r\n"},
		{"blame foo", "https://***@example.org/r"},
		{"disable-repo " + url, "disabled: x (https://***@example.org/r)"},
		{"enable-repo x", "enabled: x (https://***@example.org/r)"},
		{"repo-priority x 10", "moved: x (https://***@example.org/r)"},
		{"-R /other list-available " + url, "only https://***@example.org/r is asked"},
		{"list-available " + url + "/none", "no repository https://***@example.org/r/none"},
		{"remove-repo x", "removed: x (https://***@example.org/r)"},
		{"remove-repo " + url, "no such repository: https://***@example.org/r"},
	} {
		stdout, stderr, _ := slx(t, f, append([]string{"-r", r}, strings.Fields(c.line)...)...)
		if out := stdout + stderr; strings.Contains(out, "secret") || !strings.Contains(out, c.shows) {
			t.Errorf("%s: want %q in\n%s", c.line, c.shows, out)
		}
	}
	p := parseProviders("foo-1.0_1: cmd:foo-1.0_1 (" + url + ")\n")
	if len(p) != 1 || p[0].Repository != "https://***@example.org/r" {
		t.Errorf("provides: %+v", p)
	}
}

// A password with a "?", a "#" or a blank in it is one all the same:
// XBPS sends it, and it is not shown or recorded.
func TestNoPasswordWithMarksShown(t *testing.T) {
	r := root(t, "foo-1.0_1")
	conf := filepath.Join(r, "etc/xbps.d")
	os.MkdirAll(conf, 0o755)
	os.WriteFile(filepath.Join(conf, "10-repository-x.conf"), []byte("repository=https://user:sec?ret@host/q\nrepository=https://user:sec#ret@host/h\nrepository=https://user:sec ret@host/b\n"), 0o600)
	for _, line := range []string{"list-repo", "list-repo --json", "config", "config --json", "-R https://user:sec?ret@other/r -R https://to#ken@other/t history --snapshot", "history", "history --json"} {
		stdout, stderr, rv := slx(t, &fake{}, append([]string{"-r", r}, strings.Fields(line)...)...)
		if out := stdout + stderr; strings.Contains(out, "sec") || strings.Contains(out, "ken") || rv != 0 {
			t.Errorf("%s: status %d\n%s", line, rv, out)
		}
	}
	if out, _, _ := slx(t, &fake{}, "-r", r, "list-repo"); strings.Count(out, "https://***@host/") != 3 {
		t.Errorf("list-repo:\n%s", out)
	}
	recorded := 0
	filepath.Walk(filepath.Join(r, "var/db/slxbps/history"), func(p string, fi os.FileInfo, err error) error {
		if err == nil && fi.Mode().IsRegular() {
			b, _ := os.ReadFile(p)
			recorded++
			if strings.Contains(string(b), "ret@") || strings.Contains(string(b), "ken@") || !strings.Contains(string(b), "https://***@other/r") {
				t.Errorf("%s has the password:\n%s", p, b)
			}
		}
		return nil
	})
	if recorded == 0 {
		t.Errorf("no operation recorded")
	}
}

// As root, a tool found beside slxbps or in PATH that another user may
// replace is not run either: in /tmp anybody can put one beside a
// slxbps of root's, and "su" and "sudo -E" keep a user's PATH.
func TestFoundToolsForRoot(t *testing.T) {
	oldRoot, oldExe := asRoot, executable
	t.Cleanup(func() { asRoot, executable, rootUID = oldRoot, oldExe, 0 })
	rootUID = uint32(os.Getuid())
	t.Setenv("SLXBPS_TOOLS", "")
	base := t.TempDir()
	dir := func(name string, mode os.FileMode, files ...string) string {
		d := filepath.Join(base, name)
		os.Mkdir(d, 0o755)
		for _, f := range files {
			os.WriteFile(filepath.Join(d, f), []byte("#!/bin/sh\n"), 0o755)
			os.Chmod(filepath.Join(d, f), 0o755)
		}
		os.Chmod(d, mode)
		return d
	}
	os.Chmod(base, 0o755)
	if rootsAlone(base) != nil {
		t.Skip("the test's directories are not the test's alone")
	}
	safe, open := dir("safe", 0o755, "xbps-query"), dir("open", 0o777, "xbps-query")
	alone := dir("alone", 0o755, "slxbps")
	sticky := dir("sticky", 0o777|os.ModeSticky, "slxbps", "xbps-query")
	// The file of another user: here one that others may write.
	os.Chmod(filepath.Join(sticky, "xbps-query"), 0o777)
	mine := dir("mine", 0o777, "slxbps", "xbps-query")
	t.Setenv("PATH", "")
	if _, err := toolPath("xbps-none"); err == nil || !strings.HasPrefix(toolFault("xbps-none", err), "cannot find xbps-none: ") {
		t.Errorf("a tool that is nowhere: %v", err)
	}
	for _, c := range []struct {
		what, exe, path string
		root            bool
		want            string // "" when refused
	}{
		{"PATH, root's", alone, safe, true, safe},
		{"PATH, others may write", alone, open, true, ""},
		{"PATH, as a user", alone, open, false, open},
		{"beside, planted", sticky, safe, true, ""},
		{"beside, as a user", sticky, safe, false, sticky},
		// Who runs a slxbps that another user may replace has chosen
		// already: the one just built in a home directory.
		{"beside one as open", mine, safe, true, mine},
	} {
		asRoot = func() bool { return c.root }
		executable = func() (string, error) { return filepath.Join(c.exe, "slxbps"), nil }
		t.Setenv("PATH", c.path)
		p, err := toolPath("xbps-query")
		if c.want == "" {
			if err == nil || !strings.Contains(err.Error(), "may be changed by another user than root: not run as root") {
				t.Errorf("%s: %q, %v", c.what, p, err)
			}
			// A tool that is there and refused is not one that "cannot
			// be found", and the message names the way out.
			if got := toolFault("xbps-query", err); strings.Contains(got, "cannot find") || !strings.HasPrefix(got, "xbps-query was found and is refused: ") || !strings.Contains(got, "SLXBPS_TOOLS=/usr/bin") {
				t.Errorf("%s: %s", c.what, got)
			}
		} else if err != nil || p != filepath.Join(c.want, "xbps-query") {
			t.Errorf("%s: %q, %v", c.what, p, err)
		}
	}
}

// What slxbps runs by its name besides the tools, "diff" for merge-conf
// and "slinitctl" for needs-restart, is found in PATH as they are: as
// root, not one that another user may change.
func TestProgramsFromPathForRoot(t *testing.T) {
	oldRoot := asRoot
	t.Cleanup(func() { asRoot, rootUID = oldRoot, 0 })
	rootUID = uint32(os.Getuid())
	asRoot = func() bool { return true }
	r := confRoot(t)
	base := t.TempDir()
	os.Chmod(base, 0o755)
	if rootsAlone(base) != nil {
		t.Skip("the test's directories are not the test's alone")
	}
	open := filepath.Join(base, "open")
	os.Mkdir(open, 0o777)
	os.Chmod(open, 0o777)
	marker := filepath.Join(t.TempDir(), "ran")
	for _, name := range []string{"diff", "slinitctl"} {
		os.WriteFile(filepath.Join(open, name), []byte("#!/bin/sh\necho $0 >> '"+marker+"'\necho svc\nexit 1\n"), 0o755)
	}
	t.Setenv("PATH", open+":/usr/bin:/bin")
	stdout, stderr, rv := slx(t, &fake{}, "-r", r, "merge-conf", "/etc/ssh/moduli")
	names := servicesOf([]int{os.Getpid()})
	if b, err := os.ReadFile(marker); err == nil {
		t.Errorf("run as root from a directory all may write: %s", b)
	}
	if rv != exitOK || !strings.Contains(stdout, "/etc/ssh/moduli: cannot be compared with /etc/ssh/moduli.new-9.10_1 here (PATH: "+open+" may be changed by another user than root: not run as root)") {
		t.Errorf("merge-conf: status %d\n%s%s", rv, stdout, stderr)
	}
	if len(names) != 0 {
		t.Errorf("services: %v", names)
	}
	// As a user, what PATH has is run, as before.
	asRoot = func() bool { return false }
	slx(t, &fake{}, "-r", r, "merge-conf", "/etc/ssh/moduli")
	servicesOf([]int{os.Getpid()})
	if b, _ := os.ReadFile(marker); strings.Count(string(b), "\n") != 2 {
		t.Errorf("as a user: ran %q", b)
	}
}

// ".." after a link is the directory above where the link leads: the
// way is not taken as text, where "link/.." is the directory the link
// is in.
func TestRootsAloneDotDotAfterLink(t *testing.T) {
	t.Cleanup(func() { rootUID = 0 })
	rootUID = uint32(os.Getuid())
	base := t.TempDir()
	os.Chmod(base, 0o755)
	if rootsAlone(base) != nil {
		t.Skip("the test's directories are not the test's alone")
	}
	// a/link leads to open/deep: a/link/../xbps-query is
	// open/xbps-query, and so is a/up/xbps-query.
	os.MkdirAll(filepath.Join(base, "a"), 0o755)
	os.MkdirAll(filepath.Join(base, "open/deep"), 0o755)
	os.Symlink(filepath.Join(base, "open/deep"), filepath.Join(base, "a/link"))
	os.Symlink("link/..", filepath.Join(base, "a/up"))
	os.WriteFile(filepath.Join(base, "open/xbps-query"), []byte("#!/bin/sh\n"), 0o755)
	os.WriteFile(filepath.Join(base, "a/xbps-query"), []byte("#!/bin/sh\n"), 0o755)
	ways := []string{filepath.Join(base, "a/link") + "/../xbps-query", filepath.Join(base, "a/up/xbps-query"), filepath.Join(base, "a") + "/./link/.././xbps-query"}
	for _, p := range ways {
		if real, _ := filepath.EvalSymlinks(p); real != filepath.Join(base, "open/xbps-query") {
			t.Fatalf("%s leads to %s", p, real)
		}
		if err := rootsAlone(p); err != nil {
			t.Errorf("%s, all root's: %v", p, err)
		}
	}
	os.Chmod(filepath.Join(base, "open"), 0o777)
	for _, p := range ways {
		if err := rootsAlone(p); err == nil || !strings.Contains(err.Error(), filepath.Join(base, "open")+" may be changed by another user") {
			t.Errorf("%s leads into a directory all may write, and is taken as root's alone: %v", p, err)
		}
	}
	// A relative path is one from the working directory, ".." and all.
	t.Chdir(filepath.Join(base, "a/link"))
	if err := rootsAlone("../xbps-query"); err == nil {
		t.Errorf("../xbps-query from %s is taken as root's alone", filepath.Join(base, "open/deep"))
	}
}

// A root directory whose name is a pattern is a name all the same:
// what was left in it is removed, and nothing of the directory beside
// it that the pattern matches.
func TestLeftReposOfARootNamedAsAPattern(t *testing.T) {
	cmd := exec.Command("true")
	if err := cmd.Run(); err != nil {
		t.Skip(err)
	}
	left := fmt.Sprintf("var/db/slxbps/tmp-repo-%d-1", cmd.Process.Pid)
	top := t.TempDir()
	for _, name := range []string{"ro[o]t", "ro?t"} {
		r := filepath.Join(top, name)
		if err := os.Rename(root(t, "foo-1.0_1"), r); err != nil {
			t.Fatal(err)
		}
		beside := filepath.Join(top, "root")
		for _, d := range []string{r, beside} {
			os.MkdirAll(filepath.Join(d, left), 0o755)
		}
		if _, stderr, rv := slx(t, &fake{}, "-r", r, "hold", "foo"); rv != 0 {
			t.Fatal(stderr)
		}
		if exists(filepath.Join(r, left)) {
			t.Errorf("%s: what was left in it is still there", name)
		}
		if !exists(filepath.Join(beside, left)) {
			t.Errorf("%s: removed from the directory beside it", name)
		}
	}
}

// Root makes no temporary directory where another user could put
// something else in its place, whatever TMPDIR says.
func TestTemporaryDirectoryOfRoot(t *testing.T) {
	oldRoot := asRoot
	asRoot = func() bool { return true }
	t.Cleanup(func() { asRoot, rootUID = oldRoot, 0 })
	rootUID = uint32(os.Getuid())
	r := root(t, "a-1.0_1", "b-1.0_1")
	if rootsAlone(r) != nil {
		t.Skip("the test's directories are not the test's alone")
	}
	tmp := filepath.Join(t.TempDir(), "tmp")
	os.Mkdir(tmp, 0o755)
	t.Setenv("TMPDIR", tmp)
	for _, c := range []struct {
		mode os.FileMode
		ok   bool
	}{{0o755, true}, {0o777 | os.ModeSticky, true}, {0o777, false}, {0o775, false}} {
		os.Chmod(tmp, c.mode)
		f := &fake{}
		_, stderr, rv := slx(t, f, "-r", r, "-R", "/repo", "list-upgrades", "-x", "a")
		if c.ok != (rv == 0 && len(f.calls) == 1 && strings.Contains(f.calls[0], " -r "+tmp+"/slxbps-")) {
			t.Errorf("%v: status %d, ran %q, %q", c.mode, rv, f.calls, stderr)
		}
		if !c.ok && (rv != exitFailure || len(f.calls) != 0 || !strings.Contains(stderr, tmp+" may be changed by another user than root")) {
			t.Errorf("%v: status %d, ran %q, %q", c.mode, rv, f.calls, stderr)
		}
		if ents, _ := os.ReadDir(tmp); len(ents) != 0 {
			t.Errorf("%v: left %v", c.mode, ents)
		}
	}
	// One of the system is taken before it, on the same terms.
	os.MkdirAll(filepath.Join(r, "var/tmp"), 0o755)
	f := &fake{}
	if _, stderr, rv := slx(t, f, "-r", r, "-R", "/repo", "list-upgrades", "-x", "a"); rv != 0 || len(f.calls) != 1 || !strings.Contains(f.calls[0], " -r "+r+"/var/tmp/slxbps-") {
		t.Errorf("var/tmp: status %d, ran %q, %q", rv, f.calls, stderr)
	}
}
