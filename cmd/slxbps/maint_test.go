package main

import (
	"reflect"
	"strings"
	"testing"
)

// check --only: some of the checks of xbps-pkgdb, each once, by the
// names it has; "deps" is "dependencies".
func TestCheckOnly(t *testing.T) {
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
		if _, stderr, rv := slx(t, f, args...); rv != 0 || !reflect.DeepEqual(f.calls, []string{c.want}) {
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
		"depends --graph vim":    "xbps-dgraph -r " + r + " -f -- vim",
		"depends --graph mpv":    "xbps-dgraph -r " + r + " -f -R -- mpv",
		"depends -a --graph vim": "xbps-dgraph -r " + r + " -f -R -- vim",
	} {
		f := &fake{}
		if _, stderr, rv := slx(t, f, append([]string{"-r", r}, strings.Fields(line)...)...); rv != 0 || !reflect.DeepEqual(f.calls, []string{want}) {
			t.Errorf("%s: status %d, ran %q, %q", line, rv, f.calls, stderr)
		}
	}
	for _, line := range []string{"depends --graph --full vim", "depends --graph --json vim", "depends --graph ./vim-9.1_1.x86_64.xbps"} {
		f := &fake{}
		if _, _, rv := slx(t, f, append([]string{"-r", r}, strings.Fields(line)...)...); rv != exitUsage || len(f.calls) != 0 {
			t.Errorf("%s: status %d, ran %q", line, rv, f.calls)
		}
	}
}
