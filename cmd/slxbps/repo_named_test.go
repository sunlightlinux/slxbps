package main

import (
	"path/filepath"
	"reflect"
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
