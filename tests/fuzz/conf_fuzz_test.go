package fuzz

import (
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sunlightlinux/slxbps/internal/repoconf"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// FuzzConfRepositories: whatever configuration files hold, reading
// them ends, and the repositories the slxbps command sees as enabled
// are those the library takes.
func FuzzConfRepositories(f *testing.F) {
	f.Add("repository=https://a/b\nrepo = https://c\n", "repository=https://d\nvirtualpkg=a:b\n")
	f.Add("r=/x\nre\t=\t/y  \nrepository=/x\nbestmatching=true\n", "#repository=/z\nignorepkg=a\nnoextract=!\n")
	f.Add("repository=https://a\x00b\nvirtualpkg=:\nvirtualpkg=a-1_1:\n\n=\n = x\n", "repository=https://a\r\n")
	f.Fuzz(func(t *testing.T, conf, sys string) {
		// preserve= and include= look through the file system.
		for _, s := range []string{conf, sys} {
			for _, line := range strings.Split(s, "\n") {
				l := strings.TrimLeft(line, " \t")
				if strings.HasPrefix(l, "p") || strings.HasPrefix(l, "inc") {
					return
				}
			}
		}
		xbps.Stderr = io.Discard
		dir := t.TempDir()
		c := repoconf.Conf{Confdir: filepath.Join(dir, "etc"), Sysconfdir: filepath.Join(dir, "sys")}
		os.MkdirAll(c.Confdir, 0o755)
		os.MkdirAll(c.Sysconfdir, 0o755)
		os.WriteFile(filepath.Join(c.Confdir, "50-mine.conf"), []byte(conf), 0o644)
		os.WriteFile(filepath.Join(c.Sysconfdir, "00-main.conf"), []byte(sys), 0o644)
		h := &xbps.Handle{Rootdir: dir, Confdir: c.Confdir, Sysconfdir: c.Sysconfdir, NativeArch: "x86_64"}
		if rv := h.Init(); rv != 0 {
			return
		}
		repos, err := c.List()
		if err != nil {
			return
		}
		var want, got []string
		add := func(l []string, url string) []string {
			// A relative path is made absolute where it exists.
			if !xbps.IsRemote(url) && url != "" && !strings.HasPrefix(url, "/") {
				if abs, err := filepath.Abs(url); err == nil {
					if p, err := filepath.EvalSymlinks(abs); err == nil {
						url = p
					}
				}
			}
			if !slices.Contains(l, url) {
				l = append(l, url)
			}
			return l
		}
		for _, u := range h.Repositories {
			// "repository=" is taken, as upstream takes it, and
			// is nothing the command could name.
			if u != "" {
				want = add(want, u)
			}
		}
		for _, r := range repos {
			if !r.Disabled {
				got = add(got, r.URL)
			}
		}
		slices.Sort(want)
		slices.Sort(got)
		if !slices.Equal(want, got) {
			t.Fatalf("the library takes %q, the command sees %q", want, got)
		}
	})
}
