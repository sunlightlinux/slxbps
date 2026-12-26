package xbps

import (
	"archive/tar"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

func TestCleanMemberPath(t *testing.T) {
	for _, c := range []struct {
		in, want string
		ok       bool
	}{
		{"./usr/bin/a", "usr/bin/a", true},
		{"./usr//bin/./a", "usr/bin/a", true},
		{"/etc/passwd", "", false},
		{"./../etc/passwd", "", false},
		{"./usr/../../etc", "", false},
		{"..", "", false},
		{"./", "", false},
		{".", "", false},
		{"", "", false},
		{"./..a/b..", "..a/b..", true},
	} {
		got, ok := cleanMemberPath(c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("cleanMemberPath(%q) = %q, %v; want %q, %v", c.in, got, ok, c.want, c.ok)
		}
	}
}

// inRoot runs the test in a new "root" directory beside a directory
// "outside", which nothing extracted may touch.
func inRoot(t *testing.T) (outside string) {
	t.Helper()
	top := t.TempDir()
	outside = filepath.Join(top, "outside")
	root := filepath.Join(top, "root")
	for _, d := range []string{outside, root} {
		if err := os.Mkdir(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(root)
	return outside
}

func regular(name, data string) (*tar.Header, *strings.Reader) {
	return &tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: 0o644, Size: int64(len(data)),
		ModTime: time.Unix(1700000000, 0)}, strings.NewReader(data)
}

func empty(t *testing.T, dir string) {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(ents) != 0 {
		t.Errorf("%s was written to: %v", dir, ents)
	}
}

func TestExtractRegular(t *testing.T) {
	inRoot(t)
	var ids idCache
	hdr, r := regular("./usr/bin/a", "data\n")
	hdr.Mode = 0o750
	if rv := extractEntry(hdr, r, hdr.Name, false, &ids); rv != 0 {
		t.Fatalf("extractEntry = %v", rv)
	}
	st, err := os.Stat("usr/bin/a")
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o750 || st.ModTime().Unix() != 1700000000 || st.Size() != 5 {
		t.Errorf("mode %v, mtime %d, size %d", st.Mode(), st.ModTime().Unix(), st.Size())
	}
	// The directories made on the way have the umask's permissions.
	if st, _ := os.Stat("usr/bin"); st.Mode().Perm() != 0o777&^os.FileMode(currentUmask()) {
		t.Errorf("parent mode %v", st.Mode())
	}
	// What was there is replaced, not written through.
	hdr, r = regular("./usr/bin/a", "new\n")
	if rv := extractEntry(hdr, r, hdr.Name, false, &ids); rv != 0 {
		t.Fatalf("second extractEntry = %v", rv)
	}
	if b, _ := os.ReadFile("usr/bin/a"); string(b) != "new\n" {
		t.Errorf("content %q", b)
	}
}

func currentUmask() int {
	m := syscall.Umask(0)
	syscall.Umask(m)
	return m
}

// A member whose path leaves the root directory is refused and writes
// nothing.
func TestExtractRefusesDotDot(t *testing.T) {
	outside := inRoot(t)
	var ids idCache
	for _, name := range []string{"./../outside/x", "./a/../../outside/x", "../outside/x"} {
		hdr, r := regular(name, "x")
		if rv := extractEntry(hdr, r, name, false, &ids); rv != syscall.EINVAL {
			t.Errorf("extractEntry(%q) = %v, want EINVAL", name, rv)
		}
	}
	empty(t, outside)
	empty(t, ".")
}

// A symlink on the way to a member, or in its place, is replaced: what
// it points to is not written.
func TestExtractDoesNotFollowSymlinks(t *testing.T) {
	outside := inRoot(t)
	var ids idCache
	if err := os.Symlink(outside, "dir"); err != nil {
		t.Fatal(err)
	}
	hdr, r := regular("./dir/sub/file", "x")
	if rv := extractEntry(hdr, r, hdr.Name, false, &ids); rv != 0 {
		t.Fatalf("extractEntry = %v", rv)
	}
	if st, err := os.Lstat("dir"); err != nil || !st.IsDir() {
		t.Errorf("dir is not a directory now: %v %v", st, err)
	}
	target := filepath.Join(outside, "target")
	os.WriteFile(target, []byte("keep"), 0o644)
	if err := os.Symlink(target, "link"); err != nil {
		t.Fatal(err)
	}
	hdr, r = regular("./link", "overwritten")
	if rv := extractEntry(hdr, r, hdr.Name, false, &ids); rv != 0 {
		t.Fatalf("extractEntry = %v", rv)
	}
	if b, _ := os.ReadFile(target); string(b) != "keep" {
		t.Errorf("the symlink's target was written: %q", b)
	}
	if st, _ := os.Lstat("link"); !st.Mode().IsRegular() {
		t.Errorf("link is %v", st.Mode())
	}
	if ents, _ := os.ReadDir(outside); len(ents) != 1 {
		t.Errorf("outside: %v", ents)
	}
}

// A hard link names a file of the root directory, however it is
// written, and is not made through a symlink.
func TestExtractHardlink(t *testing.T) {
	outside := inRoot(t)
	var ids idCache
	hdr, r := regular("./a/one", "x")
	if rv := extractEntry(hdr, r, hdr.Name, false, &ids); rv != 0 {
		t.Fatal(rv)
	}
	link := &tar.Header{Typeflag: tar.TypeLink, Name: "./a/two", Linkname: "./a/one"}
	if rv := extractEntry(link, strings.NewReader(""), link.Name, false, &ids); rv != 0 {
		t.Fatalf("hard link: %v", rv)
	}
	s1, _ := os.Stat("a/one")
	s2, _ := os.Stat("a/two")
	if !os.SameFile(s1, s2) {
		t.Error("a/two is not a link to a/one")
	}
	secret := filepath.Join(outside, "secret")
	os.WriteFile(secret, []byte("s"), 0o600)
	for _, target := range []string{"../outside/secret", secret} {
		link := &tar.Header{Typeflag: tar.TypeLink, Name: "./stolen", Linkname: target}
		if rv := extractEntry(link, strings.NewReader(""), link.Name, false, &ids); rv == 0 {
			t.Errorf("hard link to %q was made", target)
		}
	}
	os.Symlink(outside, "out")
	link = &tar.Header{Typeflag: tar.TypeLink, Name: "./stolen", Linkname: "./out/secret"}
	if rv := extractEntry(link, strings.NewReader(""), link.Name, false, &ids); rv == 0 {
		t.Error("hard link through a symlink was made")
	}
	if _, err := os.Lstat("stolen"); err == nil {
		t.Error("stolen exists")
	}
	// A symlink can have a second name: the link is to it, not to
	// what it points to, and it stays.
	os.Symlink("one", "a/sym")
	link = &tar.Header{Typeflag: tar.TypeLink, Name: "./a/sym2", Linkname: "./a/sym"}
	if rv := extractEntry(link, strings.NewReader(""), link.Name, false, &ids); rv != 0 {
		t.Fatalf("hard link to a symlink: %v", rv)
	}
	for _, n := range []string{"a/sym", "a/sym2"} {
		if tgt, err := os.Readlink(n); err != nil || tgt != "one" {
			t.Errorf("%s: %q, %v", n, tgt, err)
		}
	}
}

func TestExtractSymlinkAndSetID(t *testing.T) {
	inRoot(t)
	var ids idCache
	sym := &tar.Header{Typeflag: tar.TypeSymlink, Name: "./l", Linkname: "../anything", ModTime: time.Unix(1700000000, 0)}
	if rv := extractEntry(sym, strings.NewReader(""), sym.Name, false, &ids); rv != 0 {
		t.Fatal(rv)
	}
	if tgt, _ := os.Readlink("l"); tgt != "../anything" {
		t.Errorf("target %q", tgt)
	}
	if st, _ := os.Lstat("l"); st.ModTime().Unix() != 1700000000 {
		t.Errorf("mtime of the link itself: %d", st.ModTime().Unix())
	}
	if os.Geteuid() == 0 {
		return
	}
	// Set-uid for another user is not what the file gets.
	hdr, r := regular("./suid", "x")
	hdr.Mode = 0o4755
	hdr.Uid, hdr.Uname = 0, "root"
	if rv := extractEntry(hdr, r, hdr.Name, false, &ids); rv != 0 {
		t.Fatal(rv)
	}
	if st, _ := os.Stat("suid"); st.Mode()&os.ModeSetuid != 0 || st.Mode().Perm() != 0o755 {
		t.Errorf("mode %v", st.Mode())
	}
}

func TestAddMissingReqdep(t *testing.T) {
	h := &Handle{}
	h.transactionInit()
	mdeps := h.transd.GetArray("missing_deps")
	if rv := h.addMissingReqdep("foo>=1.0"); rv != 0 {
		t.Fatalf("first = %d", rv)
	}
	if got := mdeps.Strings(); len(got) != 1 || got[0] != "MISSING: foo>=1.0" {
		t.Fatalf("missing_deps = %v", got)
	}
}

func TestLibfetchCode(t *testing.T) {
	for _, c := range []struct {
		err  error
		want int
	}{
		{&FetchError{Status: 404}, 16},
		{&FetchError{Status: 403}, 2},
		{&FetchError{Status: 500}, 13},
		{&FetchError{Status: 503}, 14},
		{&FetchError{Status: 400}, 11},
		{syscall.ECONNREFUSED, 3},
		{syscall.ENOENT, 16},
		{syscall.EIO, 17},
		{errMalformedURL, 18},
	} {
		if got := libfetchCode(c.err); got != c.want {
			t.Errorf("libfetchCode(%v) = %d, want %d", c.err, got, c.want)
		}
	}
}

func TestTransactionStore(t *testing.T) {
	h := &Handle{}
	h.transactionInit()
	pkgs := h.transd.GetArray("packages")
	mk := func(pkgver string) *plist.Dict {
		d := plist.NewDict()
		name, _ := PkgName(pkgver)
		d.SetString("pkgver", pkgver)
		d.SetString("pkgname", name)
		return d
	}
	if !h.transactionStore(pkgs, mk("a-1.0_1"), true) {
		t.Fatal("store failed")
	}
	got, _ := pkgs.Get(0).(*plist.Dict)
	if auto, _ := got.GetBool("automatic-install"); !auto {
		t.Error("not automatic")
	}
	if r := got.GetArray("replaces").Strings(); len(r) != 1 || r[0] != "a>=0" {
		t.Errorf("replaces = %v", r)
	}
	// An older or equal version changes nothing; a newer one takes
	// the place.
	h.transactionStore(pkgs, mk("a-0.9_1"), false)
	h.transactionStore(pkgs, mk("a-1.0_1"), false)
	if pkgs.Len() != 1 {
		t.Fatalf("%d packages", pkgs.Len())
	}
	h.transactionStore(pkgs, mk("a-1.1_1"), false)
	if got, _ := pkgs.Get(0).(*plist.Dict); pkgs.Len() != 1 || got.Str("pkgver") != "a-1.1_1" {
		t.Errorf("after a newer version: %d packages, %s", pkgs.Len(), got.Str("pkgver"))
	}
}

// Before a member is extracted, what is in its place is looked at and
// may be removed or changed. Not through a name the extraction refuses,
// and not through a symlink that leads out of the root directory.
func TestMemberInPlace(t *testing.T) {
	outside := inRoot(t)
	root, _ := os.Getwd()
	h := &Handle{Rootdir: root}
	os.MkdirAll("usr/share", 0o755)
	os.Symlink(outside, "usr/link")
	os.Symlink("../../outside", "usr/rel")
	os.Symlink("share", "usr/in")
	os.Symlink(filepath.Join(root, "usr/share"), "usr/inabs")
	os.Symlink("/usr/share", "usr/abs")
	os.WriteFile(filepath.Join(outside, "victim"), nil, 0o644)
	for name, want := range map[string]bool{
		"./usr/share/file":      true,
		"./usr/share/new/file":  true,
		"./usr/link":            true, // the symlink itself is in the member's place
		"./usr/link/victim":     false,
		"./usr/link/sub/victim": false,
		"./usr/rel/victim":      false,
		"./usr/abs/file":        false, // the system's /usr/share, not the root's
		"./usr/in/file":         true,
		"./usr/inabs/file":      true,
		"./../outside/victim":   false,
		"./usr/../../outside/x": false,
		"/etc/passwd":           false,
	} {
		if got := h.memberInPlace(name); got != want {
			t.Errorf("memberInPlace(%q) = %v, want %v", name, got, want)
		}
	}
	// Under the root directory "/" nothing is outside.
	h = &Handle{Rootdir: "/"}
	if !h.memberInPlace("./usr/link/victim") || h.memberInPlace("./../x") {
		t.Error("memberInPlace under the root directory /")
	}
}

// FuzzExtractEntry: whatever name, link target and type a member has,
// extracting it into a root changes nothing beside the root.
func FuzzExtractEntry(f *testing.F) {
	for _, s := range [][2]string{
		{"./usr/bin/a", ""}, {"./../outside/x", ""}, {"./dir/x", "../outside"},
		{"./a/../../outside/x", "/etc/passwd"}, {"/abs", "./dir/../../outside/secret"},
		{"./dir", "outside"}, {".", ".."}, {"./a//b/./c", "a"}, {"./link/x", "./link"},
	} {
		for _, typ := range []byte{tar.TypeReg, tar.TypeLink, tar.TypeSymlink, tar.TypeFifo} {
			f.Add(s[0], s[1], typ)
		}
	}
	f.Fuzz(func(t *testing.T, name, linkname string, typ byte) {
		if strings.ContainsRune(name, 0) || strings.ContainsRune(linkname, 0) {
			return
		}
		switch typ {
		case tar.TypeReg, tar.TypeLink, tar.TypeSymlink, tar.TypeFifo:
		default:
			return
		}
		outside := inRoot(t)
		secret := filepath.Join(outside, "secret")
		if err := os.WriteFile(secret, []byte("s"), 0o600); err != nil {
			t.Fatal(err)
		}
		// Symlinks that lead out of the root, where a package or an
		// earlier member may have put them.
		os.Symlink(outside, "link")
		os.Mkdir("dir", 0o755)
		os.Symlink("../../outside", "dir/up")
		var ids idCache
		hdr := &tar.Header{Typeflag: typ, Name: name, Linkname: linkname, Mode: 0o4777, Size: 1}
		if typ != tar.TypeReg {
			hdr.Size = 0
		}
		extractEntry(hdr, strings.NewReader("x"), name, false, &ids)

		ents, err := os.ReadDir(outside)
		if err != nil || len(ents) != 1 || ents[0].Name() != "secret" {
			t.Fatalf("outside the root after %q -> %q (type %c): %v %v", name, linkname, typ, ents, err)
		}
		var st syscall.Stat_t
		if err := syscall.Lstat(secret, &st); err != nil || st.Mode&0o7777 != 0o600 || st.Nlink != 1 {
			t.Fatalf("the file outside changed after %q -> %q (type %c): mode %o, %d links, %v",
				name, linkname, typ, st.Mode&0o7777, st.Nlink, err)
		}
		if b, _ := os.ReadFile(secret); string(b) != "s" {
			t.Fatalf("the file outside was written after %q -> %q (type %c): %q", name, linkname, typ, b)
		}
	})
}

// A pax global header is read past, as libarchive does.
func TestArchiveSkipsGlobalHeader(t *testing.T) {
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	tw.WriteHeader(&tar.Header{Typeflag: tar.TypeXGlobalHeader, Name: "pax_global_header",
		PAXRecords: map[string]string{"comment": "x"}, Format: tar.FormatPAX})
	tw.WriteHeader(&tar.Header{Name: "./a", Mode: 0o644, Size: 1})
	tw.Write([]byte("x"))
	tw.Close()
	ar, err := NewArchive(&buf)
	if err != nil {
		t.Fatal(err)
	}
	hdr, err := ar.Next()
	if err != nil || hdr.Name != "./a" {
		t.Fatalf("first member: %v, %v", hdr, err)
	}
	if _, err := ar.Next(); err != io.EOF {
		t.Fatalf("after the last member: %v", err)
	}
}
