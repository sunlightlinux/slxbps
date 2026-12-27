package xbps

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// The files of an installed package are named by its files list, which
// is whatever the root directory holds, and are reached through the
// directories of that root. What such a name reaches outside the root
// directory is not the package's to remove.
func TestObsoletesStayInTheRoot(t *testing.T) {
	outside := inRoot(t)
	root, _ := os.Getwd()
	sum := func(s string) string {
		b := sha256.Sum256([]byte(s))
		return hex.EncodeToString(b[:])
	}
	write := func(path, data string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(outside, "victim"), "v")
	write(filepath.Join(outside, "dir/file"), "f")
	os.Symlink("x", filepath.Join(outside, "dir/lnk"))
	os.Mkdir(filepath.Join(outside, "dir/empty"), 0o755)
	write("usr/share/t/own", "o")
	write("usr/real/file", "f")
	// A directory of the root that is a symlink out of it, one that
	// stays in it, and one that says so with the root's own name.
	os.Symlink(filepath.Join(outside, "dir"), "usr/out")
	os.Symlink("../../outside/dir", "usr/outrel")
	os.Symlink("real", "usr/in")
	os.Symlink(filepath.Join(root, "usr/real"), "usr/inabs")

	file := func(name, data string) *plist.Dict {
		d := plist.NewDict()
		d.SetString("file", name)
		if data != "" {
			d.SetString("sha256", sum(data))
		}
		return d
	}
	tf := &transFiles{tab: map[string]*fileItem{}}
	add := func(typ fileType, d *plist.Dict, target string) {
		name := d.Str("file")
		sha, has := d.GetString("sha256")
		it := &fileItem{file: "." + name, old: fileSide{pkgname: "T", pkgver: "T-1.0_1", typ: typ,
			sha256: sha, hasSHA256: has, target: target, index: 1, removepkg: true}}
		tf.tab[name] = it
		tf.items = append(tf.items, it)
	}
	add(typeFile, file("/usr/share/t/own", "o"), "")
	add(typeFile, file("/usr/in/file", "f"), "")
	add(typeFile, file("/../outside/victim", "v"), "")
	add(typeFile, file("/usr/share/../../../outside/victim", "v"), "")
	add(typeFile, file("/usr/out/file", "f"), "")
	add(typeFile, file("/usr/outrel/file", "f"), "")
	add(typeLink, file("/usr/out/lnk", ""), "x")
	add(typeDir, file("/usr/out/empty", ""), "")
	add(typeDir, file("/../outside/dir/empty", ""), "")

	h := &Handle{Rootdir: root, transd: plist.NewDict()}
	h.transd.Set("obsolete_files", plist.NewDict())
	if rv := h.collectObsoletes(tf); rv != 0 {
		t.Fatalf("collectObsoletes: %d", rv)
	}
	got := h.transd.GetDict("obsolete_files").GetArray("T").Strings()
	want := []string{"./usr/share/t/own", "./usr/in/file"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("the package removes %q, want %q", got, want)
	}

	// The same file through a symlink that names the root directory
	// in full is inside it.
	tf = &transFiles{tab: map[string]*fileItem{}}
	add(typeFile, file("/usr/inabs/file", "f"), "")
	h.transd.Set("obsolete_files", plist.NewDict())
	h.collectObsoletes(tf)
	if got := h.transd.GetDict("obsolete_files").GetArray("T").Strings(); len(got) != 1 {
		t.Errorf("a file through a symlink to the root directory itself: removes %q", got)
	}
}

// A file whose hash cannot be taken, a directory in its place say, is
// an error of the whole transaction, as upstream has it: the last such
// answer is what collecting the files returns, and a later file that
// can be read takes it back.
func TestObsoletesHashCheckError(t *testing.T) {
	inRoot(t)
	root, _ := os.Getwd()
	os.MkdirAll("usr/bin/a", 0o755)
	os.WriteFile("usr/b", []byte("b"), 0o644)
	sum := sha256.Sum256([]byte("b"))
	hash := hex.EncodeToString(sum[:])
	run := func(files ...string) int {
		tf := &transFiles{tab: map[string]*fileItem{}}
		for _, f := range files {
			tf.items = append(tf.items, &fileItem{file: "." + f, old: fileSide{pkgname: "T", pkgver: "T-1.0_1",
				typ: typeFile, sha256: hash, hasSHA256: true, index: 1, removepkg: true}})
		}
		h := &Handle{Rootdir: root, transd: plist.NewDict()}
		h.transd.Set("obsolete_files", plist.NewDict())
		return h.collectObsoletes(tf)
	}
	if rv := run("/usr/bin/a"); rv != int(syscall.EISDIR) {
		t.Errorf("a directory in a file's place: collectObsoletes = %d, want EISDIR", rv)
	}
	if rv := run("/usr/b", "/usr/bin/a"); rv != int(syscall.EISDIR) {
		t.Errorf("the unreadable file last: collectObsoletes = %d, want EISDIR", rv)
	}
	if rv := run("/usr/bin/a", "/usr/b"); rv != 0 {
		t.Errorf("a readable file after it: collectObsoletes = %d, want 0", rv)
	}
	if rv := run("/usr/bin/a", "/usr/gone"); rv != 0 {
		t.Errorf("a missing file after it: collectObsoletes = %d, want 0", rv)
	}
}

