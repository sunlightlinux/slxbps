package main

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// update-repo with repositories named fetches their indexes and no
// other's; one that is nowhere stops it before anything is fetched.
func TestUpdateRepoNamed(t *testing.T) {
	r := root(t)
	slx(t, &fake{}, "-r", r, "add-repo", "main", "https://example.org/main")
	slx(t, &fake{}, "-r", r, "add-repo", "extra", "https://example.org/extra")
	slx(t, &fake{}, "-r", r, "add-repo", "off", "https://example.org/off")
	slx(t, &fake{}, "-r", r, "disable-repo", "off")
	x := "xbps-install -r " + r + " "
	for line, want := range map[string]string{
		"update-repo":            x + "-S",
		"update-repo extra":      x + "--repository=https://example.org/extra -i -S",
		"update-repo extra main": x + "--repository=https://example.org/extra --repository=https://example.org/main -i -S",
		// By its URL, and once when it is named twice.
		"ur -f https://example.org/main main": x + "--repository=https://example.org/main -i -S",
		// Disabled: what is said of one whose index is not fetched
		// is not said of it.
		"update-repo off": x + "--repository=https://example.org/off -i -S",
	} {
		f := &fake{}
		_, stderr, rv := slx(t, f, append([]string{"-r", r}, strings.Fields(line)...)...)
		if rv != 0 || stderr != "" || !reflect.DeepEqual(f.calls, []string{want}) {
			t.Errorf("%s: status %d, ran %q, %q", line, rv, f.calls, stderr)
		}
	}
	f := &fake{}
	if _, stderr, rv := slx(t, f, "-r", r, "update-repo", "main", "nosuch"); rv != 2 || len(f.calls) != 0 || !strings.Contains(stderr, "no repository nosuch") {
		t.Errorf("unknown: status %d, ran %q, %q", rv, f.calls, stderr)
	}
}

// upgrade --from and list-upgrades --from give the tools one
// repository and leave the configured ones out, in every run they
// make: the dry run, the one that updates the xbps package first.
func TestUpgradeFrom(t *testing.T) {
	r := root(t, "foo-1.0_1")
	slx(t, &fake{}, "-r", r, "add-repo", "main", "https://example.org/main")
	slx(t, &fake{}, "-r", r, "add-repo", "extra", "https://example.org/extra")
	x := "xbps-install -r " + r + " --repository=https://example.org/extra -i "
	for line, want := range map[string][]string{
		"upgrade --from extra":                               {x + "-u -S"},
		"upgrade --no-sync --from https://example.org/extra": {x + "-u"},
		"-y upgrade --from extra foo":                        {x + "-y -u -S -- foo"},
		"list-upgrades --from extra":                         {x + "-u -n"},
		"list-upgrades -S --from extra":                      {x + "-S", x + "-u -n"},
		// Without it, as ever.
		"upgrade": {"xbps-install -r " + r + " -u -S"},
	} {
		f := &fake{}
		_, stderr, rv := slx(t, f, append([]string{"--no-history", "-r", r}, strings.Fields(line)...)...)
		if rv != 0 || stderr != "" || !reflect.DeepEqual(f.calls, want) {
			t.Errorf("%s: status %d, ran %q, want %q, %q", line, rv, f.calls, want, stderr)
		}
	}
	f := &fake{answers: answers{
		x + "-u":         {rv: 16},
		x + "-u -n xbps": {out: "xbps-0.60_1 update x86_64 /r 1 2\n"},
	}}
	slx(t, f, "--no-history", "-r", r, "upgrade", "--no-sync", "--from", "extra")
	if want := []string{x + "-u", x + "-u -n xbps", x + "-u xbps", x + "-u"}; !reflect.DeepEqual(f.calls, want) {
		t.Errorf("the xbps package first: ran %q", f.calls)
	}
	f = &fake{}
	if _, stderr, rv := slx(t, f, "-r", r, "upgrade", "--from", "nosuch"); rv != 2 || len(f.calls) != 0 || !strings.Contains(stderr, "no repository nosuch") {
		t.Errorf("unknown: status %d, ran %q, %q", rv, f.calls, stderr)
	}
}

