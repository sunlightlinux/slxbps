package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// A remote repository that was never synced, or an index that cannot be
// read, is not a repository that has nothing: -O removes nothing then.
func TestCleanCachedirIndexNotKnown(t *testing.T) {
	bad := t.TempDir()
	if err := os.WriteFile(filepath.Join(bad, "x86_64-repodata"), []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}
	cleanCases(t, []cleanCase{
		{"never synced", "repository=http://127.0.0.1:9/r\n", false, -1, true},
		{"damaged", "repository=" + bad + "\n", false, -1, true},
		{"after an empty one", "repository=/no/such/directory\nrepository=http://127.0.0.1:9/r\n", false, -1, true},
	})
}

// A local repository without its directory or index is an empty one, and
// -OO asks the package database alone.
func TestCleanCachedirLocalWithoutIndex(t *testing.T) {
	cleanCases(t, []cleanCase{
		{"no such directory", "repository=/no/such/directory\n", false, 0, false},
		{"no index", "repository=" + t.TempDir() + "\n", false, 0, false},
		{"-OO", "repository=http://127.0.0.1:9/r\n", true, 0, false},
		{"no repository", "", false, 0, false},
	})
}

type cleanCase struct {
	name, conf  string
	uninstalled bool
	rv          int
	stays       bool
}

func cleanCases(t *testing.T, cases []cleanCase) {
	t.Helper()
	t.Setenv("XBPS_ARCH", "x86_64")
	t.Chdir(t.TempDir()) // cleanCachedir changes it
	for _, c := range cases {
		root := t.TempDir()
		conf, cache := filepath.Join(root, "etc/xbps.d"), filepath.Join(root, "cache")
		for _, d := range []string{conf, cache} {
			if err := os.MkdirAll(d, 0o755); err != nil {
				t.Fatal(err)
			}
		}
		pkg := filepath.Join(cache, "a-1.0_1.noarch.xbps")
		for f, s := range map[string]string{filepath.Join(conf, "a.conf"): c.conf, pkg: "a"} {
			if err := os.WriteFile(f, []byte(s), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		h := xbps.Handle{Rootdir: root, Cachedir: cache}
		if e := h.Init(); e != 0 {
			t.Fatal(e)
		}
		rv := cleanCachedir(&h, c.uninstalled, false)
		h.End()
		if _, err := os.Stat(pkg); rv != c.rv || (err == nil) != c.stays {
			t.Errorf("%s: %d, want %d; the package: %v, stays %v", c.name, rv, c.rv, err, c.stays)
		}
	}
}
