package plist

import (
	"fmt"
	"testing"
)

// benchIndex is a dictionary with the shape of a repository index: n
// packages by name, each with the properties one has there.
func benchIndex(n int) *Dict {
	idx := NewDict()
	for i := 0; i < n; i++ {
		p := NewDict()
		name := fmt.Sprintf("package%05d", i)
		p.SetString("architecture", "x86_64")
		p.SetString("build-date", "2026-12-20 10:00 UTC")
		p.SetString("filename-sha256", fmt.Sprintf("%064x", i))
		p.Set("filename-size", Int(int64(i)*1000))
		p.SetString("homepage", "https://example.org/"+name)
		p.Set("installed_size", Int(int64(i)*4000))
		p.SetString("license", "GPL-2.0-or-later, MIT")
		p.SetString("maintainer", "Some One <someone@example.org>")
		p.SetString("pkgver", name+"-1.0_1")
		p.SetString("short_desc", "A package & what it is for")
		p.SetString("source-revisions", name+":0123456789")
		deps := NewArray()
		for j := 0; j < 5; j++ {
			deps.AddString(fmt.Sprintf("package%05d>=1.0_1", (i*7+j)%n))
		}
		p.Set("run_depends", deps)
		idx.Set(name, p)
	}
	return idx
}

func BenchmarkInternalize(b *testing.B) {
	xml := Externalize(benchIndex(2000))
	b.SetBytes(int64(len(xml)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := InternalizeDict(xml); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkDictGet(b *testing.B) {
	idx := benchIndex(15000)
	keys := idx.Keys()
	i := 0
	for b.Loop() {
		// Not in order, as dependencies are looked up.
		i = (i + 7919) % len(keys)
		if idx.GetDict(keys[i]).Str("pkgver") == "" {
			b.Fatal(keys[i])
		}
	}
}
