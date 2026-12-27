package fuzz

import (
	"bytes"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// Whatever parses must externalize, and the result must parse back to
// an equal object and externalize to the same bytes.
func FuzzPlist(f *testing.F) {
	f.Add([]byte(`<plist version="1.0"><dict><key>a</key><string>b&amp;</string><key>n</key><integer>0x10</integer></dict></plist>`))
	f.Add([]byte(`<plist><array><true/><false/><data>aGkh</data><dict/><array/></array></plist>`))
	f.Add([]byte(`<?xml version="1.0"?><!DOCTYPE plist><!-- c --><plist><dict><key>k</key><integer>-1</integer></dict></plist>`))
	f.Fuzz(func(t *testing.T, in []byte) {
		o, err := plist.Internalize(in)
		// The index of a repository is read without copies: the
		// same, or refused the same.
		whole, werr := plist.InternalizeWhole(string(in))
		if d, ok := o.(*plist.Dict); ok && err == nil {
			if werr != nil || !plist.Equal(d, whole) {
				t.Fatalf("InternalizeWhole differs: %v", werr)
			}
		} else if werr == nil {
			t.Fatalf("only InternalizeWhole takes it")
		}
		if err != nil {
			return
		}
		out := plist.Externalize(o)
		back, err := plist.Internalize(out)
		if err != nil {
			t.Fatalf("own output does not parse: %v\n%s", err, out)
		}
		if !plist.Equal(o, back) {
			t.Fatalf("round trip changed the object:\n%s", out)
		}
		if again := plist.Externalize(back); !bytes.Equal(out, again) {
			t.Fatalf("externalize is not stable:\n%s\n%s", out, again)
		}
	})
}
