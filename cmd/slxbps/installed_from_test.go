package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// list-installed --from and --unavailable: what came from a repository,
// and what none has, in any subset and view; nothing is guessed when an
// index is not there.
func TestListInstalledFrom(t *testing.T) {
	r := t.TempDir()
	base := t.TempDir()
	one, two := filepath.Join(base, "one"), filepath.Join(base, "two")
	const gone = "https://u:secret@old.example.org/r"
	writeRepo(t, one, "a-1.0_1", "b-9.0_1")
	writeRepo(t, two, "c-1.0_1")
	pkg := func(name, repo, more string) string {
		return "<key>" + name + "</key><dict><key>pkgver</key><string>" + name + "-1.0_1</string>" + more +
			"<key>repository</key><string>" + repo + "</string><key>state</key><string>installed</string></dict>"
	}
	db := filepath.Join(r, "var/db/xbps")
	os.MkdirAll(db, 0o755)
	os.WriteFile(filepath.Join(db, "pkgdb-0.38.plist"), []byte(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>`+pkg("a", one, "")+pkg("b", one, "<key>automatic-install</key><true/>")+pkg("c", two, "")+
		pkg("d", gone, "")+pkg("e", one, "<key>automatic-install</key><true/>")+"</dict></plist>\n"), 0o644)
	conf := filepath.Join(r, "etc/xbps.d")
	os.MkdirAll(conf, 0o755)
	os.WriteFile(filepath.Join(conf, "10-repository-first.conf"), []byte("repository="+one+"\n"), 0o644)
	os.WriteFile(filepath.Join(conf, "20-repository-second.conf"), []byte("repository="+two+"\n"), 0o644)
	run := func(args ...string) (string, string, int) {
		f := &fake{}
		out, stderr, rv := slx(t, f, append([]string{"-r", r, "list-installed"}, args...)...)
		if len(f.calls) != 0 {
			t.Errorf("%q ran %q", args, f.calls)
		}
		return out, stderr, rv
	}
	for _, c := range []struct{ args, want string }{
		{"--from first", "a-1.0_1\nb-1.0_1\ne-1.0_1\n"},
		{"--from " + one, "a-1.0_1\nb-1.0_1\ne-1.0_1\n"},
		{"--from first -a", "b-1.0_1\ne-1.0_1\n"},
		{"--from second --from " + gone, "c-1.0_1\nd-1.0_1\n"},
		{"--unavailable", "d-1.0_1\ne-1.0_1\n"},
		{"--unavailable --from first", "e-1.0_1\n"},
		{"--unavailable -m", "d-1.0_1\n"},
		{"--unavailable --from second", ""},
	} {
		if out, stderr, rv := run(strings.Fields(c.args)...); rv != 0 || out != c.want || stderr != "" {
			t.Errorf("%s: status %d, %q, %q; want %q", c.args, rv, out, stderr, c.want)
		}
	}
	out, _, rv := run("--unavailable", "-i")
	if rv != 0 || strings.Contains(out, "secret") || !strings.Contains(out, "old.example.org") || strings.Contains(out, "\na ") {
		t.Errorf("-i: status %d\n%s", rv, out)
	}
	if out, _, rv := run("--from", "second", "--json"); rv != 0 || strings.Count(out, `"pkgver"`) != 1 || !strings.Contains(out, `"c-1.0_1"`) {
		t.Errorf("--json: status %d\n%s", rv, out)
	}
	if out, stderr, rv := run("--from", "third"); rv != 2 || out != "" || !strings.Contains(stderr, "no repository third") {
		t.Errorf("no such repository: status %d, %q, %q", rv, out, stderr)
	}
	// Without the index of the second, c would be taken for a package
	// that nobody has.
	os.RemoveAll(two)
	if out, stderr, rv := run("--unavailable"); rv != exitFailure || out != "" || !strings.Contains(stderr, two+" has no index here") {
		t.Errorf("no index: status %d, %q, %q", rv, out, stderr)
	}
	if out, _, rv := run("--from", "second"); rv != 0 || out != "c-1.0_1\n" {
		t.Errorf("--from needs no index: status %d, %q", rv, out)
	}
	os.RemoveAll(conf)
	if _, stderr, rv := run("--unavailable"); rv != exitFailure || !strings.Contains(stderr, "no repository is enabled") {
		t.Errorf("no repository: status %d, %q", rv, stderr)
	}
}
