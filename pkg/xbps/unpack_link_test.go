package xbps

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// unpackMembers runs unpackArchive in the current directory, as the
// root directory, on a package T-1.0_1 with the given regular files and
// configuration files.
func unpackMembers(t *testing.T, files, conf map[string]os.FileMode, data string) int {
	t.Helper()
	return unpackMembersAs(t, "T", files, conf, data)
}

// unpackMembersAs is unpackMembers for a package of another name.
func unpackMembersAs(t *testing.T, pkgname string, files, conf map[string]os.FileMode, data string) int {
	t.Helper()
	return unpackMembersRemoving(t, pkgname, nil, files, conf, data)
}

// unpackMembersRemoving is unpackMembersAs in a transaction that
// decided the package removes obsoletes first.
func unpackMembersRemoving(t *testing.T, pkgname string, obsoletes []string, files, conf map[string]os.FileMode, data string) int {
	t.Helper()
	root, _ := os.Getwd()
	sum := sha256.Sum256([]byte(data))
	filesd, list := plist.NewDict(), plist.NewArray()
	for name := range files {
		d := plist.NewDict()
		d.SetString("file", name)
		d.SetString("sha256", hex.EncodeToString(sum[:]))
		list.Add(d)
	}
	filesd.Set("files", list)
	if len(conf) != 0 {
		list = plist.NewArray()
		for name := range conf {
			d := plist.NewDict()
			d.SetString("file", name)
			d.SetString("sha256", hex.EncodeToString(sum[:]))
			list.Add(d)
		}
		filesd.Set("conf_files", list)
	}
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	add := func(name string, mode os.FileMode, b []byte) {
		if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: int64(mode),
			Size: int64(len(b)), ModTime: time.Unix(1700000000, 0)}); err != nil {
			t.Fatal(err)
		}
		tw.Write(b)
	}
	add("./files.plist", 0o644, plist.Externalize(filesd))
	for name, mode := range files {
		add("."+name, mode, []byte(data))
	}
	for name, mode := range conf {
		add("."+name, mode, []byte(data))
	}
	tw.Close()
	ar, err := NewArchive(&buf)
	if err != nil {
		t.Fatal(err)
	}
	defer ar.Close()
	h := &Handle{Rootdir: root, Metadir: filepath.Join(root, "var/db/xbps"), transd: plist.NewDict()}
	if err := os.MkdirAll(h.Metadir, 0o755); err != nil {
		t.Fatal(err)
	}
	obsd, list := plist.NewDict(), plist.NewArray()
	for _, o := range obsoletes {
		list.AddString(o)
	}
	obsd.Set(pkgname, list)
	h.transd.Set("obsolete_files", obsd)
	repod := plist.NewDict()
	repod.SetString("pkgname", pkgname)
	return h.unpackArchive(repod, pkgname+"-1.0_1", pkgname+"-1.0_1.noarch.xbps", ar)
}

// A directory of the root that is a symlink to another directory of
// the root is the system's own layout. A file below it that is there
// with the package's contents is not written again, as upstream has
// it: the symlink stays, and the file takes the package's mode.
func TestUnpackKeepsALinkedDirectoryOfTheRoot(t *testing.T) {
	inRoot(t)
	root, _ := os.Getwd()
	os.MkdirAll("usr/share/t.real", 0o755)
	os.MkdirAll("usr/share/u.real", 0o755)
	os.WriteFile("usr/share/t.real/readme", []byte("same"), 0o600)
	os.WriteFile("usr/share/u.real/readme", []byte("same"), 0o600)
	if err := os.Symlink("t.real", "usr/share/t"); err != nil {
		t.Fatal(err)
	}
	// The same said with the root directory's own name.
	if err := os.Symlink(filepath.Join(root, "usr/share/u.real"), "usr/share/u"); err != nil {
		t.Fatal(err)
	}
	if rv := unpackMembers(t, map[string]os.FileMode{"/usr/share/t/readme": 0o644, "/usr/share/u/readme": 0o644}, nil, "same"); rv != 0 {
		t.Fatalf("unpackArchive = %d", rv)
	}
	for _, l := range []string{"usr/share/t", "usr/share/u"} {
		if st, err := os.Lstat(l); err != nil || st.Mode()&os.ModeSymlink == 0 {
			t.Errorf("%s is no longer a symlink: %v, %v", l, st.Mode(), err)
		}
		if st, err := os.Stat(l + ".real/readme"); err != nil || st.Mode().Perm() != 0o644 {
			t.Errorf("%s.real/readme has mode %o, want 644 (%v)", l, st.Mode().Perm(), err)
		}
	}
}

