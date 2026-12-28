package main

import (
	"os"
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
		"info --files --sort-by size foo":     "slxbps files --long PACKAGE",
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
		// The letters, by the command: -b and -l are two options.
		"-D /mnt upgrade":     "-D, --destdir, is eopkg's; here it is \"--rootdir\"",
		"upgrade -D /mnt":     "here it is \"--rootdir\"",
		"-w 4 upgrade":        "-w, --download-workers, is eopkg's: XBPS downloads one",
		"-u me update-repo":   "-u, --username, is eopkg's: ",
		"-N list-installed":   "-N, --no-color, is eopkg's; here it is \"--no-color\"",
		"info -F foo":         "-F, --files-path, is eopkg's; here it is \"--files\"",
		"upgrade -yb":         "-b, --bypass-update-repo, is eopkg's; here it is \"--no-sync\"",
		"upgrade -f":          "-f, --fetch-only, is eopkg's; here it is \"--download-only\"",
		"list-installed -b":   "do not say where they were built",
		"list-installed -e":   "-e, --explicit, is eopkg's; here it is \"--manual\"",
		"list-newest -s 2026": "-s, --since, is eopkg's; here it is \"--since\"",
		"search -l tr foo":    "-l, --language, is eopkg's: ",
		"search-file -l /x":   "-l, --long, is eopkg's: ",
		"install -x dep foo":  "a new dependency cannot be left out",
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

// A letter that is no option of the command, in eopkg or here, is not
// explained by what another command has.
func TestNoSuchLetter(t *testing.T) {
	for _, line := range []string{"list-repo -b", "hold -F foo", "install --all foo", "history -x", "search-file -b x", "status -l"} {
		if _, stderr, rv := slx(t, &fake{}, append([]string{"-r", t.TempDir()}, strings.Fields(line)...)...); rv != exitUsage || strings.Contains(stderr, "eopkg") {
			t.Errorf("%s: status %d, %q", line, rv, stderr)
		}
	}
}

// "check --config PACKAGE" is eopkg's check of the configuration files.
// The global option takes a directory, and the package was taken for
// it: the check ran on the configuration of a directory that is not
// there, and on every package. A path is still a directory.
func TestCheckConfigIsEopkgs(t *testing.T) {
	r := root(t, "foo-1.0_1")
	for _, line := range []string{"check --config", "check --config foo", "check foo --config bar", "check --config --json"} {
		f := &fake{}
		out, stderr, rv := slx(t, f, append([]string{"-r", r}, strings.Fields(line)...)...)
		if rv != exitUsage || out != "" || len(f.calls) != 0 || !strings.Contains(stderr, "\"slxbps check --conf-files\"") {
			t.Errorf("%s: status %d, ran %q, %q", line, rv, f.calls, stderr)
		}
	}
	x := "xbps-pkgdb -r " + r + " -C "
	for line, want := range map[string]string{
		"check --config /etc/xbps.d": x + "/etc/xbps.d -a",
		"check --config ./conf foo":  x + "./conf -- foo",
		"check --config . foo":       x + ". -- foo",
		"check --config=conf foo":    x + "conf -- foo",
		"--config conf check foo":    x + "conf -- foo",
		"check -C conf foo":          x + "conf -- foo",
	} {
		f := &fake{}
		if _, stderr, rv := slx(t, f, append([]string{"-r", r}, strings.Fields(line)...)...); rv != 0 || len(f.calls) != 1 || f.calls[0] != want {
			t.Errorf("%s: status %d, ran %q, %q", line, rv, f.calls, stderr)
		}
	}
	// After "--" it is a package, which there is not.
	f := &fake{}
	if _, stderr, rv := slx(t, f, "-r", r, "check", "-C", "conf", "--", "foo", "--config"); rv != 2 || len(f.calls) != 1 || f.calls[0] != x+"conf -- foo" || stderr != "slxbps: --config is not installed\n" {
		t.Errorf("after --: status %d, ran %q, %q", rv, f.calls, stderr)
	}
}

// "-c COMPONENT" of eopkg's commands is no cache directory: the upgrade
// was of every package. A word of another form, new or not, what is
// there, a path, and an option before the command are the cache.
func TestComponentIsNoCache(t *testing.T) {
	r := root(t, "foo-1.0_1")
	t.Chdir(t.TempDir())
	os.Mkdir("cache", 0o755)
	os.Mkdir("cache.d", 0o755)
	os.WriteFile("a.file", nil, 0o644)
	for _, line := range []string{"-y upgrade -c system.base", "-y install -c system.base", "check -c system.base", "check -c system.base foo",
		"-y remove -c system.base foo", "list-upgrades -c system.base", "list-installed -c system.base", "list-available -c desktop.kde.core", "info -c system.base foo"} {
		f := &fake{}
		out, stderr, rv := slx(t, f, append([]string{"-r", r, "-R", "/r"}, strings.Fields(line)...)...)
		if rv != exitUsage || out != "" || len(f.calls) != 0 || !strings.Contains(stderr, "-c is --component in eopkg: XBPS has no components") {
			t.Errorf("%s: status %d, ran %q, %q", line, rv, f.calls, stderr)
		}
	}
	for _, line := range []string{"list-upgrades -c cache", "list-upgrades -c cache.d", "list-upgrades -c a.file", "list-upgrades -c ./system.base",
		"-y install -c pkgcache foo", "-y upgrade -c newdir", "-y remove -c newdir foo", "check -c newdir", "list-upgrades -c New.Dir", "list-upgrades -c .new", "list-upgrades -c 2026.12",
		"list-upgrades -c ./new", "-c new list-upgrades", "list-upgrades --cachedir new", "search-file -c new /x", "info -- -c system.base"} {
		f := &fake{}
		if _, stderr, _ := slx(t, f, append([]string{"-r", r, "-R", "/r"}, strings.Fields(line)...)...); len(f.calls) == 0 {
			t.Errorf("%s: nothing was run: %q", line, stderr)
		}
	}
}

// "-R 5" of eopkg is how many tries.
func TestRetryAttemptsIsNoRepository(t *testing.T) {
	r := root(t, "foo-1.0_1")
	t.Chdir(t.TempDir())
	os.Mkdir("7", 0o755)
	f := &fake{}
	if _, stderr, rv := slx(t, f, "-r", r, "-R", "5", "-y", "upgrade"); rv != exitUsage || len(f.calls) != 0 || !strings.Contains(stderr, "here it is \"--retry 5\"") {
		t.Errorf("status %d, ran %q, %q", rv, f.calls, stderr)
	}
	// --retry is no advice for a command that refuses it.
	f = &fake{}
	if _, stderr, rv := slx(t, f, "-r", r, "-R", "5", "list-upgrades"); rv != exitUsage || len(f.calls) != 0 || strings.Contains(stderr, "--retry ") || !strings.Contains(stderr, "-R is --retry-attempts in eopkg; list-upgrades downloads no package") {
		t.Errorf("list-upgrades: status %d, ran %q, %q", rv, f.calls, stderr)
	}
	for _, repo := range []string{"7", "./5", "5a"} {
		f := &fake{}
		if _, stderr, rv := slx(t, f, "-r", r, "-R", repo, "list-upgrades"); rv != 0 || len(f.calls) != 1 {
			t.Errorf("-R %s: status %d, ran %q, %q", repo, rv, f.calls, stderr)
		}
	}
}
