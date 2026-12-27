package xbps

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// A fault in the program while a package is unpacked leaves the files
// list of the version that is installed: the C tool, killed by its own
// fault, removes nothing either.
func TestUnpackPanicKeepsFilesList(t *testing.T) {
	root := t.TempDir()
	h := &Handle{Rootdir: root, Metadir: root, transd: plist.NewDict()}
	list := filepath.Join(root, ".foo-files.plist")
	if err := os.WriteFile(list, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	repod := plist.NewDict()
	repod.SetString("pkgname", "foo")
	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("no panic")
			}
		}()
		// Without an archive the first member is the fault.
		h.unpackArchive(repod, "foo-1.0_1", "foo-1.0_1.noarch.xbps", nil)
	}()
	if _, err := os.Stat(list); err != nil {
		t.Errorf("the files list is gone: %v", err)
	}
}
