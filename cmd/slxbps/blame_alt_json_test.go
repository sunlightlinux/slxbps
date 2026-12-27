package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// blame --json: what the tool answers for each property, those that are
// there; the password of a repository is not in it.
func TestBlameJSON(t *testing.T) {
	type answer = struct {
		out string
		rv  int
	}
	r := root(t, "a-1.0_1")
	// a provides v, and is what is told of by that name.
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	data, _ := os.ReadFile(db)
	os.WriteFile(db, []byte(strings.Replace(string(data), "<key>pkgver</key>", "<key>provides</key><array><string>v-1_1</string></array><key>pkgver</key>", 1)), 0o644)
	f := &fake{answers: map[string]answer{
		"xbps-query -r " + r + " -p pkgver -- a":          {"a-1.0_1\n", 0},
		"xbps-query -r " + r + " -p maintainer -- a":      {"Me <me@example.org>\n", 0},
		"xbps-query -r " + r + " -p build-date -- a":      {"2026-12-01 10:00 UTC\n", 0},
		"xbps-query -r " + r + " -p repository -- a":      {"https://u:secret@e.org/r\n", 0},
		"xbps-query -r " + r + " -p pkgver -- b":          {"", 2},
		"xbps-query -r " + r + " -R -p pkgver -- b":       {"b-2.0_1\n", 0},
		"xbps-query -r " + r + " -R -p homepage -- b":     {"https://e.org/b\n", 0},
		"xbps-query -r " + r + " -p pkgver -- nothing":    {"", 2},
		"xbps-query -r " + r + " -R -p pkgver -- nothing": {"", 2},
	}}
	want := `[{"build_date":"2026-12-01 10:00 UTC","maintainer":"Me \u003cme@example.org\u003e","pkgver":"a-1.0_1","repository":"https://***@e.org/r","source":"installed"},` +
		`{"homepage":"https://e.org/b","pkgver":"b-2.0_1","source":"repository"}]`
	if got := compact(jsonOf(t, f, 0, "-r", r, "blame", "a", "b")); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	f.answers["xbps-query -r "+r+" -p pkgver -- a-1.0_1"] = answer{"a-1.0_1\n", 0}
	if got := compact(jsonOf(t, f, 0, "-r", r, "blame", "v")); got != `[{"pkgver":"a-1.0_1","source":"installed"}]` {
		t.Errorf("a virtual package: %s", got)
	}
	if out, stderr, rv := slx(t, f, "-r", r, "--json", "blame", "nothing"); rv != 2 || out != "[]\n" {
		t.Errorf("nothing: status %d, %q, %q", rv, out, stderr)
	}
	out, _, _ := slx(t, f, "-r", r, "blame", "a")
	if !strings.Contains(out, "\nBuilt:      2026-12-01 10:00 UTC\n") {
		t.Errorf("no date of the build:\n%s", out)
	}
}

