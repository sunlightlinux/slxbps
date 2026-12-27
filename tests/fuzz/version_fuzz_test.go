package fuzz

import (
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// version makes a version of the pieces versions have, with numbers
// small enough not to wrap (see FuzzPkgStrings).
func version(b []byte) string {
	pieces := []string{"0", "1", "2", "10", ".", "alpha", "beta", "pre", "rc", "pl", "a", "b", "Z", "_1", "_2", "+", "99"}
	s := "1"
	for _, c := range b[:min(len(b), 8)] {
		p := pieces[int(c)%len(pieces)]
		if p[0] >= '0' && p[0] <= '9' && s[len(s)-1] >= '0' && s[len(s)-1] <= '9' {
			s += "."
		}
		s += p
	}
	return s
}

// FuzzCmpverOrder: cmpver orders versions: the reverse comparison
// gives the reverse answer, the order is transitive, and the patterns
// of dependencies agree with it.
func FuzzCmpverOrder(f *testing.F) {
	f.Add([]byte{4, 1}, []byte{4, 5}, []byte{4, 8, 13})
	f.Add([]byte{13}, []byte{14, 13}, []byte{})
	f.Add([]byte{9, 1}, []byte{4, 1}, []byte{10})
	f.Fuzz(func(t *testing.T, x, y, z []byte) {
		a, b, c := version(x), version(y), version(z)
		ab, bc, ac := xbps.Cmpver(a, b), xbps.Cmpver(b, c), xbps.Cmpver(a, c)
		if ba := xbps.Cmpver(b, a); ba != -ab {
			t.Fatalf("cmpver(%q, %q) = %d and reversed %d", a, b, ab, ba)
		}
		if ab <= 0 && bc <= 0 && (ac > 0 || (ac == 0 && (ab < 0 || bc < 0))) {
			t.Fatalf("not transitive: %q %q %q: %d %d %d", a, b, c, ab, bc, ac)
		}
		for _, p := range []struct {
			pattern string
			want    bool
		}{
			{"n>=" + b, ab >= 0}, {"n>" + b, ab > 0},
			{"n<=" + b, ab <= 0}, {"n<" + b, ab < 0},
			{"n>=" + b + "<" + c, ab >= 0 && ac < 0},
			{"n>" + b + "<=" + c, ab > 0 && ac <= 0},
		} {
			want := 0
			if p.want {
				want = 1
			}
			if got := xbps.PkgPatternMatch("n-"+a, p.pattern); got != want {
				t.Fatalf("PkgPatternMatch(%q, %q) = %d, cmpver says %d", "n-"+a, p.pattern, got, want)
			}
		}
	})
}
