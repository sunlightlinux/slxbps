package main

import (
	"os"
	"path/filepath"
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

// The names of the lines of one file are their places in it: those
// after a line that is removed move up. What was named is what is
// changed, whatever became of its name meanwhile.
func TestSeveralRepositoriesOfOneFile(t *testing.T) {
	lines := "repository=https://example.org/m1\nrepository=https://example.org/m2\nrepository=https://example.org/m3\n"
	off := func(n string) string { return "#slxbps-disabled repository=https://example.org/" + n + "\n" }
	on := func(n string) string { return "repository=https://example.org/" + n + "\n" }
	for _, c := range []struct{ conf, sys, line, out, left string }{
		{lines, "", "remove-repo multi multi#2", "removed: multi m1, removed: multi#2 m2", on("m3")},
		{lines, "", "remove-repo multi#2 multi", "removed: multi#2 m2, removed: multi m1", on("m3")},
		{lines, "", "remove-repo multi#2 multi#3", "removed: multi#2 m2, removed: multi#3 m3", on("m1")},
		{lines, "", "remove-repo multi#3 multi#2", "removed: multi#3 m3, removed: multi#2 m2", on("m1")},
		{lines, "", "remove-repo multi multi#3 https://example.org/m2", "removed: multi m1, removed: multi#3 m3, removed: multi#2 m2", "none"},
		{lines, "", "disable-repo multi multi#2", "disabled: multi m1, disabled: multi#2 m2", off("m1") + off("m2") + on("m3")},
		// Of a system file: the copy takes both changes, and a copy
		// that says nothing new goes between two.
		{"", lines, "disable-repo multi#3 multi", "disabled: multi#3 m3, disabled: multi m1", off("m1") + on("m2") + off("m3")},
		{off("m1") + off("m2"), on("m1") + off("m2"), "enable-repo multi multi#2", "enabled: multi m1, enabled: multi#2 m2", on("m1") + on("m2")},
	} {
		r := root(t)
		conf := filepath.Join(r, "etc/xbps.d/multi.conf")
		for path, text := range map[string]string{conf: c.conf, filepath.Join(r, "usr/share/xbps.d/multi.conf"): c.sys} {
			os.MkdirAll(filepath.Dir(path), 0o755)
			if text != "" {
				os.WriteFile(path, []byte(text), 0o644)
			}
		}
		out, stderr, rv := slx(t, &fake{}, append([]string{"-r", r}, strings.Fields(c.line)...)...)
		out = strings.NewReplacer("\n", ", ", "(https://example.org/", "", ")", "").Replace(strings.TrimSpace(out))
		left := "none"
		if b, err := os.ReadFile(conf); err == nil {
			left = string(b)
		}
		if rv != 0 || stderr != "" || out != c.out || left != c.left {
			t.Errorf("%s: status %d, %q, %q, left\n%s", c.line, rv, out, stderr, left)
		}
	}
}

// One of those named cannot be changed: said before any is.
func TestSeveralRepositoriesRefused(t *testing.T) {
	r := root(t)
	sys := filepath.Join(r, "usr/share/xbps.d")
	os.MkdirAll(sys, 0o755)
	os.WriteFile(filepath.Join(sys, "main.conf"), []byte("repository=https://example.org/main\n"), 0o644)
	for _, n := range []string{"one", "two"} {
		slx(t, &fake{}, "-r", r, "add-repo", n, "https://example.org/"+n)
	}
	list := func() string {
		out, _, _ := slx(t, &fake{}, "-r", r, "list-repo")
		return out
	}
	before := list()
	if out, stderr, rv := slx(t, &fake{}, "-r", r, "remove-repo", "one", "main", "two"); rv != 1 || out != "" || !strings.Contains(stderr, "disable it instead") || list() != before {
		t.Errorf("remove-repo: status %d, %q, %q, left\n%s", rv, out, stderr, list())
	}
	// Two that are off have one URL: only one of them can be used.
	slx(t, &fake{}, "-r", r, "disable-repo", "one", "two")
	slx(t, &fake{}, "-r", r, "add-repo", "again", "https://example.org/one")
	slx(t, &fake{}, "-r", r, "disable-repo", "again")
	before = list()
	if out, stderr, rv := slx(t, &fake{}, "-r", r, "enable-repo", "two", "one", "again"); rv != 1 || out != "" || !strings.Contains(stderr, "repository one has that URL already") || list() != before {
		t.Errorf("enable-repo: status %d, %q, %q, left\n%s", rv, out, stderr, list())
	}
}
