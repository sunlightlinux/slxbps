package xbps

import (
	"fmt"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// BenchmarkFindVirtualpkg looks for a virtual package that the last of
// 1500 packages provides, by a pattern as a dependency has it: the
// tree of an installed desktop makes a hundred such searches.
func BenchmarkFindVirtualpkg(b *testing.B) {
	db := plist.NewDict()
	for i := 0; i < 1500; i++ {
		d := plist.NewDict()
		d.SetString("architecture", "x86_64")
		d.SetString("pkgver", fmt.Sprintf("package%05d-1.0_1", i))
		d.SetString("state", "installed")
		if i%4 == 3 {
			d.Set("provides", strArray(fmt.Sprintf("cmd:tool%05d-1.0_1", i), fmt.Sprintf("virtual%05d-1.0_1", i)))
		}
		db.Set(fmt.Sprintf("package%05d", i), d)
	}
	h := &Handle{}
	b.ReportAllocs()
	for b.Loop() {
		if h.FindVirtualpkgInDict(db, "virtual01499>=0.5_1") == nil {
			b.Fatal("not found")
		}
	}
}