// The files list of a package is kept in the metadata directory under
// the package's name. A name with a slash in it would put it wherever
// the name leads, through a directory the package itself brings: out of
// the metadata directory, and out of the root directory.
func TestUnpackRefusesANameWithASlash(t *testing.T) {
	outside := inRoot(t)
	name := "x/../../../../../outside/y"
	rv := unpackMembersAs(t, name, map[string]os.FileMode{"/var/db/xbps/.x/k": 0o644}, nil, "k")
	if rv != int(syscall.EINVAL) {
		t.Errorf("unpackArchive = %d, want EINVAL", rv)
	}
	empty(t, outside)
	if _, err := os.Lstat("var/db/xbps/.x"); err == nil {
		t.Error("the package was unpacked")
	}
}

// outsideWithThree makes, in the directory outside the root, a file, a
// symlink and an empty directory, and says whether all are still there.
func outsideWithThree(t *testing.T, outside string) func() {
	t.Helper()
	os.WriteFile(filepath.Join(outside, "file"), []byte("precious"), 0o644)
	os.Symlink("q", filepath.Join(outside, "lnk"))
	os.Mkdir(filepath.Join(outside, "empty"), 0o755)
	return func() {
		t.Helper()
		for _, n := range []string{"file", "lnk", "empty"} {
			if _, err := os.Lstat(filepath.Join(outside, n)); err != nil {
				t.Errorf("removed outside the root directory: %v", err)
			}
		}
	}
}

// What a package removes was found inside the root directory when the
// transaction collected its files. A package unpacked since then may
// have brought the symlink that leads out: the path is asked again
// when it is removed.
func TestUnpackObsoletesAreAskedAgain(t *testing.T) {
	outside := inRoot(t)
	check := outsideWithThree(t, outside)
	os.MkdirAll("usr/share/in", 0o755)
	os.WriteFile("usr/share/in/old", nil, 0o644)
	if err := os.Symlink(outside, "usr/share/z"); err != nil {
		t.Fatal(err)
	}
	obs := []string{"./usr/share/z/file", "./usr/share/z/lnk", "./usr/share/z/empty", "./usr/share/in/old"}
	if rv := unpackMembersRemoving(t, "T", obs, map[string]os.FileMode{"/usr/share/b/x": 0o644}, nil, "b"); rv != 0 {
		t.Fatalf("unpackArchive = %d", rv)
	}
	check()
	if _, err := os.Lstat("usr/share/in/old"); err == nil {
		t.Error("the obsolete file inside the root directory is still there")
	}
}

// The same when a package is removed.
func TestRemoveObsoletesAreAskedAgain(t *testing.T) {
	outside := inRoot(t)
	root, _ := os.Getwd()
	check := outsideWithThree(t, outside)
	os.MkdirAll("usr/share/in", 0o755)
	os.WriteFile("usr/share/in/old", nil, 0o644)
	if err := os.Symlink(outside, "usr/share/z"); err != nil {
		t.Fatal(err)
	}
	h := &Handle{Rootdir: root, Metadir: filepath.Join(root, "var/db/xbps"), transd: plist.NewDict(), pkgdb: plist.NewDict()}
	os.MkdirAll(h.Metadir, 0o755)
	pkgd := plist.NewDict()
	pkgd.SetString("pkgver", "T-1.0_1")
	pkgd.SetString("pkgname", "T")
	SetPkgState(pkgd, StateInstalled)
	h.pkgdb.Set("T", pkgd)
	obsd, list := plist.NewDict(), plist.NewArray()
	for _, o := range []string{"./usr/share/z/file", "./usr/share/z/lnk", "./usr/share/z/empty", "./usr/share/in/old"} {
		list.AddString(o)
	}
	obsd.Set("T", list)
	h.transd.Set("obsolete_files", obsd)
	if rv := h.removePkg("T-1.0_1", false); rv != 0 {
		t.Fatalf("removePkg = %d", rv)
	}
	check()
	if _, err := os.Lstat("usr/share/in/old"); err == nil {
		t.Error("the file inside the root directory is still there")
	}
}
