package main

import (
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// check --only: some of the checks of xbps-pkgdb, each once, by the
// names it has; "deps" is "dependencies".
func TestCheckOnly(t *testing.T) {
	// Not the packages of the machine that runs the test.
	r := root(t, "foo-1.0_1")
	for _, c := range []struct {
		line string
		want string
	}{
		{"check --only deps", "xbps-pkgdb --checks dependencies -a"},
		{"check --only files,pkgdb,files", "xbps-pkgdb --checks files,pkgdb -a"},
		{"check --only files --only alternatives foo", "xbps-pkgdb --checks files,alternatives -- foo"},
		{"check --only= files , dependencies ", "xbps-pkgdb --checks files,dependencies -a"},
		{"check", "xbps-pkgdb -a"},
	} {
		f := &fake{}
		args := strings.Fields(c.line)
		if strings.HasPrefix(c.line, "check --only= ") {
			args = []string{"check", "--only= files , dependencies "}
		}
		if _, stderr, rv := slx(t, f, append([]string{"-r", r}, args...)...); rv != 0 || !reflect.DeepEqual(f.calls, []string{strings.Replace(c.want, "xbps-pkgdb", "xbps-pkgdb -r "+r, 1)}) {
			t.Errorf("%s: status %d, ran %q, %q", c.line, rv, f.calls, stderr)
		}
	}
	for line, says := range map[string]string{
		"check --only nothing":           `no check "nothing": there are files, dependencies, alternatives, pkgdb`,
		"check --only ,":                 "--only names no check",
		"check --only files --cache":     "not with --cache, --conf-files or --reinstall",
		"check --only files --reinstall": "not with --cache, --conf-files or --reinstall",
	} {
		f := &fake{}
		if _, stderr, rv := slx(t, f, strings.Fields(line)...); rv != exitUsage || len(f.calls) != 0 || !strings.Contains(stderr, says) {
			t.Errorf("%s: status %d, ran %q, %q", line, rv, f.calls, stderr)
		}
	}
}

// configure-pending --deps for the packages named, --ignore for all.
func TestConfigureOptions(t *testing.T) {
	r := t.TempDir()
	for _, c := range []struct {
		line string
		want string
	}{
		{"configure-pending -x foo", "xbps-reconfigure -r " + r + " -x -- foo"},
		{"configure-pending -f --deps foo bar", "xbps-reconfigure -r " + r + " -f -x -- foo bar"},
		{"configure-pending -i foo --ignore bar", "xbps-reconfigure -r " + r + " -a -i foo -i bar"},
	} {
		f := &fake{}
		if _, stderr, rv := slx(t, f, append([]string{"-r", r, "--no-history"}, strings.Fields(c.line)...)...); rv != 0 || !reflect.DeepEqual(f.calls, []string{c.want}) {
			t.Errorf("%s: status %d, ran %q, %q", c.line, rv, f.calls, stderr)
		}
	}
	for line, says := range map[string]string{
		"configure-pending --deps":     "--deps is for the packages named",
		"configure-pending -i foo bar": "--ignore is for all the packages, with none named",
	} {
		f := &fake{}
		if _, stderr, rv := slx(t, f, append([]string{"-r", r}, strings.Fields(line)...)...); rv != exitUsage || len(f.calls) != 0 || !strings.Contains(stderr, says) {
			t.Errorf("%s: status %d, ran %q, %q", line, rv, f.calls, stderr)
		}
	}
}

// alternatives --package: the groups of one installed package.
func TestAlternativesPackage(t *testing.T) {
	r := root(t, "vim-9.1_1")
	f := &fake{}
	if _, stderr, rv := slx(t, f, "-r", r, "alternatives", "--package", "vim"); rv != 0 || !reflect.DeepEqual(f.calls, []string{"xbps-alternatives -r " + r + " -l -- vim"}) {
		t.Errorf("status %d, ran %q, %q", rv, f.calls, stderr)
	}
	f = &fake{}
	if _, stderr, rv := slx(t, f, "-r", r, "alternatives", "--package", "nvi"); rv != 2 || len(f.calls) != 0 || stderr != "slxbps: nvi is not installed\n" {
		t.Errorf("not installed: status %d, ran %q, %q", rv, f.calls, stderr)
	}
	for _, line := range []string{"alternatives --package vim vi", "alternatives --set vim --package vim"} {
		if _, _, rv := slx(t, &fake{}, append([]string{"-r", r}, strings.Fields(line)...)...); rv != exitUsage {
			t.Errorf("%s: status %d", line, rv)
		}
	}
}

// A command of eopkg that slxbps has not is answered with why.
func TestEopkgOnly(t *testing.T) {
	for line, says := range map[string]string{
		"clean":        "slxbps: clean is a command of eopkg that slxbps has not: eopkg clean removes stale locks",
		"rdb":          "rdb is a command of eopkg that slxbps has not: the package database of XBPS is one file",
		"lc":           "XBPS has no components",
		"emerge foo":   "xbps-src",
		"delta a b":    "no delta packages",
		"list-pending": "",
	} {
		f := &fake{}
		_, stderr, rv := slx(t, f, append([]string{"-r", t.TempDir()}, strings.Fields(line)...)...)
		if says == "" {
			if rv == exitUsage {
				t.Errorf("%s: %q", line, stderr)
			}
			continue
		}
		if rv != exitUsage || len(f.calls) != 0 || !strings.Contains(stderr, says) || strings.Contains(stderr, "unknown command") {
			t.Errorf("%s: status %d, %q", line, rv, stderr)
		}
	}
	for name := range eopkgOnly {
		if lookup(name) != nil {
			t.Errorf("%s is a command of slxbps", name)
		}
	}
}

// depends --graph: xbps-dgraph of the installed package, or of the
// one of the repositories.
func TestDependencyGraph(t *testing.T) {
	r := root(t, "vim-9.1_1")
	for line, want := range map[string]string{
		"depends --graph vim":    "xbps-dgraph -r " + r + " -c /proc/self/nonexistent -f -- vim",
		"depends --graph mpv":    "xbps-dgraph -r " + r + " -c /proc/self/nonexistent -f -R -- mpv",
		"depends -a --graph vim": "xbps-dgraph -r " + r + " -c /proc/self/nonexistent -f -R -- vim",
	} {
		f := &fake{}
		if _, stderr, rv := slx(t, f, append([]string{"-r", r}, strings.Fields(line)...)...); rv != 0 || !reflect.DeepEqual(f.calls, []string{want}) {
			t.Errorf("%s: status %d, ran %q, %q", line, rv, f.calls, stderr)
		}
	}
	for _, line := range []string{"depends --graph --full vim", "depends --graph --json vim", "depends --graph ./vim-9.1_1.x86_64.xbps", "depends --graph -R /srv/r vim", "depends --graph --ignore-conf-repos -R /srv/r vim"} {
		f := &fake{}
		if _, _, rv := slx(t, f, append([]string{"-r", r}, strings.Fields(line)...)...); rv != exitUsage || len(f.calls) != 0 {
			t.Errorf("%s: status %d, ran %q", line, rv, f.calls)
		}
	}
}

// update-repo --force: the copies of the remote indexes are of the
// epoch while the tool fetches, so that it fetches them whole; where
// the fetch fails, a copy not fetched gets its date back.
func TestUpdateRepoForce(t *testing.T) {
	r := root(t, "foo-1.0_1")
	uri := "https://example.org/r"
	e := &env{stdin: strings.NewReader(""), stdout: &strings.Builder{}, stderr: &strings.Builder{}, run: (&fake{}).run}
	e.opts = options{"rootdir": {r}, "repository": {uri}}
	h, err := e.handle()
	if err != nil {
		t.Fatal(err)
	}
	path := repodataPath(h, uri)
	was := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	epoch := func() bool {
		fi, err := os.Stat(path)
		return err == nil && fi.ModTime().Equal(time.Unix(0, 0))
	}
	for _, fetched := range []bool{true, false} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		os.WriteFile(path, []byte("old"), 0o644)
		os.Chtimes(path, was, was)
		// During the run the copy is there, of the epoch, which
		// XBPS fetches whole over.
		var during []bool
		run := func(tool string, args []string, w io.Writer) int {
			during = append(during, epoch())
			if fetched {
				os.WriteFile(path, []byte("new"), 0o644)
				return 0
			}
			return 1
		}
		var out, errb strings.Builder
		rv := dispatch(&env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: run}, []string{"-r", r, "-R", uri, "update-repo", "-f"})
		got, _ := os.ReadFile(path)
		fi, _ := os.Stat(path)
		want := map[bool]string{true: "new", false: "old"}[fetched]
		if (rv == 0) != fetched || string(got) != want || fi.ModTime().Equal(was) == fetched || !reflect.DeepEqual(during, []bool{true}) {
			t.Errorf("fetched %v: status %d, index %q of %v, of the epoch during the run %v, %q", fetched, rv, got, fi.ModTime(), during, errb.String())
		}
	}
	// Fetched from a server that gives no date, the copy is of the
	// epoch, as XBPS leaves it: a fetch that went well restores none.
	os.WriteFile(path, []byte("old"), 0o644)
	os.Chtimes(path, was, was)
	dateless := func(string, []string, io.Writer) int {
		os.WriteFile(path, []byte("new"), 0o644)
		os.Chtimes(path, time.Unix(0, 0), time.Unix(0, 0))
		return 0
	}
	dispatch(&env{stdin: strings.NewReader(""), stdout: &strings.Builder{}, stderr: &strings.Builder{}, run: dateless}, []string{"-r", r, "-R", uri, "update-repo", "-f"})
	if !epoch() {
		t.Errorf("a dateless index fetched got another date back")
	}
	os.Chtimes(path, was, was)
	// Without --force the copy keeps its date.
	var during []bool
	run := func(string, []string, io.Writer) int {
		during = append(during, epoch())
		return 0
	}
	dispatch(&env{stdin: strings.NewReader(""), stdout: &strings.Builder{}, stderr: &strings.Builder{}, run: run}, []string{"-r", r, "-R", uri, "update-repo"})
	if !reflect.DeepEqual(during, []bool{false}) {
		t.Errorf("without --force: %v", during)
	}
}

