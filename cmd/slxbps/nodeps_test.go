package main

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// fetch --no-deps shows the tool the configuration of the system with
// the dependencies of the packages named as packages to ignore, and
// leaves nothing of it.
func TestFetchNoDeps(t *testing.T) {
	fixtureDepends = map[string][]string{"a-1.0_1": {"lib>=2", "vi-1.0_1", "virtual<3"}, "b-1.0_1": {"lib>=1", "odd\nrepository=/evil>=1"}}
	defer func() { fixtureDepends = nil }()
	repo := filepath.Join(t.TempDir(), "repo")
	os.Mkdir(repo, 0o755)
	writeRepo(t, repo, "a-1.0_1", "b-1.0_1", "lib-2_1")
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	r := root(t, "lib-2_1")
	conf := filepath.Join(r, "etc/xbps.d")
	os.MkdirAll(conf, 0o755)
	os.WriteFile(filepath.Join(conf, "r.conf"), []byte("repository="+repo+"\n"), 0o644)
	os.WriteFile(filepath.Join(conf, "included"), []byte("syslog=false\n"), 0o644)
	for _, c := range []struct{ pkgs, ignored string }{
		{"a", "ignorepkg=lib\nignorepkg=vi\nignorepkg=virtual\n"},
		{"a>=1 b", "ignorepkg=lib\nignorepkg=vi\nignorepkg=virtual\n"},
		{"lib", ""},
		{"nothere", ""},
	} {
		var dirs []string
		e := &env{stdin: strings.NewReader(""), stdout: io.Discard, stderr: io.Discard}
		e.run = func(tool string, args []string, w io.Writer) int {
			i := slices.Index(args, "-C")
			if i < 0 {
				dirs = append(dirs, "")
				return 0
			}
			dirs = append(dirs, args[i+1])
			for name, want := range map[string]string{"r.conf": "repository=" + repo + "\n", "included": "syslog=false\n", noDepsConf: c.ignored} {
				if got, err := os.ReadFile(filepath.Join(args[i+1], name)); err != nil || string(got) != want {
					t.Errorf("fetch %s: %s: %v, %q, want %q", c.pkgs, name, err, got, want)
				}
			}
			return 0
		}
		rv := dispatch(e, append([]string{"-r", r, "fetch", "--no-deps", "-o", t.TempDir()}, strings.Fields(c.pkgs)...))
		if rv != 0 || len(dirs) == 0 || (dirs[0] == "") != (c.ignored == "") {
			t.Errorf("fetch %s: status %d, with the configurations %q", c.pkgs, rv, dirs)
		}
		if left, _ := os.ReadDir(tmp); len(left) != 0 {
			t.Errorf("fetch %s: %s is left", c.pkgs, left[0].Name())
		}
	}
}

// A configuration that has a file of the name of the one that is added
// keeps it as it is, and the tool reads both.
func TestFetchNoDepsKeepsTheConfiguration(t *testing.T) {
	fixtureDepends = map[string][]string{"a-1.0_1": {"lib>=2"}}
	defer func() { fixtureDepends = nil }()
	repo := filepath.Join(t.TempDir(), "repo")
	os.Mkdir(repo, 0o755)
	writeRepo(t, repo, "a-1.0_1", "lib-2_1")
	r := root(t, "lib-2_1")
	conf := filepath.Join(r, "etc/xbps.d")
	os.MkdirAll(conf, 0o755)
	const mine = "# mine\nignorepkg=other\n"
	theirs := map[string]string{"r.conf": "repository=" + repo + "\n", noDepsConf: mine, "z" + noDepsConf: "# and this\n"}
	for name, text := range theirs {
		os.WriteFile(filepath.Join(conf, name), []byte(text), 0o644)
	}
	for _, opts := range [][]string{{"-r", r}, {"-r", r, "-C", conf}} {
		ran := false
		e := &env{stdin: strings.NewReader(""), stdout: io.Discard, stderr: io.Discard}
		e.run = func(tool string, args []string, w io.Writer) int {
			ran = true
			files, _ := filepath.Glob(filepath.Join(args[slices.Index(args, "-C")+1], "*.conf"))
			var all strings.Builder
			for _, f := range files {
				text, _ := os.ReadFile(f)
				all.Write(text)
			}
			for _, want := range []string{mine, "# and this\n", "ignorepkg=lib\n"} {
				if !strings.Contains(all.String(), want) {
					t.Errorf("%q: the tool does not read %q in %q", opts, want, all.String())
				}
			}
			return 0
		}
		if rv := dispatch(e, append(opts, "fetch", "--no-deps", "-o", t.TempDir(), "a")); rv != 0 || !ran {
			t.Errorf("%q: status %d, run %v", opts, rv, ran)
		}
		for name, want := range theirs {
			if got, err := os.ReadFile(filepath.Join(conf, name)); err != nil || string(got) != want {
				t.Errorf("%q: %s of the configuration is %q now, %v", opts, name, got, err)
			}
		}
	}
}
