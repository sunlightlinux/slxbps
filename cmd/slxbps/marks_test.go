package main

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// A note is replaced and not written over: on a full disk, or without
// power, the names an earlier run left in it are still there.
func TestNoteReplacedWhole(t *testing.T) {
	dir := t.TempDir()
	note, before := filepath.Join(dir, "hold-lifted"), filepath.Join(dir, "before")
	if err := writeNote(note, []string{"a"}); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(note, before); err != nil {
		t.Fatal(err)
	}
	if err := writeNote(note, []string{"a", "b"}); err != nil {
		t.Fatal(err)
	}
	if was := notedNames(before); !slices.Equal(was, []string{"a"}) {
		t.Errorf("the note was written over in place: %q", was)
	}
	if now := notedNames(note); !slices.Equal(now, []string{"a", "b"}) {
		t.Errorf("the note has %q", now)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 2 {
		t.Errorf("%d files are left, want the note and the link", len(ents))
	}
}

// A note that cannot be cleared is said: the names in it would have
// their marks changed again by the next operation.
func TestNoteNotCleared(t *testing.T) {
	r := root(t, "a-1.0_1")
	note := filepath.Join(r, heldNotePath)
	// A directory that is not empty is not removed, by root neither.
	stuck := func(tool string) {
		if tool == "xbps-install" {
			os.Remove(note)
			os.MkdirAll(filepath.Join(note, "x"), 0o755)
		}
	}
	f := &fake{}
	var out, errb strings.Builder
	e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb}
	e.run = func(tool string, args []string, w io.Writer) int {
		stuck(tool)
		return f.run(tool, args, w)
	}
	dispatch(e, []string{"-r", r, "-R", "/repo", "-y", "--no-history", "upgrade", "-x", "a"})
	if !strings.Contains(errb.String(), note) || !strings.Contains(errb.String(), "remove the file") {
		t.Errorf("a note that stays is not said: %q", errb.String())
	}
}

// Whoever cannot take the lock repairs nothing: what the notes have may
// be the doing of an operation that runs.
func TestNotesLeftWithoutTheLock(t *testing.T) {
	r := root(t, "a-1.0_1")
	note := filepath.Join(r, heldNotePath)
	os.MkdirAll(filepath.Dir(note), 0o755)
	os.WriteFile(note, []byte("a\n"), 0o644)
	// The lock as root's: no user may open it.
	lock := filepath.Join(r, lockPath)
	os.WriteFile(lock, nil, 0o600)
	os.Chmod(lock, 0)
	if f, err := os.OpenFile(lock, os.O_RDWR, 0); err == nil {
		f.Close()
		t.Skip("as root every file can be opened")
	}
	f := &fake{}
	_, stderr, _ := slx(t, f, "-r", r, "-R", "/repo", "--no-history", "-y", "upgrade")
	if strings.Contains(strings.Join(f.calls, "|"), "unhold") || strings.Contains(stderr, "interrupted") || !slices.Equal(notedNames(note), []string{"a"}) {
		t.Errorf("without the lock: ran %q, %q, the note has %q", f.calls, stderr, notedNames(note))
	}
}

// Installing a file is an operation as any other: what an interrupted
// one left is put right first.
func TestInstallFilePutsNotesRight(t *testing.T) {
	r := root(t, "a-1.0_1")
	note := filepath.Join(r, heldNotePath)
	os.MkdirAll(filepath.Dir(note), 0o755)
	os.WriteFile(note, []byte("a\n"), 0o644)
	t.Setenv("XBPS_ARCH", "x86_64")
	file := binpkg(t, filepath.Join(t.TempDir(), "new.xbps"), "new-1.0_1", "noarch")
	f := &fake{}
	_, stderr, _ := slx(t, f, "-r", r, "--no-history", "-y", "install", file)
	if !slices.Contains(f.calls, "xbps-pkgdb -r "+r+" -m unhold -- a") || !strings.Contains(stderr, "interrupted") {
		t.Errorf("ran %q, %q", f.calls, stderr)
	}
}