// check of a name that is not installed fails and says so, as other
// commands do, and the packages that are installed are checked all the
// same; a virtual package is the one that provides it.
func TestCheckNotInstalled(t *testing.T) {
	r := root(t, "tool-1.0_1")
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	data, _ := os.ReadFile(db)
	os.WriteFile(db, []byte(strings.Replace(string(data), "<key>state</key>", "<key>provides</key><array><string>virt-1_1</string></array><key>state</key>", 1)), 0o644)
	run := "xbps-pkgdb -r " + r + " -- "
	for _, c := range []struct {
		line  string
		calls []string
		rv    int
		says  string
	}{
		{"check tool", []string{run + "tool"}, 0, ""},
		{"check toll", nil, 2, "slxbps: toll is not installed\nslxbps: toll: did you mean tool?\n"},
		{"check nope tool", []string{run + "tool"}, 2, "slxbps: nope is not installed\n"},
		{"check virt", []string{run + "tool"}, 0, ""},
		// A list of files is found by the name.
		{"check tool-1.0_1", []string{run + "tool"}, 0, ""},
		{"check tool>=1", []string{run + "tool"}, 0, ""},
		{"check virt>=1", []string{run + "tool"}, 0, ""},
		{"check virt-1_1", []string{run + "tool"}, 0, ""},
		{"check tool-1.0_1 tool>=1 virt>=1 virt-1_1", []string{run + "tool"}, 0, ""},
		{"check virt-9.9_9 tool-2.0_1", nil, 2, "slxbps: virt-9.9_9 is not installed\nslxbps: tool-2.0_1 is not installed\n"},
		{"check --reinstall nope", nil, 2, "slxbps: nope is not installed\n"},
		{"-n check --reinstall nope virt", []string{run + "tool"}, 2, "slxbps: nope is not installed\n"},
	} {
		f := &fake{}
		_, stderr, rv := slx(t, f, append([]string{"-r", r}, strings.Fields(c.line)...)...)
		if rv != c.rv || !slices.Equal(f.calls, c.calls) || stderr != c.says {
			t.Errorf("%s: status %d, ran %q, %q", c.line, rv, f.calls, stderr)
		}
	}
	// So it is in a root that has no package database, and none is made.
	for _, line := range []string{"check nope", "--json check nope", "check --only files nope", "check --conf-files nope", "check --reinstall nope"} {
		empty := t.TempDir()
		f := &fake{}
		out, stderr, rv := slx(t, f, append([]string{"-r", empty}, strings.Fields(line)...)...)
		if rv != 2 || len(f.calls) != 0 || stderr != "slxbps: nope is not installed\n" || (out != "") != strings.HasPrefix(line, "--json") {
			t.Errorf("%s in an empty root: status %d, ran %q, %q, %q", line, rv, f.calls, out, stderr)
		}
		if exists(filepath.Join(empty, "var/db/xbps")) {
			t.Errorf("%s in an empty root made a package database", line)
		}
	}
	// What the check itself finds is the status.
	f := &fake{answers: answers{run + "tool": {rv: 1}}}
	if _, _, rv := slx(t, f, "-r", r, "check", "nope", "tool"); rv != 1 {
		t.Errorf("a failed check: status %d", rv)
	}
}
