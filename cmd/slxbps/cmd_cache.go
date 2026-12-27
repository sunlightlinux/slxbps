package main

import (
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/sys/unix"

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
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	if !e.opts.has("dry-run") {
		if rv := e.writable(h.Cachedir); rv != exitOK {
			return rv
		}
		// Before the record is read: an installation waited for
		// here has by then recorded what it kept.
		unlock, rv := e.lock(h.Rootdir)
		if rv != exitOK {
			return rv
		}
		defer unlock()
	}
	if e.opts.has("all") {
		rv := e.run("xbps-remove", e.toolArgs("xbps-remove", "-O"), nil)
		if krv := cleanKept(e, h, nil); rv == 0 {
			rv = krv
		}
		return rv
	}
	// Every version that a state of the record has. The present state
	// is one: the next operation records it, if no entry has it yet.
	cur, _, err := e.snapshot()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	st := history.Open(h.Rootdir)
	ids, err := st.IDs()
	if err != nil {
		e.errorf("history: %v", err)
		return exitFailure
	}
	recorded := map[string]bool{}
	// The builds recorded of a version, where they are known.
	builds := map[string]map[string]bool{}
	note := func(p history.Pkg) {
		recorded[p.Pkgver] = true
		if p.Build != "" {
			if builds[p.Pkgver] == nil {
				builds[p.Pkgver] = map[string]bool{}
			}
			builds[p.Pkgver][p.Build] = true
		}
	}
	for _, p := range cur {
		note(p)
	}
	for _, id := range ids {
		en, err := st.Load(id)
		if err != nil {
			// What it has is not known, and so not what to keep: an
			// entry of a newer slxbps, say. Removing on a guess would
			// take away what that one can go back with.
			e.errorf("operation %d of the history cannot be read (%v), so what it needs of the cache is not known", id, err)
			e.errorf("nothing was removed; \"delete-cache --all\" cleans without asking the history")
			return exitFailure
		}
		for _, p := range en.State {
			note(p)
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
		fi, err := os.Lstat(file)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		if d, _ := h.RpoolGetPkg(pkgver); d != nil && d.Str("pkgver") == pkgver {
			// One that a repository has, as that repository has it,
			// stays: installing it again needs no download. One that
			// is not what the repository has is of use to the history
			// alone, when it is a build that was recorded: going back
			// takes that file and not the repository's.
			digest, err := packageDigest(file)
			if err != nil {
				e.errorf("%s: %s", file, xbps.Strerror(xbps.Errno(err)))
				status = exitFailure
				continue
			}
			if hex.EncodeToString(digest[:]) == d.Str("filename-sha256") {
				continue
			}
			if b := buildOf(file); b != "" && builds[pkgver][b] {
				kept++
				continue
			}
		} else if recorded[pkgver] {
			kept++
			continue
		}
		removed++
		freed += fi.Size()
		if e.opts.has("dry-run") {
			e.sayf("%s would be removed\n", name)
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
			e.sayf("Removed %s\n", name)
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
	if rv := cleanKept(e, h, recorded); status == exitOK {
		status = rv
	}
	return status
}

// cleanKept removes the package files slxbps kept for going back
// (see keptPath) whose version is not among those recorded: all of
// them when there is no such list.
func cleanKept(e *env, h *xbps.Handle, recorded map[string]bool) int {
	dir := keptDir(h)
	if !e.opts.has("dry-run") {
		// With the lock no installation is under way, and a copy
		// under a temporary name is one that was left behind.
		unlock, rv := e.lock(h.Rootdir)
		if rv != exitOK {
			return rv
		}
		defer unlock()
		clearStaleCopies(dir)
	}
	ents, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return exitOK
		}
		e.errorf("%v", err)
		return exitFailure
	}
	// Somebody who cleans a cache of their own (-c DIR) and may not
	// write here has done what they can: these files are the
	// system's, and said to be left, not failed on one by one.
	notMine := false
	if err := mayWrite(dir); err == unix.EACCES || err == unix.EPERM {
		notMine = true
	}
	removed, left, status := 0, 0, exitOK
	var freed int64
	for _, de := range ents {
		pkgver, _, ok := keptName(de.Name())
		fi, err := de.Info()
		if !ok || err != nil || !fi.Mode().IsRegular() || recorded[pkgver] {
			continue
		}
		if notMine {
			left++
			continue
		}
		if !e.opts.has("dry-run") {
			if err := os.Remove(filepath.Join(dir, de.Name())); err != nil {
				e.errorf("%v", err)
				status = exitFailure
				continue
			}
		}
		removed++
		freed += fi.Size()
	}
	if removed > 0 {
		verb := "Removed"
		if e.opts.has("dry-run") {
			verb = "Would remove"
		}
		e.printf("%s %d package files kept for going back (%s).\n", verb, removed, size(freed))
	}
	if left > 0 {
		e.errorf("%d package files kept for going back are left in %s, which this user cannot write: as root, delete-cache removes them", left, dir)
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