// What a run that was killed was writing goes with the next operation,
// and nothing else in the directory does.
func TestLeftTemporaryFiles(t *testing.T) {
	r := root(t, "a-1.0_1")
	dir := filepath.Join(r, statePath)
	os.MkdirAll(filepath.Join(dir, ".note-dir"), 0o755)
	for _, f := range []string{".note-123", ".slxbps-123", "other"} {
		os.WriteFile(filepath.Join(dir, f), []byte("x"), 0o600)
	}
	slx(t, &fake{}, "-r", r, "--no-history", "hold", "a")
	var left []string
	ents, _ := os.ReadDir(dir)
	for _, de := range ents {
		left = append(left, de.Name())
	}
	if !slices.Equal(left, []string{".note-dir", "lock", "other"}) {
		t.Errorf("left: %q", left)
	}
}

// A note that is taken away is gone from the disk too: there again
// after a power loss, the next operation would change marks by it.
func TestNoteRemovalIsSynced(t *testing.T) {
	note := filepath.Join(t.TempDir(), "hold-lifted")
	old := syncDir
	t.Cleanup(func() { syncDir = old })
	var there []bool
	syncDir = func(dir string) {
		_, err := os.Lstat(note)
		there = append(there, err == nil)
	}
	for _, names := range [][]string{{"a"}, nil, nil} {
		if err := writeNote(note, names); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(there, []bool{true, false}) {
		t.Errorf("the note, when its directory was synced: %v", there)
	}
}

// Without the lock, a file under a temporary name may be a note that
// another slxbps writes now.
func TestNoteLeavesOthersFiles(t *testing.T) {
	dir := t.TempDir()
	other := filepath.Join(dir, noteTemp+"other")
	os.WriteFile(other, []byte("b\n"), 0o600)
	if err := writeNote(filepath.Join(dir, "hold-lifted"), []string{"a"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(other); err != nil {
		t.Error("the note that another writes was removed")
	}
}

// A FIFO in place of a file of slxbps, in a root directory that others
// may write, is refused and not waited on; so is a link.
func TestStateFilesAreRegular(t *testing.T) {
	for _, c := range []struct {
		path string
		says bool
		args []string
	}{
		{"history/00000002.plist", true, []string{"history"}},
		{"history/00000002.plist", true, []string{"history", "2"}},
		{"history/00000002.plist", false, []string{"--json", "status"}},
		{"history/00000002.plist", true, []string{"-y", "history", "--undo"}},
		{"history/00000002.plist", false, []string{"hold", "a"}},
		{"held-for-upgrade", false, []string{"hold", "a"}},
		{"hold-lifted", false, []string{"hold", "a"}},
		{"repo-index", false, []string{"update-repo"}},
		{"repo-news", true, []string{"list-newest"}},
	} {
		for _, link := range []bool{false, true} {
			r := root(t, "a-1.0_1")
			slx(t, &fake{}, "-r", r, "snapshot")
			path := filepath.Join(r, statePath, c.path)
			os.MkdirAll(filepath.Dir(path), 0o755)
			os.Remove(path)
			fifo := path
			if link {
				fifo = filepath.Join(t.TempDir(), "fifo")
				os.Symlink(fifo, path)
			}
			if err := syscall.Mkfifo(fifo, 0o644); err != nil {
				t.Fatal(err)
			}
			line := strings.Join(c.args, " ")
			done := make(chan string, 1)
			go func() {
				_, stderr, _ := slx(t, &fake{}, append([]string{"-r", r}, c.args...)...)
				done <- stderr
			}()
			select {
			case stderr := <-done:
				if c.says && !strings.Contains(stderr, "not a regular file") {
					t.Errorf("%s with %s a FIFO (through a link: %v): %q", line, c.path, link, stderr)
				}
			case <-time.After(5 * time.Second):
				t.Errorf("%s waits on a FIFO that is %s (through a link: %v)", line, c.path, link)
				// Its reader goes on, for the test to end.
				if f, err := os.OpenFile(fifo, os.O_RDWR, 0); err == nil {
					defer f.Close()
				}
			}
		}
	}
}

// While a way back installs, the marks of what it installs are noted: one
// killed before it set them leaves the note, and the next operation sets
// them on what is at the version noted, and says so. A query and a dry run
// do not, and when the way back ends by itself the note is gone.
func TestMarksToSet(t *testing.T) {
	r := takebackRoot(t, "a-1.1_1", "b-1.1_1 a")
	path := filepath.Join(r, "var/db/slxbps/marks-to-set")
	note := func() string {
		data, _ := os.ReadFile(path)
		return string(data)
	}
	for _, fail := range [][]string{nil, {"xbps-install -r"}} {
		f := &tools{fail: fail}
		during := "the tool was not run"
		var errb strings.Builder
		e := &env{stdin: strings.NewReader(""), stdout: io.Discard, stderr: &errb, run: func(tool string, args []string, w io.Writer) int {
			if tool == "xbps-install" && !slices.Contains(args, "-n") {
				during = note()
			}
			return f.run(tool, args, w)
		}}
		dispatch(e, []string{"-r", r, "-y", "--no-history", "history", "-t", "1"})
		if !strings.Contains(during, "a-1.0_1") || strings.Contains(during, "1.1_1") {
			t.Errorf("fail %q: while xbps-install ran, the note had %q\nran %q", fail, during, f.calls)
		}
		if exists(path) {
			t.Errorf("fail %q: afterwards the note had %q; stderr %q", fail, note(), errb.String())
		}
	}

	// b is not at the version noted, and gone is not there.
	const left = "a-1.1_1 automatic hold\nb-1.0_1 automatic\ngone-1.0_1 automatic\n--rootdir=/ hold\n"
	p := "xbps-pkgdb -r " + r
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(path, []byte(left), 0o644)
	for _, line := range []string{"list-installed", "-n remove b"} {
		f := &fake{}
		slx(t, f, append([]string{"-r", r}, strings.Fields(line)...)...)
		if strings.Contains(strings.Join(f.calls, "|"), "xbps-pkgdb") || note() != left {
			t.Errorf("%s: ran %q, note %q", line, f.calls, note())
		}
	}
	// One that cannot be set: the note stays.
	f := &fake{answers: map[string]struct {
		out string
		rv  int
	}{p + " -m hold -- a": {rv: 2}}}
	if _, stderr, _ := slx(t, f, "-r", r, "--no-history", "repolock", "b"); note() != left || !strings.Contains(stderr, "setting the marks failed with 2") {
		t.Errorf("a mark that cannot be set: note %q, stderr %q", note(), stderr)
	}
	f = &fake{}
	_, stderr, rv := slx(t, f, "-r", r, "--no-history", "repolock", "b")
	want := []string{p + " -m auto -- a", p + " -m hold -- a", p + " -m repolock -- b"}
	if rv != 0 || !slices.Equal(f.calls, want) || exists(path) || !strings.Contains(stderr, "setting the marks that an interrupted slxbps was to set: a\n") {
		t.Errorf("status %d, note %q, stderr %q\n ran %q\nwant %q", rv, note(), stderr, f.calls, want)
	}
}

// The marks that the next operation sets for an interrupted one are no
// change of their own: --undo takes back the operation that was
// interrupted, and not the marks alone.
func TestUndoAfterMarksPutRight(t *testing.T) {
	r := root(t, "z-1.0_1")
	snap := func() {
		if _, stderr, rv := slx(t, &fake{}, "-r", r, "history", "-s"); rv != 0 {
			t.Fatal(stderr)
		}
	}
	snap() // 1
	setPkgdb(t, r, "z-1.0_1", "e-1.0_1")
	snap() // 2 external, and 3, as e is without its mark
	path := filepath.Join(r, "var/db/slxbps/marks-to-set")
	os.WriteFile(path, []byte("e-1.0_1 automatic\n"), 0o644)
	f := &tools{}
	var out, errb strings.Builder
	e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: func(tool string, args []string, w io.Writer) int {
		if tool == "xbps-pkgdb" && slices.Contains(args, "auto") {
			setPkgdb(t, r, "z-1.0_1", "e-1.0_1 +auto")
		}
		return f.run(tool, args, w)
	}}
	rv := dispatch(e, []string{"-r", r, "-y", "history", "--undo"})
	if rv != 0 || !strings.Contains(out.String(), "after operation 1 ") || !strings.Contains(out.String(), "  removed    e-1.0_1\n") || exists(path) {
		t.Errorf("status %d, ran %q\n%s%s", rv, f.calls, out.String(), errb.String())
	}
}
