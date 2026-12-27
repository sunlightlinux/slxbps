package main

import (
	"strings"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// FuzzTemplate: whatever a template holds, reading it ends, with the
// variables or with one of the failures the C tool has. No command of
// it is run.
func FuzzTemplate(f *testing.F) {
	f.Add("pkgname=foo\nversion=1.0\nrevision=1\n", "1.0 2")
	f.Add("# c\nunset x\n. y\npkgname=\"a-${version%.*}\"\nversion=$(echo 1) # c\nrevision=\"\n\"\nreverts=\"1_1  2_1\"\n", " x")
	f.Add("a=\"b #\"\nversion=${a/x}$a${}$\nrevision\nx=1\n", "")
	f.Add("p=\"$(\nv= #\n=\"", "-1")
	f.Fuzz(func(t *testing.T, text, reverts string) {
		// A value may be all the values before it, many times over.
		if len(text) > 4096 || strings.Count(text, "$") > 16 {
			return
		}
		tm := &template{fname: "t/template", buf: cstr([]byte(text)), env: plist.NewDict(),
			sh:  func(cmd string) ([]byte, bool) { return []byte(cmd), len(cmd)%2 == 0 },
			dbg: func(key, val string) {}}
		tm.getPkgver()
		checkReverts(text, reverts)
	})
}