// info --from shows the package of one repository, though another
// version is installed and another repository is asked first.
func TestInfoFrom(t *testing.T) {
	r := root(t, "foo-1.0_1")
	first, second := filepath.Join(t.TempDir(), "first"), filepath.Join(t.TempDir(), "second")
	writeRepo(t, first, "foo-1.2_1", "bar-1_1")
	writeRepo(t, second, "foo-1.1_1")
	slx(t, &fake{}, "-r", r, "add-repo", "-p", "10", "first", first)
	slx(t, &fake{}, "-r", r, "add-repo", "second", second)
	x := "xbps-query -r " + r + " --repository=" + second + " -i -R "
	for line, want := range map[string]string{
		"info --from second foo":    x + "-- foo",
		"info --from second -f foo": x + "-f -- foo",
	} {
		f := &fake{}
		if _, stderr, rv := slx(t, f, append([]string{"-r", r}, strings.Fields(line)...)...); rv != 0 || stderr != "" || !reflect.DeepEqual(f.calls, []string{want}) {
			t.Errorf("%s: status %d, ran %q, %q", line, rv, f.calls, stderr)
		}
	}
	if got := compact(jsonOf(t, &fake{}, 0, "-r", r, "info", "--from", "second", "-p", "pkgver", "foo")); got != `[{"pkgver":"foo-1.1_1","properties":{"pkgver":"foo-1.1_1"},"source":"repository"}]` {
		t.Errorf("json: %s", got)
	}
	// What only another repository has is not in this one.
	if _, stderr, rv := slx(t, &fake{}, "--json", "-r", r, "info", "--from", "second", "bar"); rv != 2 || !strings.Contains(stderr, "no package bar in the repository second") {
		t.Errorf("not there: status %d, %q", rv, stderr)
	}
	f := &fake{}
	if _, stderr, rv := slx(t, f, "-r", r, "info", "--from", "second", "./foo-1_1.noarch.xbps"); rv != exitUsage || len(f.calls) != 0 || !strings.Contains(stderr, "is a package file") {
		t.Errorf("a file: status %d, ran %q, %q", rv, f.calls, stderr)
	}
}

// --repository is a URL or a directory. The name of a repository, as
// eopkg's "upgrade --repository" takes, went to the tools as a
// directory that is not there; it is refused, with how to ask that
// repository alone.
func TestRepositoryIsNoName(t *testing.T) {
	r := root(t)
	slx(t, &fake{}, "-r", r, "add-repo", "extra", "https://example.org/extra")
	slx(t, &fake{}, "-r", r, "add-repo", "off", "https://example.org/off")
	slx(t, &fake{}, "-r", r, "disable-repo", "off")
	t.Chdir(t.TempDir())
	for line, says := range map[string]string{
		"upgrade --repository extra":        `"slxbps upgrade --from extra"`,
		"upgrade -R off":                    `"slxbps upgrade --from off"`,
		"-R extra search foo":               `"slxbps search --from extra"`,
		"list-available --repository extra": `"slxbps list-available extra"`,
		"update-repo --repository=extra":    `"slxbps update-repo extra"`,
		"install --repository extra foo":    `--repository=URL`,
		"install -R /r -R extra foo":        `--repository extra: `,
	} {
		f := &fake{}
		out, stderr, rv := slx(t, f, append([]string{"-r", r}, strings.Fields(line)...)...)
		if rv != exitUsage || out != "" || len(f.calls) != 0 || !strings.Contains(stderr, says) {
			t.Errorf("%s: status %d, ran %q, %q", line, rv, f.calls, stderr)
		}
	}
	// What is no name is XBPS's to judge, and a directory of that name
	// is a directory.
	os.Mkdir("extra", 0o755)
	for _, repo := range []string{"nosuch", "/nosuch", "https://example.org/x", "extra"} {
		f := &fake{}
		want := []string{"xbps-install -r " + r + " --repository=" + repo + " -u"}
		if _, stderr, rv := slx(t, f, "--no-history", "-r", r, "upgrade", "--no-sync", "-R", repo); rv != 0 || !reflect.DeepEqual(f.calls, want) {
			t.Errorf("%s: status %d, ran %q, %q", repo, rv, f.calls, stderr)
		}
	}
}

// -r is eopkg's --repository, and the root directory here: the name of
// a repository after it, and no directory of that name, is refused, as
// --repository refuses it. The repositories are those of the command
// line without it.
func TestRootdirIsNoRepositoryName(t *testing.T) {
	r := root(t)
	slx(t, &fake{}, "-r", r, "add-repo", "extra", "https://example.org/extra")
	wd := t.TempDir()
	t.Chdir(wd)
	for line, says := range map[string]string{
		"upgrade -r extra":              `"slxbps upgrade --from extra"`,
		"-r extra -y upgrade":           `"slxbps upgrade --from extra"`,
		"search --rootdir extra foo":    `"slxbps search --from extra"`,
		"list-available -r extra":       `"slxbps list-available extra"`,
		"update-repo -r extra":          `"slxbps update-repo extra"`,
		"install -r extra foo":          `--repository=URL`,
		"add-repo -r extra x /srv/repo": `--rootdir ./extra`,
	} {
		f := &fake{}
		out, stderr, rv := slx(t, f, append([]string{"-r", r}, strings.Fields(line)...)...)
		if rv != exitUsage || out != "" || len(f.calls) != 0 || !strings.Contains(stderr, "--rootdir extra: that is the name of a repository") || !strings.Contains(stderr, says) {
			t.Errorf("%s: status %d, ran %q, %q", line, rv, f.calls, stderr)
		}
	}
	if ents, _ := os.ReadDir(wd); len(ents) != 0 {
		t.Errorf("made %v", ents)
	}
	// A root directory that is not there yet is made; one written as a
	// path is that one, and so is one that is there under the name of
	// a repository.
	for name, dir := range map[string]string{"x": "new", "y": "./extra"} {
		if _, stderr, rv := slx(t, &fake{}, "-r", r, "-r", dir, "add-repo", name, "/srv/x"); rv != 0 {
			t.Errorf("-r %s: status %d, %q", dir, rv, stderr)
		}
		if _, err := os.Stat(filepath.Join(wd, dir, "etc/xbps.d/50-repository-"+name+".conf")); err != nil {
			t.Error(err)
		}
	}
	if out, stderr, rv := slx(t, &fake{}, "-r", r, "-r", "extra", "list-repo"); rv != 0 || !strings.Contains(out, "/srv/x") {
		t.Errorf("-r extra, a directory: status %d, %q, %q", rv, out, stderr)
	}
}

