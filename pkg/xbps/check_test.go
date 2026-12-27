package xbps

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

func TestFileSHA256Check(t *testing.T) {
	f := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(f, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	const abc = "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad"
	for _, c := range []struct {
		file, sha string
		want      syscall.Errno
	}{
		{f, abc, 0},
		{f, "0" + abc[1:], syscall.ERANGE},
		{f, "BA" + abc[2:], syscall.ERANGE}, // upper case is not accepted
		{f, "", syscall.ERANGE},
		{f + ".missing", abc, syscall.ENOENT},
		{filepath.Dir(f), abc, syscall.EISDIR},
	} {
		if got := FileSHA256Check(c.file, c.sha); got != c.want {
			t.Errorf("FileSHA256Check(%q, %q) = %v, want %v", c.file, c.sha, got, c.want)
		}
	}
}

func TestSymlinkTarget(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(root+"/usr/bin", 0o755)
	os.MkdirAll(root+"/usr/lib", 0o755)
	os.WriteFile(root+"/usr/lib/real", nil, 0o644)
	link := func(target, name string) string {
		p := root + "/usr/bin/" + name
		if err := os.Symlink(target, p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	h := &Handle{Rootdir: root}
	for _, c := range []struct {
		path, tgt, want string
	}{
		// a relative recorded target: the link as it is
		{link("x", "rel"), "x", "x"},
		{link("../lib/real", "rel2"), "../lib/real", "../lib/real"},
		// an absolute recorded target: the link made absolute
		{link("y", "sibling"), "/usr/bin/y", "/usr/bin/y"},
		{link("../lib/real", "updir"), "/usr/lib/real", "/usr/lib/real"},
		{link("../lib/gone", "dangling"), "/usr/lib/gone", "/usr/lib/gone"},
		{link("/usr/lib/real", "abs"), "/usr/lib/real", "/usr/lib/real"},
		{link("/elsewhere", "moved"), "/usr/lib/real", "/elsewhere"},
	} {
		got, ok := h.SymlinkTarget(c.path, c.tgt)
		if !ok || got != c.want {
			t.Errorf("SymlinkTarget(%s, %q) = %q, %v; want %q", filepath.Base(c.path), c.tgt, got, ok, c.want)
		}
	}
	if _, ok := h.SymlinkTarget(root+"/usr/lib/real", "/x"); ok {
		t.Error("a regular file was read as a symlink")
	}
	if _, ok := h.SymlinkTarget(root+"/usr/bin/none", "/x"); ok {
		t.Error("a missing file was read as a symlink")
	}
}

func TestRemoveStringFromArray(t *testing.T) {
	a := plist.NewArray()
	for _, s := range []string{"a>=0", "b>=0", "a>=0"} {
		a.AddString(s)
	}
	if !RemoveStringFromArray(a, "a>=0") || a.Len() != 2 {
		t.Fatalf("first removal: %v", a.Strings())
	}
	if s, _ := a.GetString(0); s != "b>=0" {
		t.Errorf("removed the wrong element: %v", a.Strings())
	}
	if RemoveStringFromArray(a, "c>=0") || a.Len() != 2 {
		t.Errorf("removed something that is not there: %v", a.Strings())
	}
}

// A link through "./" that leaves the root directory: upstream cuts
// what it resolves to by the length of the root, whatever is there.
func TestSymlinkTargetOutsideRoot(t *testing.T) {
	top, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"/root/usr", "/other-place"} {
		if err := os.MkdirAll(top+d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(top+"/other-place/f", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("./../../other-place/f", top+"/root/usr/out"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("./../..", top+"/root/usr/up"); err != nil {
		t.Fatal(err)
	}
	h := &Handle{Rootdir: top + "/root"}
	for link, want := range map[string]string{
		"out": "/other-place/f"[len("/root"):],
		"up":  "", // shorter than the root: nothing is left
	} {
		got, ok := h.SymlinkTarget(top+"/root/usr/"+link, "/usr/f")
		if !ok || got != want {
			t.Errorf("SymlinkTarget(%s) = %q, %v; want %q", link, got, ok, want)
		}
	}
}
