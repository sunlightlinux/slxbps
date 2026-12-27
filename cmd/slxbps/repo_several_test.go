package main

import (
	"strings"
	"testing"
)

// disable-repo, enable-repo and remove-repo take several repositories,
// each once, and change none when one of them is not there.
func TestSeveralRepositories(t *testing.T) {
	r := root(t)
	for _, n := range []string{"one", "two", "three"} {
		slx(t, &fake{}, "-r", r, "add-repo", n, "https://example.org/"+n)
	}
	list := func() string {
		out, _, _ := slx(t, &fake{}, "-r", r, "list-repo")
		var s []string
		for _, l := range strings.Split(strings.TrimSpace(out), "\n")[1:] {
			f := strings.Fields(l)
			s = append(s, f[1]+" "+f[2])
		}
		return strings.Join(s, ", ")
	}
	for _, c := range []struct {
		line   string
		rv     int
		out    string
		stderr string
		list   string
	}{
		{"disable-repo one https://example.org/two one", 0, "disabled: one (https://example.org/one)\ndisabled: two (https://example.org/two)\n", "",
			"three enabled, one disabled, two disabled"},
		{"enable-repo two nosuch one", 1, "", "slxbps: no such repository: nosuch\n", "three enabled, one disabled, two disabled"},
		{"enable-repo two one", 0, "enabled: two (https://example.org/two)\nenabled: one (https://example.org/one)\n", "",
			"one enabled, three enabled, two enabled"},
		{"remove-repo nosuch one", 1, "", "slxbps: no such repository: nosuch\n", "one enabled, three enabled, two enabled"},
		{"remove-repo three one three", 0, "removed: three (https://example.org/three)\nremoved: one (https://example.org/one)\n", "", "two enabled"},
		{"remove-repo", exitUsage, "", "slxbps: remove-repo: missing argument: NAME|URL...\nTry \"slxbps help remove-repo\".\n", "two enabled"},
	} {
		out, stderr, rv := slx(t, &fake{}, append([]string{"-r", r}, strings.Fields(c.line)...)...)
		if rv != c.rv || out != c.out || stderr != c.stderr {
			t.Errorf("%s: status %d, %q, %q", c.line, rv, out, stderr)
		}
		if got := list(); got != c.list {
			t.Errorf("%s: left %q, not %q", c.line, got, c.list)
		}
	}
}