// A path that is left alone because it leads out of the root directory
// is gone as far as the root is concerned: a directory that an update
// turns into a file can still be removed when a link below it, as an
// image's root has them ("/srv/data", which means the image's own),
// leads out.
func TestObsoletesOutsidePathDoesNotKeepADirectory(t *testing.T) {
	inRoot(t)
	root, _ := os.Getwd()
	os.MkdirAll("usr/share/t", 0o755)
	os.WriteFile("usr/share/t/g", []byte("g"), 0o644)
	if err := os.Symlink("/srv/none-here-slxbps", "usr/share/t/a"); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte("g"))
	hash := hex.EncodeToString(sum[:])
	tf := &transFiles{tab: map[string]*fileItem{}}
	add := func(file string, old, new fileType) {
		it := &fileItem{file: "." + file, old: fileSide{pkgname: "T", pkgver: "T-2.0_1", typ: old, index: 1}}
		if old == typeFile {
			it.old.sha256, it.old.hasSHA256 = hash, true
		}
		if new != 0 {
			it.new = fileSide{pkgname: "T", pkgver: "T-2.0_1", typ: new, index: 1}
		}
		tf.items = append(tf.items, it)
	}
	add("/usr/share/t/a/file", typeFile, 0)
	add("/usr/share/t/g", typeFile, 0)
	add("/usr/share/t/a", typeDir, 0)
	add("/usr/share/t", typeDir, typeFile)
	h := &Handle{Rootdir: root, transd: plist.NewDict()}
	h.transd.Set("obsolete_files", plist.NewDict())
	if rv := h.collectObsoletes(tf); rv != 0 {
		t.Fatalf("collectObsoletes = %d (%v), want 0", rv, syscall.Errno(rv))
	}
	got := h.transd.GetDict("obsolete_files").GetArray("T").Strings()
	want := []string{"./usr/share/t/g", "./usr/share/t/a", "./usr/share/t"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Errorf("the package removes %q, want %q", got, want)
	}
}

// The root directory may be given by a name that is a symlink to it,
// while a link inside names it by its real path: that is inside too.
func TestUnderRootByItsRealName(t *testing.T) {
	inRoot(t)
	root, _ := os.Getwd()
	alias := filepath.Join(filepath.Dir(root), "rl")
	if err := os.Symlink("root", alias); err != nil {
		t.Fatal(err)
	}
	os.MkdirAll("usr/t.real", 0o755)
	if err := os.Symlink(filepath.Join(root, "usr/t.real"), "usr/t"); err != nil {
		t.Fatal(err)
	}
	os.Symlink(filepath.Join(filepath.Dir(root), "outside"), "usr/out")
	os.Symlink(root+"2/x", "usr/beside")
	h := &Handle{Rootdir: alias}
	if !h.underRoot("/usr/t/file", false) {
		t.Error("a link that names the root directory by its real path is taken for one that leads out")
	}
	for _, p := range []string{"/usr/out/file", "/usr/beside/file"} {
		if h.underRoot(p, false) {
			t.Errorf("%s is taken for a path inside the root directory", p)
		}
	}
}

// The files list of an installed package is not read through a name
// with a slash in it, which leads where the name says.
func TestPkgdbGetPkgFilesNameWithASlash(t *testing.T) {
	outside := inRoot(t)
	root, _ := os.Getwd()
	h := &Handle{Rootdir: root, Metadir: filepath.Join(root, "var/db/xbps"), pkgdb: plist.NewDict()}
	os.MkdirAll(filepath.Join(h.Metadir, ".x"), 0o755)
	list := plist.NewDict()
	list.Set("files", plist.NewArray())
	for _, f := range []string{filepath.Join(outside, "y-files.plist"), filepath.Join(h.Metadir, ".T-files.plist")} {
		if err := plist.WriteFile(f, list); err != nil {
			t.Fatal(err)
		}
	}
	for name, want := range map[string]bool{"T": true, "x/../../../../../outside/y": false} {
		pkgd := plist.NewDict()
		pkgd.SetString("pkgver", name+"-1.0_1")
		pkgd.SetString("pkgname", name)
		h.pkgdb.Set(name, pkgd)
		if got := h.PkgdbGetPkgFiles(name) != nil; got != want {
			t.Errorf("PkgdbGetPkgFiles(%q): a files list is %v, want %v", name, got, want)
		}
	}
}
