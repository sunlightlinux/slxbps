package main

import (
	"archive/tar"
	"os"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// A package with an empty data in its metadata, as xbps-create makes of
// an empty INSTALL.msg: with it in the index no C xbps would read the
// repository.
func TestIndexAddLeavesOutEmptyData(t *testing.T) {
	h, dir := testHandle(t), t.TempDir()
	var files []string
	for _, name := range []string{"good", "msg", "deep"} {
		d := plist.NewDict()
		d.SetString("architecture", "noarch")
		d.SetString("pkgver", name+"-1_1")
		switch name {
		case "msg":
			d.Set("install-msg", plist.Data(nil))
		case "deep":
			a := plist.NewArray()
			a.Add(plist.Data(nil))
			d.Set("x", a)
		}
		file := dir + "/" + name + "-1_1.noarch.xbps"
		f, err := os.Create(file)
		if err != nil {
			t.Fatal(err)
		}
		tw, b := tar.NewWriter(f), plist.Externalize(d)
		if err := tw.WriteHeader(&tar.Header{Name: "./props.plist", Mode: 0644, Size: int64(len(b))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(b); err != nil {
			t.Fatal(err)
		}
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		f.Close()
		files = append(files, file)
	}
	if rv := indexAdd(h, files, false, "none"); rv != 0 {
		t.Fatalf("indexAdd: %d", rv)
	}
	repo, e := h.RepoOpen(dir)
	if e != 0 {
		t.Fatal(e)
	}
	if got := repo.Index.Keys(); len(got) != 1 || got[0] != "good" {
		t.Errorf("the index has %q, want good alone", got)
	}
}
