package fnmatch

import (
	"strings"
	"testing"
	"time"
)

// Expectations are glibc fnmatch(3) results in the C locale; the same
// inputs run against the C xbps in tests/container/cases/uhelper.cases.
func TestMatch(t *testing.T) {
	for _, c := range []struct {
		pat, s string
		flags  int
		want   bool
	}{
		{"", "", 0, true},
		{"", "a", 0, false},
		{"*", "", 0, true},
		{"*", "a/b", 0, true}, // no FNM_PATHNAME: '*' crosses '/'
		{"a*1_1", "a/b-1_1", 0, true},
		{"a?c", "abc", 0, true},
		{"a?c", "ac", 0, false},
		{"a*b*c", "aXbYbZc", 0, true},
		{"a*b*c", "aXbYbZ", 0, false},
		{"foo-[0-9]*", "foo-1.0_1", 0, true},
		{"foo-[!0-9]*", "foo-1.0_1", 0, false},
		{"foo-[^0-9]*", "foo-1.0_1", 0, false},
		{"foo-[[:digit:]]*", "foo-1.0_1", 0, true},
		{"foo-[[:alpha:]]*", "foo-1.0_1", 0, false},
		{"foo-[]1]*", "foo-1.0_1", 0, true},
		{"foo-[]1]*", "foo-]", 0, true},
		{"foo-[a-]*", "foo--1", 0, true},
		{"foo-[a-]*", "foo-1", 0, false},
		{"foo-[1", "foo-[1", 0, true}, // unterminated: literal '['
		{"foo-[*", "foo-[1", 0, true},
		{"foo-\\*", "foo-*", 0, true},
		{"foo-\\*", "foo-1", 0, false},
		{"foo-\\1*", "foo-1.0", 0, true},
		{"*", ".foo", 0, true},
		{"*", ".foo", Period, false},
		{"?foo", ".foo", Period, false},
		{"[.]foo", ".foo", Period, false},
		{".*", ".foo", Period, true},
		{"\\.foo", ".foo", Period, true},
		{"a*", "a.foo", Period, true}, // only a leading period is special
		// Equivalence classes and collating symbols: in the C locale
		// each character is its own.
		{"[[=a=]]", "a", 0, true},
		{"[[=a=]]", "b", 0, false},
		{"foo[[.-.]]1", "foo-1", 0, true},
		{"foo[+-[.-.]]1", "foo-1", 0, true},
		{"foo[![.-.]]1", "foo-1", 0, false},
		{"foo-[[.ab.]1]", "foo-1", 0, false},
		// A class nobody knows makes the expression fail, whatever
		// else is in it.
		{"foo-[[:alph:]1]", "foo-1", 0, false},
		{"foo-[![:alph:]]", "foo-1", 0, false},
		{"foo-[[:Digit:]]", "foo-t]", 0, true}, // not a class name at all
		// Not closed after the character was found.
		{"foo-[1[", "foo-[1[", 0, true},
		{"foo-\\", "foo-\\", 0, false}, // a backslash with nothing to quote
	} {
		if got := Match(c.pat, c.s, c.flags); got != c.want {
			t.Errorf("Match(%q, %q, %d) = %v, want %v", c.pat, c.s, c.flags, got, c.want)
		}
	}
}

// An expression that is not closed is read to the end of the pattern to
// find that out, for every place a '*' may end at.
func TestMatchUnclosed(t *testing.T) {
	const n = 3000
	pat := "*" + strings.Repeat("[a", n)
	start := time.Now()
	if Match(pat, strings.Repeat("[a", n-1)+"a", 0) {
		t.Error("matches without the last '['")
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("took %v", d)
	}
	if !Match(pat, "x"+strings.Repeat("[a", n), 0) {
		t.Error("does not match itself")
	}
}
