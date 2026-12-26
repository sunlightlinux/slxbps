package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// files --size takes a virtual package as files does, and does not say
// of a package that is there that there is none.
func TestFilesSizeVirtual(t *testing.T) {
	list := func(file string) string {
		return `<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>files</key><array><dict><key>file</key><string>` + file + `</string><key>size</key><integer>10</integer></dict></array></dict></plist>
`
	}
	fixtureProvides = map[string][]string{"gawk-2_1": {"awk-2_1"}, "mawk-1_1": {"pawk-1_1"}}
	defer func() { fixtureProvides = nil }()
	r, repo := root(t, "gawk-1_1", "gone-1_1"), filepath.Join(t.TempDir(), "r")
	writeRepo(t, repo, "gawk-2_1", "mawk-1_1")
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	data, _ := os.ReadFile(db)
	s := strings.Replace(string(data), "<key>state</key>", "<key>provides</key><array><string>awk-1_1</string></array><key>state</key>", 1)
	os.WriteFile(db, []byte(s), 0o644)
	os.WriteFile(filepath.Join(r, "var/db/xbps/.gawk-files.plist"), []byte(list("/usr/bin/gawk")), 0o644)
	x := "xbps-query -r " + r + " --repository=" + repo + " -R --cat=/files.plist -- "
	f := &fake{answers: answers{
		x + "awk": {rv: 2}, x + "pawk": {rv: 2}, x + "gone": {rv: 2}, x + "nope": {rv: 2},
		x + "gawk-2_1": {out: list("/usr/bin/gawk2")}, x + "mawk-1_1": {out: list("/usr/bin/mawk")},
	}}
	for _, c := range []struct {
		line, file, err string
		rv              int
	}{
		{"files -s awk", "/usr/bin/gawk\n", "", 0},
		{"files -s -a awk", "/usr/bin/gawk2\n", "", 0},
		{"files -s pawk", "/usr/bin/mawk\n", "", 0},
		{"files -s gone", "", "slxbps: the files of gone cannot be read\n", 2},
		{"files -s nope", "", "slxbps: no package nope, installed or in the repositories\n", 2},
	} {
		out, stderr, rv := slx(t, f, append([]string{"-r", r, "-R", repo}, strings.Fields(c.line)...)...)
		if rv != c.rv || !strings.Contains(out, c.file) || stderr != c.err {
			t.Errorf("%s: status %d, %q, %q", c.line, rv, out, stderr)
		}
	}
}
