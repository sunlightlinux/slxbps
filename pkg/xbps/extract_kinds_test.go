package xbps

import (
	"archive/tar"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// What a member can be besides a file, a link and a symlink, and names
// a file system takes badly.
func TestExtractOddMembers(t *testing.T) {
	outside := inRoot(t)
	var ids idCache
	// A device is made by root alone; for anybody else the member is
	// an error and nothing is left in its place.
	if os.Geteuid() != 0 {
		for _, typ := range []byte{tar.TypeChar, tar.TypeBlock} {
			hdr := &tar.Header{Typeflag: typ, Name: "./dev/node", Mode: 0o666, Devmajor: 1, Devminor: 3}
			if rv := extractEntry(hdr, strings.NewReader(""), hdr.Name, false, &ids); rv != syscall.EPERM {
				t.Errorf("device (type %c) = %v, want EPERM", typ, rv)
			}
			if _, err := os.Lstat("dev/node"); err == nil {
				t.Errorf("device (type %c) left something", typ)
			}
		}
	}
	// A FIFO is made with the member's permissions, nothing more.
	hdr := &tar.Header{Typeflag: tar.TypeFifo, Name: "./run/fifo", Mode: 0o640, ModTime: time.Unix(1700000000, 0)}
	if rv := extractEntry(hdr, strings.NewReader(""), hdr.Name, false, &ids); rv != 0 {
		t.Fatalf("fifo = %v", rv)
	}
	if st, _ := os.Lstat("run/fifo"); st.Mode()&os.ModeNamedPipe == 0 || st.Mode().Perm() != 0o640 {
		t.Errorf("fifo is %v", st.Mode())
	}
	// A name longer than a path can be, or with a component longer
	// than a name can be, is the system's error.
	for _, name := range []string{"./" + strings.Repeat("a", 256), "./" + strings.Repeat("d/", 2500) + "f"} {
		hdr, r := regular(name, "x")
		if rv := extractEntry(hdr, r, name, false, &ids); rv != syscall.ENAMETOOLONG {
			t.Errorf("extractEntry(%d bytes) = %v, want ENAMETOOLONG", len(name), rv)
		}
	}
	// A newline is a character like another.
	hdr, r := regular("./a\nb", "x")
	if rv := extractEntry(hdr, r, hdr.Name, false, &ids); rv != 0 {
		t.Errorf("name with a newline = %v", rv)
	}
	if _, err := os.Lstat("a\nb"); err != nil {
		t.Error(err)
	}
	// The same name twice: the second member replaces the first, and
	// a directory in a file's place goes only when it is empty.
	os.MkdirAll("full/sub", 0o755)
	hdr, r = regular("./full", "x")
	if rv := extractEntry(hdr, r, hdr.Name, false, &ids); rv != syscall.ENOTEMPTY {
		t.Errorf("a file over a directory that is not empty = %v, want ENOTEMPTY", rv)
	}
	empty(t, outside)
}

// Extended attributes of a member (a file capability, say) are not
// restored: upstream does not ask libarchive for them.
func TestExtractIgnoresXattrs(t *testing.T) {
	inRoot(t)
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	hdr := &tar.Header{Typeflag: tar.TypeReg, Name: "./usr/bin/cap", Mode: 0o755, Size: 1, Format: tar.FormatPAX,
		PAXRecords: map[string]string{
			"SCHILY.xattr.user.slxbps.test":    "v",
			"SCHILY.xattr.security.capability": "\x01\x00\x00\x02\x00\x20\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00",
			"LIBARCHIVE.xattr.user.other":      "dg==",
		}}
	if err := tw.WriteHeader(hdr); err != nil {
		t.Fatal(err)
	}
	tw.Write([]byte("x"))
	tw.Close()
	tr := tar.NewReader(&buf)
	got, err := tr.Next()
	if err != nil {
		t.Fatal(err)
	}
	var ids idCache
	if rv := extractEntry(got, tr, got.Name, os.Geteuid() == 0, &ids); rv != 0 {
		t.Fatalf("extractEntry = %v", rv)
	}
	list := make([]byte, 1024)
	n, err := unix.Llistxattr("usr/bin/cap", list)
	if err != nil {
		t.Skipf("no extended attributes here: %v", err)
	}
	for _, name := range strings.Split(string(list[:n]), "\x00") {
		if strings.HasPrefix(name, "user.") || name == "security.capability" {
			t.Errorf("the file has the attribute %q", name)
		}
	}
}

type failAfter struct {
	n   int
	err error
}

func (f *failAfter) Read(p []byte) (int, error) {
	if f.n == 0 {
		return 0, f.err
	}
	if len(p) > f.n {
		p = p[:f.n]
	}
	f.n -= len(p)
	return len(p), nil
}

// A member that cannot be written whole is an error with the system's
// reason, never a shorter file that counts as extracted.
func TestExtractShortWriteIsAnError(t *testing.T) {
	inRoot(t)
	var ids idCache
	hdr, _ := regular("./lib/big", "")
	hdr.Size = 1 << 20
	if rv := extractEntry(hdr, &failAfter{4096, syscall.ENOSPC}, hdr.Name, false, &ids); rv != syscall.ENOSPC {
		t.Errorf("extractEntry = %v, want ENOSPC", rv)
	}
	if rv := extractEntry(hdr, &failAfter{4096, errors.New("corrupt")}, hdr.Name, false, &ids); rv == 0 {
		t.Error("a member whose data cannot be read was extracted")
	}
	if rv := extractEntry(hdr, &failAfter{4096, io.ErrUnexpectedEOF}, hdr.Name, false, &ids); rv == 0 {
		t.Error("a member that ends early was extracted")
	}
}

// A file that is there with the package's contents is not written
// again and takes the package's mode. A symlink in a file's place is
// not that file: it is removed and the member extracted, and what it
// pointed to, in the root directory or outside it, keeps its mode and
// its contents.
func TestUnpackDoesNotChmodThroughALink(t *testing.T) {
	outside := inRoot(t)
	victim := filepath.Join(outside, "same")
	if err := os.WriteFile(victim, []byte("same"), 0o600); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll("usr/bin", 0o755)
	os.WriteFile("usr/bin/real", []byte("same"), 0o600)
	os.WriteFile("usr/bin/plain", []byte("same"), 0o600)
	if err := os.Symlink(victim, "usr/bin/x"); err != nil {
		t.Fatal(err)
	}
	os.Symlink("real", "usr/bin/in")
	if rv := unpackMembers(t, map[string]os.FileMode{"/usr/bin/x": 0o4755, "/usr/bin/in": 0o755, "/usr/bin/plain": 0o755}, nil, "same"); rv != 0 {
		t.Fatalf("unpackArchive = %d", rv)
	}
	for f, want := range map[string]os.FileMode{victim: 0o600, "usr/bin/real": 0o600, "usr/bin/plain": 0o755, "usr/bin/in": 0o755} {
		st, err := os.Lstat(f)
		if err != nil || !st.Mode().IsRegular() || st.Mode().Perm() != want {
			t.Errorf("%s: %v, %v; want a regular file of mode %o", f, st.Mode(), err, want)
		}
	}
	if st, err := os.Lstat("usr/bin/x"); err != nil || !st.Mode().IsRegular() {
		t.Errorf("usr/bin/x: %v, %v", st, err)
	}
}

// A configuration file in whose place is a symlink is installed beside
// it, as "<file>.new-<version>": the symlink stays and what it points
// to is not written. One below a directory that is a symlink is
// extracted like any member: the symlink goes, a directory is made.
func TestUnpackConfFileAndSymlinks(t *testing.T) {
	outside := inRoot(t)
	victim := filepath.Join(outside, "conf")
	if err := os.WriteFile(victim, []byte("theirs"), 0o600); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll("etc", 0o755)
	if err := os.Symlink(victim, "etc/t.conf"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, "etc/t.d"); err != nil {
		t.Fatal(err)
	}
	if rv := unpackMembers(t, nil, map[string]os.FileMode{"/etc/t.conf": 0o644, "/etc/t.d/conf": 0o644}, "new"); rv != 0 {
		t.Fatalf("unpackArchive = %d", rv)
	}
	if tgt, err := os.Readlink("etc/t.conf"); err != nil || tgt != victim {
		t.Errorf("etc/t.conf: %q, %v", tgt, err)
	}
	for _, f := range []string{"etc/t.conf.new-1.0_1", "etc/t.d/conf"} {
		if b, err := os.ReadFile(f); err != nil || string(b) != "new" {
			t.Errorf("%s: %q, %v", f, b, err)
		}
	}
	if st, err := os.Lstat("etc/t.d"); err != nil || !st.IsDir() {
		t.Errorf("etc/t.d: %v, %v", st, err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "theirs" {
		t.Errorf("the file outside the root directory was written: %q", b)
	}
	if ents, _ := os.ReadDir(outside); len(ents) != 1 {
		t.Errorf("outside the root directory: %v", ents)
	}
}

// The owner of a member is the user and the group its header names, as
// the system the tool runs on knows them, and the numbers only for a
// name that is empty or that nobody has: libarchive's standard lookup.
func TestIDCacheNamesBeforeNumbers(t *testing.T) {
	var ids idCache
	for _, c := range []struct {
		name string
		id   int
		want int
	}{{"root", 4321, 0}, {"", 4321, 4321}, {"no-such-user-slxbps", 4321, 4321}} {
		if got := ids.uid(c.name, c.id); got != c.want {
			t.Errorf("uid(%q, %d) = %d, want %d", c.name, c.id, got, c.want)
		}
		if got := ids.gid(c.name, c.id); got != c.want {
			t.Errorf("gid(%q, %d) = %d, want %d", c.name, c.id, got, c.want)
		}
	}
}
