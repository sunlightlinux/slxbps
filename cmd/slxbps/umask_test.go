package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// What slxbps writes under the root directory has the mode it is to have,
// whatever the umask is: under 002 nothing is the group's to change, and
// under 077 what a user may read stays readable, but for the directories,
// which are made as mkdir makes them. The other tests run with 022 (see
// TestMain) and would not see a mode that the umask gives.
func TestModesUnderAnyUmask(t *testing.T) {
	const pw = "https://u:secret@example.org/x"
	// The first that matches counts.
	files := []struct {
		path string
		mode os.FileMode
	}{
		{`^var/db/slxbps/lock$`, 0o600},
		{`^var/db/slxbps/history/[^/.][^/]*$`, 0o644},
		{`^var/db/slxbps/(repo-index|repo-news|held-for-upgrade)$`, 0o644},
		{`^var/db/slxbps/files/p-1\.0_1\.noarch\.xbps$`, 0o600}, // of repack
		{`^var/db/slxbps/files/open-1\.0_1\.noarch\.xbps$`, 0o644},
		{`^var/db/slxbps/files/secret-1\.0_1\.noarch\.xbps$`, 0o600}, // as the file was
		{`^etc/xbps\.d/[^/]*secret\.conf$`, 0o600},                   // has a password
		{`^etc/xbps\.d/[^/]*group\.conf$`, 0o640},                    // had that mode
		{`^etc/xbps\.d/[^/]*\.conf$`, 0o644},
	}
	const must = "lock history/ repo-index repo-news held-for-upgrade " +
		"files/p- files/open- files/secret- secret.conf group.conf plain.conf"
	for _, mask := range []int{0o002, 0o077} {
		t.Run(fmt.Sprintf("%03o", mask), func(t *testing.T) {
			t.Setenv("XBPS_ARCH", "x86_64")
			r := installedPkg(t, nil)
			dir, repo := t.TempDir(), t.TempDir()
			opened := binpkg(t, filepath.Join(dir, "open.xbps"), "open-1.0_1", "noarch")
			secret := binpkg(t, filepath.Join(dir, "secret.xbps"), "secret-1.0_1", "noarch")
			os.Chmod(opened, 0o644)
			os.Chmod(secret, 0o600)
			group := filepath.Join(r, "etc/xbps.d/50-repository-group.conf")
			os.MkdirAll(filepath.Dir(group), 0o755)
			os.WriteFile(group, []byte("repository=https://example.org/g\n"), 0o640)
			writeRepo(t, repo, "p-1.0_1")

			seen := map[string]bool{}
			there := map[string]bool{}
			look := func(when string) {
				for _, top := range []string{"var/db/slxbps", "etc/xbps.d"} {
					filepath.Walk(filepath.Join(r, top), func(path string, fi os.FileInfo, err error) error {
						if err != nil || fi.Mode()&os.ModeSymlink != 0 {
							return nil
						}
						name, _ := filepath.Rel(r, path)
						if there[name] {
							return nil
						}
						mode := fi.Mode().Perm()
						if fi.IsDir() {
							// What a run makes for itself is MkdirTemp's.
							if want := os.FileMode(0o755 &^ mask); mode != want && !(mode == 0o700 && filepath.Dir(name) == statePath) {
								t.Errorf("%s: the directory %s has mode %o, want %o", when, name, mode, want)
							}
							return nil
						}
						for _, f := range files {
							if regexp.MustCompile(f.path).MatchString(name) {
								if mode != f.mode {
									t.Errorf("%s: %s has mode %o, want %o", when, name, mode, f.mode)
								}
								seen[name] = true
								return nil
							}
						}
						// Of a run, and gone with it.
						if mode&0o022 != 0 {
							t.Errorf("%s: others may write %s, mode %o", when, name, mode)
						}
						return nil
					})
				}
			}
			there["etc/xbps.d"] = true // the test's

			defer syscall.Umask(syscall.Umask(mask))
			run := func(args ...string) {
				t.Helper()
				line := strings.Join(args, " ")
				var errb strings.Builder
				e := &env{stdin: strings.NewReader(""), stdout: io.Discard, stderr: &errb, run: func(tool string, a []string, out io.Writer) int {
					look(line + ", while " + tool + " runs")
					if tool == "xbps-install" {
						// The two files count as installed.
						db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
						raw, _ := os.ReadFile(db)
						d, err := plist.InternalizeDict(raw)
						if err != nil {
							t.Fatal(err)
						}
						for name, file := range map[string]string{"open": opened, "secret": secret} {
							if strings.Contains(strings.Join(a, " "), name+"-1.0_1") {
								data, _ := os.ReadFile(file)
								p := plist.NewDict()
								p.SetString("pkgver", name+"-1.0_1")
								p.SetString("architecture", "noarch")
								p.SetString("state", "installed")
								p.SetString("filename-sha256", sum(data))
								d.Set(name, p)
							}
						}
						os.WriteFile(db, plist.Externalize(d), 0o644)
					}
					return 0
				}}
				if rv := dispatch(e, append([]string{"-r", r, "-y"}, args...)); rv != 0 {
					t.Errorf("%s: status %d: %s", line, rv, errb.String())
				}
				look("after " + line)
			}
			run("history", "--snapshot")
			run("repack", "p")
			run("install", opened, secret)
			run("-R", repo, "list-newest")
			writeRepo(t, repo, "p-1.0_1", "q-1.0_1")
			os.Chtimes(filepath.Join(repo, "x86_64-repodata"), time.Time{}, time.Now().Add(time.Hour))
			run("-R", repo, "list-newest")
			run("-R", repo, "upgrade", "--exclude", "open")
			run("add-repo", "plain", "https://example.org/x")
			run("add-repo", "secret", pw)
			run("disable-repo", "group")

			for _, w := range strings.Fields(must) {
				found := false
				for name := range seen {
					found = found || strings.Contains(name, w)
				}
				if !found {
					t.Errorf("no file %s was written: %v", w, seen)
				}
			}
		})
	}
}