// list-available with several repositories lists theirs and no
// other's, in every form it has.
func TestListAvailableNamed(t *testing.T) {
	r := root(t)
	dir := t.TempDir()
	for name, pkg := range map[string]string{"main": "a-1_1", "extra": "b-1_1", "other": "c-1_1"} {
		writeRepo(t, filepath.Join(dir, name), pkg)
		slx(t, &fake{}, "-r", r, "add-repo", name, filepath.Join(dir, name))
	}
	x := "xbps-query -r " + r + " --repository=" + dir + "/extra --repository=" + dir + "/main -i -Rs "
	for _, opts := range []string{"", "--uninstalled", "--json", "--long"} {
		f := &fake{answers: answers{x: {out: "[-] a-1_1 a package\n[-] b-1_1 a package\n"}}}
		args := append(append([]string{"-r", r}, strings.Fields(opts)...), "extra", "main")
		args = slices.Insert(args, 2, "list-available")
		out, stderr, rv := slx(t, f, args...)
		if rv != 0 || stderr != "" || !reflect.DeepEqual(f.calls, []string{x}) || (opts != "" && !strings.Contains(out, "b-1_1")) {
			t.Errorf("%q: status %d, ran %q, %q, %q", opts, rv, f.calls, out, stderr)
		}
	}
	f := &fake{}
	if _, stderr, rv := slx(t, f, "-r", r, "list-available", "main", "nosuch"); rv != 2 || len(f.calls) != 0 || !strings.Contains(stderr, "no repository nosuch") {
		t.Errorf("unknown: status %d, ran %q, %q", rv, f.calls, stderr)
	}
}

// --from several times asks all of those, in the order given, in every
// command that has it.
func TestFromSeveral(t *testing.T) {
	r := root(t, "foo-1.0_1")
	for _, n := range []string{"one", "two", "three"} {
		slx(t, &fake{}, "-r", r, "add-repo", n, "https://example.org/"+n)
	}
	from := " --from three --from one"
	x := " -r " + r + " --repository=https://example.org/three --repository=https://example.org/one -i "
	for line, want := range map[string]string{
		"upgrade" + from:       "xbps-install" + x + "-u -S",
		"list-upgrades" + from: "xbps-install" + x + "-u -n",
		"info" + from + " foo": "xbps-query" + x + "-R -- foo",
		"search" + from + " p": "xbps-query" + x + "-Rs -- p",
	} {
		f := &fake{}
		_, stderr, rv := slx(t, f, append([]string{"--no-history", "-r", r}, strings.Fields(line)...)...)
		if rv != 0 || stderr != "" || !reflect.DeepEqual(f.calls, []string{want}) {
			t.Errorf("%s: status %d, %q, ran %q\nwant %q", line, rv, stderr, f.calls, want)
		}
		f = &fake{}
		line = strings.Replace(line, "three", "nosuch", 1)
		if _, stderr, rv := slx(t, f, append([]string{"--no-history", "-r", r}, strings.Fields(line)...)...); rv != 2 || len(f.calls) != 0 || !strings.Contains(stderr, "no repository nosuch") {
			t.Errorf("%s: status %d, ran %q, %q", line, rv, f.calls, stderr)
		}
	}
	dir := t.TempDir()
	first, second := filepath.Join(dir, "first"), filepath.Join(dir, "second")
	writeRepo(t, first, "foo-1.2_1")
	writeRepo(t, second, "bar-1_1")
	slx(t, &fake{}, "-r", r, "add-repo", "first", first)
	slx(t, &fake{}, "-r", r, "add-repo", "second", second)
	if _, stderr, rv := slx(t, &fake{}, "--json", "-r", r, "info", "--from", "first", "--from", "second", "nosuch"); rv != 2 || !strings.Contains(stderr, "no package nosuch in the repositories first, second") {
		t.Errorf("not there: status %d, %q", rv, stderr)
	}
}
