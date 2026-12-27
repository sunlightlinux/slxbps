package main

import (
	"strings"
	"testing"
)

// An option of eopkg that slxbps has not is answered with why, and one
// it has under another name with that name, where the command has it.
func TestEopkgOptions(t *testing.T) {
	for line, says := range map[string]string{
		"install -y --component system.base":  "--component is eopkg's: XBPS has no components",
		"--download-workers 4 upgrade":        "--download-workers is eopkg's: XBPS downloads one",
		"upgrade --security-only":             "do not say which versions mend a fault of security",
		"--username me list-repo":             "https://USER:PASSWORD@HOST/...",
		"list-installed --with-build-host=x":  "do not say where they were built",
		"search-file --long /etc/passwd":      "\"slxbps info PACKAGE...\" shows",
		"info --files --sort-by size foo":     "slxbps files --size PACKAGE",
		"add-repo --no-fetch x https://e.org": "unless --sync is given",
		"install --exclude dep foo":           "a new dependency cannot be left out",
		"install foo --exclude-from f":        "\"slxbps hold PACKAGE\" first",
		// Of the commands that remove it is another option here.
		"remove --ignore-dependency foo":  "here it is \"--force-revdeps\"",
		"install --ignore-dependency foo": "or not at all",
		"add-repo --at 0 x https://e.org": "here it is \"--priority\"",
		"search --installdb foo":          "here it is \"--installed\"",
		"index --compression-types xz .":  "here it is \"--compression\"",
		"info --xml foo":                  "here it is \"--json\"",
	} {
		f := &fake{}
		out, stderr, rv := slx(t, f, append([]string{"-r", t.TempDir()}, strings.Fields(line)...)...)
		if rv != exitUsage || out != "" || len(f.calls) != 0 || !strings.Contains(stderr, says) || strings.Contains(stderr, "Did you mean") {
			t.Errorf("%s: status %d, ran %q, %q", line, rv, f.calls, stderr)
		}
	}
	// What slxbps has under the same name is its own option.
	if _, stderr, rv := slx(t, &fake{}, "--no-history", "-r", root(t, "foo-1_1"), "-R", "/r", "upgrade", "--no-sync", "--exclude", "foo"); rv != 0 {
		t.Errorf("upgrade --exclude: status %d, %q", rv, stderr)
	}
	if _, stderr, rv := slx(t, &fake{}, "-r", root(t), "-R", "/r", "list-upgrades", "--long"); rv != 0 {
		t.Errorf("list-upgrades --long: status %d, %q", rv, stderr)
	}
}

// "check --config PACKAGE" is eopkg's check of the configuration files.
// The global option takes a directory, and the package was taken for
// it: the check ran on the configuration of a directory that is not
// there, and on every package. A path is still a directory.
func TestCheckConfigIsEopkgs(t *testing.T) {
	r := t.TempDir()
	for _, line := range []string{"check --config", "check --config foo", "check foo --config bar", "check --config --json"} {
		f := &fake{}
		out, stderr, rv := slx(t, f, append([]string{"-r", r}, strings.Fields(line)...)...)
		if rv != exitUsage || out != "" || len(f.calls) != 0 || !strings.Contains(stderr, "\"slxbps check --conf-files\"") {
			t.Errorf("%s: status %d, ran %q, %q", line, rv, f.calls, stderr)
		}
	}
	x := "xbps-pkgdb -r " + r + " -C "
	for line, want := range map[string]string{
		"check --config /etc/xbps.d":    x + "/etc/xbps.d -a",
		"check --config ./conf foo":     x + "./conf -- foo",
		"check --config . foo":          x + ". -- foo",
		"check --config=conf foo":       x + "conf -- foo",
		"--config conf check foo":       x + "conf -- foo",
		"check -C conf foo":             x + "conf -- foo",
		"check -C conf -- foo --config": x + "conf -- foo --config",
	} {
		f := &fake{}
		if _, stderr, rv := slx(t, f, append([]string{"-r", r}, strings.Fields(line)...)...); rv != 0 || len(f.calls) != 1 || f.calls[0] != want {
			t.Errorf("%s: status %d, ran %q, %q", line, rv, f.calls, stderr)
		}
	}
}