func TestAlternativesJSON(t *testing.T) {
	r := t.TempDir()
	db := filepath.Join(r, "var/db/xbps")
	os.MkdirAll(db, 0o755)
	pkg := func(name, alts string) string {
		return "<key>" + name + "</key><dict><key>alternatives</key><dict>" + alts + "</dict><key>pkgver</key><string>" + name + "-1.0_1</string><key>state</key><string>installed</string></dict>"
	}
	vi := func(name string) string {
		return "<key>vi</key><array><string>vi:/usr/bin/" + name + "</string><string>/usr/man/vi.1:/usr/man/" + name + ".1</string></array>"
	}
	os.WriteFile(filepath.Join(db, "pkgdb-0.38.plist"), []byte(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>_XBPS_ALTERNATIVES_</key><dict><key>vi</key><array><string>nvi</string><string>vim</string></array>`+
		`<key>ex</key><array><string>vim</string></array></dict>`+pkg("nvi", vi("nvi"))+pkg("vim", vi("vim")+"<key>ex</key><array><string>ex:/usr/bin/vim</string></array>")+"</dict></plist>\n"), 0o644)
	links := func(name string) string {
		return `"links":[{"link":"vi","target":"/usr/bin/` + name + `"},{"link":"/usr/man/vi.1","target":"/usr/man/` + name + `.1"}],"package":"` + name + `"`
	}
	ex := `{"current":"vim","group":"ex","packages":[{"links":[{"link":"ex","target":"/usr/bin/vim"}],"package":"vim"}]}`
	for _, c := range []struct {
		args []string
		want string
	}{
		{nil, "[" + ex + `,{"current":"nvi","group":"vi","packages":[{` + links("nvi") + "},{" + links("vim") + "}]}]"},
		{[]string{"ex"}, "[" + ex + "]"},
		{[]string{"nothing"}, "[]"},
		{[]string{"--package", "nvi"}, `[{"current":"nvi","group":"vi","packages":[{` + links("nvi") + "}]}]"},
		{[]string{"--package", "nvi-1.0_1"}, `[{"current":"nvi","group":"vi","packages":[{` + links("nvi") + "}]}]"},
	} {
		f := &fake{}
		if got := compact(jsonOf(t, f, 0, append([]string{"-r", r, "alternatives"}, c.args...)...)); got != c.want || len(f.calls) != 0 {
			t.Errorf("%q: ran %q\n got %s\nwant %s", c.args, f.calls, got, c.want)
		}
	}
	f := &fake{}
	if _, stderr, rv := slx(t, f, "-r", r, "--json", "alternatives", "--set", "vim"); rv != exitUsage || len(f.calls) != 0 || !strings.Contains(stderr, "not with --set") {
		t.Errorf("--set: status %d, ran %q, %q", rv, f.calls, stderr)
	}
}

// alternatives --available asks the repositories: the tool with the
// options it has for them, which it otherwise is not given, and --json
// their indexes, each version once, the current one that of the system.
func TestAlternativesAvailable(t *testing.T) {
	r := root(t)
	fixtureAlternatives = map[string]map[string][]string{
		"nvi-1.0_1": {"vi": {"vi:/usr/bin/nvi"}},
		"vim-9.0_1": {"vi": {"vi:/usr/bin/vim"}, "ex": {"ex:/usr/bin/vim"}},
		"vim-9.1_1": {"vi": {"vi:/usr/bin/vim"}},
	}
	defer func() { fixtureAlternatives = nil }()
	one, two := t.TempDir(), t.TempDir()
	writeRepo(t, one, "nvi-1.0_1", "vim-9.0_1", "other-1_1")
	writeRepo(t, two, "nvi-1.0_1", "vim-9.1_1")
	os.WriteFile(filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist"), []byte(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>_XBPS_ALTERNATIVES_</key><dict><key>vi</key><array><string>nvi</string></array></dict></dict></plist>
`), 0o644)
	pkg := func(name, version, links string) string {
		return `{"links":[` + links + `],"package":"` + name + `","pkgver":"` + name + "-" + version + `"}`
	}
	vi := func(target string) string { return `{"link":"vi","target":"/usr/bin/` + target + `"}` }
	ex := `{"current":"","group":"ex","packages":[` + pkg("vim", "9.0_1", `{"link":"ex","target":"/usr/bin/vim"}`) + "]}"
	for _, c := range []struct {
		args []string
		want string
	}{
		{nil, "[" + ex + `,{"current":"nvi","group":"vi","packages":[` + pkg("nvi", "1.0_1", vi("nvi")) + "," + pkg("vim", "9.0_1", vi("vim")) + "," + pkg("vim", "9.1_1", vi("vim")) + "]}]"},
		{[]string{"ex"}, "[" + ex + "]"},
	} {
		f := &fake{}
		if got := compact(jsonOf(t, f, 0, append([]string{"-r", r, "-R", one, "-R", two, "alternatives", "-a"}, c.args...)...)); got != c.want || len(f.calls) != 0 {
			t.Errorf("%q: ran %q\n got %s\nwant %s", c.args, f.calls, got, c.want)
		}
	}
	// A group that no package has is a failure of the tool, which says so:
	// the status is that with --json too.
	f := &fake{}
	if out, stderr, rv := slx(t, f, "-r", r, "-R", one, "--json", "alternatives", "-a", "nothing"); rv != exitFailure || strings.TrimSpace(out) != "[]" || !strings.Contains(stderr, "no alternatives groups found") {
		t.Errorf("no such group: status %d, %q, %q", rv, out, stderr)
	}
	f = &fake{}
	if _, _, rv := slx(t, f, "-r", r, "-R", one, "--ignore-conf-repos", "alternatives", "--available", "vi"); rv != 0 ||
		len(f.calls) != 1 || f.calls[0] != "xbps-alternatives -r "+r+" -l -R -i --repository="+one+" -g vi" {
		t.Errorf("status %d, ran %q", rv, f.calls)
	}
	for _, with := range [][]string{{"--package", "nvi"}, {"--set", "nvi"}} {
		f := &fake{}
		if _, stderr, rv := slx(t, f, append([]string{"-r", r, "alternatives", "-a"}, with...)...); rv != exitUsage || len(f.calls) != 0 || !strings.Contains(stderr, "--available") {
			t.Errorf("with %q: status %d, ran %q, %q", with, rv, f.calls, stderr)
		}
	}
}
