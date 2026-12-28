package main

import (
	"slices"
	"testing"

	"github.com/sunlightlinux/slxbps/internal/history"
	"github.com/sunlightlinux/slxbps/internal/settings"
)

// The patterns of exclude= and of --exclude-from are those of the
// shell: "[!...]" is every character but those, and a class of
// characters has its name. Read otherwise, a pattern leaves out what it
// names to keep and lets the rest be upgraded, without a word.
func TestExcludePatternsAreTheShells(t *testing.T) {
	cur := history.State{}
	for _, n := range []string{"python2", "python3", "lib2", "libx"} {
		cur[n] = history.Pkg{}
	}
	for pattern, want := range map[string][]string{
		"python[!2]":      {"python3"},
		"python[^2]":      {"python3"},
		"lib[[:digit:]]":  {"lib2"},
		"lib[![:digit:]]": {"libx"},
	} {
		patterns, err := parseExcludes(pattern)
		if err != nil {
			t.Errorf("%s: %v", pattern, err)
			continue
		}
		if got := matching(cur, patterns, nil); !slices.Equal(got, want) {
			t.Errorf("%s leaves out %v, want %v", pattern, got, want)
		}
	}
}

// A line is refused by the rules it is matched by: one that they can
// read is taken, and one that could match nothing is said to be none.
func TestExcludePatternsAreCheckedAsMatched(t *testing.T) {
	for line, ok := range map[string]bool{"gtk[+-]": true, "gtk[]+]": true, "py*[[:foo:]]": false, "python[[:digit:]": false, "[b": false} {
		if _, err := parseExcludes(line + "\n"); (err == nil) != ok {
			t.Errorf("--exclude-from, %q: %v", line, err)
		}
		if _, err := settings.Parse("exclude=" + line + "\n"); (err == nil) != ok {
			t.Errorf("exclude=%s: %v", line, err)
		}
	}
}
