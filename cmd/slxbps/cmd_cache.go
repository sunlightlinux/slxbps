package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sunlightlinux/slxbps/internal/history"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

func init() {
	register(&command{
		dry:  true,
		name: "delete-cache", alias: "dc", group: "Maintenance",
		summary: "Remove downloaded packages that are no longer of use",
		long: "Removes from the cache the packages that no repository has any more,\n" +
			"except those of versions the history has: they are what \"history\n" +
			"--takeback\" goes back with, once the repositories have moved on. To let\n" +
			"go of them, shorten the record with \"history --keep N\", or give --all,\n" +
			"which removes every package that no repository has.",
		runs: "with --all: xbps-remove -O",
		flags: []flag{
			{"all", 'a', "", "Also remove the packages the history could go back with"},
		},
		run: runDeleteCache,
	})
}

// cachedName splits the name of a binary package of the cache,
// "pkgver.arch.xbps".
func cachedName(name string) (pkgver, arch string, ok bool) {
	if !strings.HasSuffix(name, ".xbps") {
		return "", "", false
	}
	base := strings.TrimSuffix(name, ".xbps")
	dot := strings.LastIndexByte(base, '.')
	if dot <= 0 {
		return "", "", false
	}
	pkgver, arch = base[:dot], base[dot+1:]
	if _, ok := xbps.PkgName(pkgver); !ok {
		return "", "", false
	}
	return pkgver, arch, true
}

func runDeleteCache(e *env, _ []string) int {
	if e.opts.has("all") {
		return e.run("xbps-remove", e.toolArgs("xbps-remove", "-O"), nil)
	}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	// Every version that a state of the record has.
	st := history.Open(h.Rootdir)
	ids, err := st.IDs()
	if err != nil {
		e.errorf("history: %v", err)
		return exitFailure
	}
	recorded := map[string]bool{}
	for _, id := range ids {
		en, err := st.Load(id)
		if err != nil {
			// What it had is not known, and so not what to keep; the
			// listing of the history says that it cannot be read.
			continue
		}
		for _, p := range en.State {
			recorded[p.Pkgver] = true
		}
	}
	ents, err := os.ReadDir(h.Cachedir)
	if err != nil && !os.IsNotExist(err) {
		e.errorf("%v", err)
		return exitFailure
	}
	var names []string
	for _, de := range ents {
		names = append(names, de.Name())
	}
	sort.Strings(names)
	removed, kept, status := 0, 0, exitOK
	var freed int64
	for _, name := range names {
		pkgver, arch, ok := cachedName(name)
		// As xbps-remove -O: packages of this architecture only.
		if !ok || (arch != h.Arch() && arch != "noarch") {
			continue
		}
		file := filepath.Join(h.Cachedir, name)
		// One that a repository has, as that repository has it, stays:
		// installing it again needs no download.
		if d, _ := h.RpoolGetPkg(pkgver); d != nil && d.Str("pkgver") == pkgver &&
			xbps.FileSHA256Check(file, d.Str("filename-sha256")) == 0 {
			continue
		}
		if recorded[pkgver] {
			kept++
			continue
		}
		fi, err := os.Lstat(file)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		removed++
		freed += fi.Size()
		if e.opts.has("dry-run") {
			e.printf("%s would be removed\n", name)
			continue
		}
		if err := os.Remove(file); err != nil {
			e.errorf("%v", err)
			status = exitFailure
			removed--
			freed -= fi.Size()
			continue
		}
		for _, sig := range []string{file + ".sig", file + ".sig2"} {
			os.Remove(sig)
		}
		if e.opts.has("verbose") {
			e.printf("Removed %s\n", name)
		}
	}
	verb := "Removed"
	if e.opts.has("dry-run") {
		verb = "Would remove"
	}
	e.printf("%s %d packages from the cache (%s).\n", verb, removed, size(freed))
	if kept > 0 {
		e.printf("Kept %d that no repository has any more and the history can go back with;\n"+
			"\"slxbps history --keep N\" shortens the record, --all removes them all the same.\n", kept)
	}
	return status
}

// size writes a number of bytes for people.
func size(n int64) string {
	units := []string{"B", "KB", "MB", "GB", "TB"}
	f, u := float64(n), 0
	for f >= 1024 && u < len(units)-1 {
		f /= 1024
		u++
	}
	if u == 0 {
		return fmt.Sprintf("%d B", n)
	}
	return fmt.Sprintf("%.1f %s", f, units[u])
}
