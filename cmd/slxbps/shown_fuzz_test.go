package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// rawControl is the first character of s that a terminal takes for a
// command, but those of allowed.
func rawControl(s, allowed string) (rune, bool) {
	if !utf8.ValidString(s) {
		return utf8.RuneError, true
	}
	for _, r := range s {
		if unicode.IsControl(r) && !strings.ContainsRune(allowed, r) {
			return r, true
		}
	}
	return 0, false
}

// FuzzShownNames: the names and link targets of a package as they are
// shown, in a table, a line and JSON, have nothing that a terminal
// takes for a command, and JSON still says the name.
func FuzzShownNames(f *testing.F) {
	for _, s := range []string{"/usr/bin/x", "a\x1b[2J", "\u009b31m\u007f", "a\nb\tc\rd", "\xc2\x9b\x9b\xff", `\u009b "`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if r, bad := rawControl(visible(s), ""); bad {
			t.Fatalf("visible(%q) has %q", s, r)
		}
		if r, bad := rawControl(plain(s), "\t"); bad {
			t.Fatalf("plain(%q) has %q", s, r)
		}
		lines := (&plainLines{}).lines(s)
		if r, bad := rawControl(lines, "\t\n"); bad || strings.Count(lines, "\n") != strings.Count(s, "\n") {
			t.Fatalf("lines(%q) = %q, %q", s, lines, r)
		}
		var out bytes.Buffer
		e := &env{stdout: &out}
		if rv := e.jsonOut([]jsonLongFile{{Path: s, Target: s}}); rv != exitOK {
			t.Fatal(rv)
		}
		if r, bad := rawControl(out.String(), "\n"); bad {
			t.Fatalf("JSON of %q has %q: %q", s, r, out.String())
		}
		var back []jsonLongFile
		if err := json.Unmarshal(out.Bytes(), &back); err != nil {
			t.Fatalf("JSON of %q: %v", s, err)
		}
		if utf8.ValidString(s) && back[0].Path != s {
			t.Fatalf("JSON says %q for %q", back[0].Path, s)
		}
	})
}
