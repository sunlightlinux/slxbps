package main

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// The temporary directory of -O is a name in a directory that belongs
// to the caller, and the tool removes it as root when the command has
// ended. If the name is a symbolic link by then, what is emptied is
// still the directory the tool made, not what the link points to.
func TestCleanupOverlayfsNotThroughALink(t *testing.T) {
	d := t.TempDir()
	victim := filepath.Join(d, "victim")
	if err := os.MkdirAll(filepath.Join(victim, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"f", "sub/g"} {
		if err := os.WriteFile(filepath.Join(victim, f), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	defer func() { tmpdir, tmpdirFd, overlayfsOnTmpfs = "", -1, false }()
	overlayfsOnTmpfs = false
	var err error
	if tmpdir, err = mkdtemp(filepath.Join(d, "root.")); err != nil {
		t.Fatal(err)
	}
	// What the command leaves in it.
	if err := os.MkdirAll(filepath.Join(tmpdir, "upperdir", "a"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpdir, "upperdir", "a", "f"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	// The caller, meanwhile.
	moved := filepath.Join(d, "moved")
	if err := os.Rename(tmpdir, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(victim, tmpdir); err != nil {
		t.Fatal(err)
	}

	cleanupOverlayfs()

	for _, f := range []string{"f", "sub/g"} {
		if _, err := os.Stat(filepath.Join(victim, f)); err != nil {
			t.Errorf("the cleanup went through the symbolic link: %v", err)
		}
	}
	if names, _ := os.ReadDir(moved); len(names) != 0 {
		t.Errorf("the directory that was made still has %d entries", len(names))
	}
	if fi, err := os.Lstat(tmpdir); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link that took the name was touched: %v", err)
	}
}

// Without interference the directory is emptied and removed.
func TestCleanupOverlayfs(t *testing.T) {
	d := t.TempDir()
	defer func() { tmpdir, tmpdirFd, overlayfsOnTmpfs = "", -1, false }()
	var err error
	if tmpdir, err = mkdtemp(filepath.Join(d, "root.")); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll(filepath.Join(tmpdir, "upperdir", "a", "b"), 0o755)
	os.MkdirAll(filepath.Join(tmpdir, "workdir", "work"), 0o755)
	os.WriteFile(filepath.Join(tmpdir, "upperdir", "a", "f"), nil, 0o644)
	os.Symlink("/etc", filepath.Join(tmpdir, "upperdir", "etc"))
	cleanupOverlayfs()
	if _, err := os.Lstat(tmpdir); !os.IsNotExist(err) {
		t.Errorf("%s is still there: %v", tmpdir, err)
	}
	if _, err := os.Stat("/etc/passwd"); err != nil {
		t.Errorf("a symbolic link in the tree was followed: %v", err)
	}
}

// walkDir visits what upstream's walk_dir() visits, in its order, and
// names the entries as it does.
func TestWalkDirOrder(t *testing.T) {
	d := t.TempDir()
	os.MkdirAll(filepath.Join(d, "b", "y"), 0o755)
	os.MkdirAll(filepath.Join(d, "a"), 0o755)
	os.WriteFile(filepath.Join(d, "b", "x"), nil, 0o644)
	os.WriteFile(filepath.Join(d, "c"), nil, 0o644)
	os.Symlink("b", filepath.Join(d, "l"))
	fd, err := unix.Open(d, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		t.Fatal(err)
	}
	var seen []string
	r, e := walkDir(fd, "T", func(dirfd int, name, fpath string, st *unix.Stat_t) int {
		var st2 unix.Stat_t
		if err := unix.Fstatat(dirfd, name, &st2, unix.AT_SYMLINK_NOFOLLOW); err != nil || st2.Ino != st.Ino {
			t.Errorf("%s: %s is not in the directory given: %v", fpath, name, err)
		}
		seen = append(seen, fpath)
		return 0
	})
	if r != 0 || e != 0 {
		t.Fatalf("walkDir = %d, %v", r, e)
	}
	want := []string{"T/l", "T/c", "T/b/y", "T/b/x", "T/b", "T/a"}
	if len(seen) != len(want) {
		t.Fatalf("visited %q, want %q", seen, want)
	}
	for i := range want {
		if seen[i] != want[i] {
			t.Fatalf("visited %q, want %q", seen, want)
		}
	}
}

// mkdtemp refuses a directory that is not the one it made.
func TestOpenOwnDir(t *testing.T) {
	d := t.TempDir()
	os.Mkdir(filepath.Join(d, "dir"), 0o700)
	os.Symlink("dir", filepath.Join(d, "link"))
	os.WriteFile(filepath.Join(d, "file"), nil, 0o600)
	if fd, err := openOwnDir(filepath.Join(d, "dir")); err != nil {
		t.Errorf("a directory of this user: %v", err)
	} else {
		unix.Close(fd)
	}
	for _, n := range []string{"link", "file", "nonexistent"} {
		if fd, err := openOwnDir(filepath.Join(d, n)); err == nil {
			unix.Close(fd)
			t.Errorf("%s was opened", n)
		}
	}
	if os.Geteuid() != 0 {
		if fd, err := openOwnDir("/"); err == nil {
			unix.Close(fd)
			t.Errorf("a directory of another user was opened")
		}
	}
}

// The child acts on what its parent wrote only when all of it is
// there: a parent that was killed before it wrote leaves an empty
// message, and the mounts would be made on "" + "/proc" and on the
// caller's destinations counted from /.
func TestParseHandoff(t *testing.T) {
	d := t.TempDir()
	fd, err := unix.Open(d, unix.O_RDONLY|unix.O_DIRECTORY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer unix.Close(fd)
	var st unix.Stat_t
	unix.Fstat(fd, &st)

	root, td, dev, ino, ok := parseHandoff(handoff("/a/b", d, fd))
	if !ok || root != "/a/b" || td != d || dev != uint64(st.Dev) || ino != st.Ino {
		t.Errorf("with -O: %q %q %d %d %v", root, td, dev, ino, ok)
	}
	root, td, _, _, ok = parseHandoff(handoff("/a/b", "", -1))
	if !ok || root != "/a/b" || td != "" {
		t.Errorf("without -O: %q %q %v", root, td, ok)
	}
	whole := handoff("/a/b", d, fd)
	for n := 0; n < len(whole); n++ {
		if root, td, _, _, ok := parseHandoff(whole[:n]); ok {
			t.Errorf("accepted %q as %q, %q", whole[:n], root, td)
		}
	}
	for _, msg := range []string{"", "\x00", "\x00\x000\x000\x00", "/\x00\x000\x000\x00", "a/b\x00\x000\x000\x00",
		"/a\x00rel\x000\x000\x00", "/a\x00\x00x\x000\x00", "/a\x00\x000\x00\x00", "/a\x00\x00-1\x000\x00",
		"/a\x00\x000\x000\x00x", "/a\x00\x000\x000\x00\x00", "/a", "/a\x00/t\x00"} {
		if _, _, _, _, ok := parseHandoff([]byte(msg)); ok {
			t.Errorf("accepted %q", msg)
		}
	}
}
