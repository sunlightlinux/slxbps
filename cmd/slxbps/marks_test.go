package main

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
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
