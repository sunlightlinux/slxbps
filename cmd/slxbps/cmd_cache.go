package main

import (
	"encoding/hex"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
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
			"which removes every package that no repository has.\n" +
			"\n" +
			"What a repository has stays, installed or not: installing it again needs\n" +
			"no download. With --uninstalled that goes too, when that version is not\n" +
			"the one installed and the history has none of it.\n" +
			"\n" +
			"With --keep-newest N the newest N versions there are of each package stay,\n" +
			"in the cache or among the package files kept for going back. They are\n" +
			"counted before anything else is asked: one that would have stayed anyway\n" +
			"is one of the N. With foo 1, 2 and 3 in the cache, and foo 3 what the\n" +
			"repository has, --keep-newest 1 removes 1 and 2, and --keep-newest 2\n" +
			"removes 1.\n" +
			"\n" +
			"The repositories are those of the system and those given with\n" +
			"--repository. When one of them has no index here, what it has is not\n" +
			"known, and nothing is removed from a cache that has packages.",
		runs: "with --all: xbps-remove -O, or -OO with --uninstalled too; not with --keep-newest, nor with --repository, which that tool has not",
		flags: []flag{
			{"all", 'a', "", "Also remove the packages the history could go back with"},
			{"uninstalled", 'U', "", "Also remove the packages a repository has that are not installed at that version"},
			{"keep-newest", 0, "N", "Keep the newest N versions of each package, those that stay anyway counted"},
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
	spare := 0
	if e.opts.has("keep-newest") {
		n, err := strconv.ParseUint(e.opts.last("keep-newest", ""), 10, 31)
		if err != nil || n == 0 {
			e.errorf("delete-cache: --keep-newest is a number of versions, 1 or more, not %q", e.opts.last("keep-newest", ""))
			return exitUsage
		}
		spare = int(n)
	}
	all, uninstalled := e.opts.has("all"), e.opts.has("uninstalled")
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
	ents, err := os.ReadDir(h.Cachedir)
	if err != nil && !os.IsNotExist(err) {
		e.errorf("%v", err)
		return exitFailure
	}
	var names []string
	for _, de := range ents {
		if _, _, ok := cachedName(de.Name()); ok {
			names = append(names, de.Name())
		}
	}
	sort.Strings(names)
	// xbps-remove knows the repositories of xbps.d alone, by the indexes
	// on the disk: it has no option for another repository, and none for
	// --memory-sync, and would remove from the cache all that is only
	// there.
	byTool := all && spare == 0 && !e.opts.has("repository") && !e.opts.has("memory-sync")
	// Every index has to be there before anything goes: RpoolForeach
	// drops from the list a repository whose index it cannot open, and
	// all it has would be of no repository, the whole cache maybe. Of
	// the tools only -O asks the repositories, -OO does not. Where there
	// is no package, as in a new root, nothing can go for that.
	if len(names) > 0 && (!byTool || !uninstalled) {
		uris := slices.Clone(h.Repositories)
		h.RpoolForeach(func(*xbps.Repo, *bool) int { return 0 })
		if !e.indexed(h, uris) {
			e.errorf("nothing was removed: what a repository has stays in the cache")
			return exitFailure
		}
	}
	if byTool {
		// xbps-remove 0.60.7 takes a package database that cannot be
		// read for an empty one, and with -OO removes all there is.
		if _, err := e.database(); err != nil {
			e.errorf("%v", err)
			return exitFailure
		}
	}
	if byTool && len(names) == 0 {
		// The tool fails, and does not say why, without the directory.
		e.printf("No packages are in the cache.\n")
		return cleanKept(e, h, nil)
	}
	if byTool {
		args := []string{"-O"}
		if uninstalled {
			args = append(args, "-O")
		}
		rv := e.run("xbps-remove", e.toolArgs("xbps-remove", args...), nil)
		if stopped() != nil {
			return rv
		}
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
	if all {
		// The history is not asked.
		clear(recorded)
		clear(builds)
		ids = nil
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
	spared := map[string]bool{}
	if spare > 0 {
		spared = newestVersions(h, names, spare)
	}
	removed, kept, sparedNow, status := 0, 0, 0, exitOK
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
		if all && uninstalled {
			// As xbps-remove -OO: the file of the package that is
			// installed stays, whether a repository has it or not.
			if d := h.PkgdbGetPkg(pkgver); d != nil && d.Str("pkgver") == pkgver {
				digest, err := packageDigest(file)
				if err != nil {
					e.errorf("%s: %s", file, xbps.Strerror(xbps.Errno(err)))
					status = exitFailure
					continue
				}
				if hex.EncodeToString(digest[:]) == d.Str("filename-sha256") {
					continue
				}
			}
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
				if n, _ := xbps.PkgName(pkgver); !uninstalled || cur[n].Pkgver == pkgver {
					continue
				}
				if recorded[pkgver] {
					kept++
					continue
				}
			} else if b := buildOf(file); b != "" && builds[pkgver][b] {
				kept++
				continue
			}
		} else if recorded[pkgver] {
			kept++
			continue
		}
		if spared[pkgver] {
			sparedNow++
			continue
		}
		removed++
		freed += fi.Size()
		if e.opts.has("dry-run") {
			e.sayf("%s would be removed\n", name)
			for _, sig := range []string{name + ".sig", name + ".sig2"} {
				if _, err := os.Lstat(filepath.Join(h.Cachedir, sig)); err == nil {
					e.sayf("%s would be removed\n", sig)
				}
			}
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
	if len(names) == 0 {
		e.printf("No packages are in the cache.\n")
	} else {
		e.printf("%s %d packages from the cache (%s).\n", verb, removed, size(freed))
	}
	if kept > 0 {
		what := "that no repository has any more and the history can go back with"
		if uninstalled {
			what = "that the history can go back with"
		}
		e.printf("Kept %d %s;\n"+
			"\"slxbps history --keep N\" shortens the record, --all removes them all the same.\n", kept, what)
	}
	if sparedNow > 0 {
		e.printf("Kept %d of the newest versions, as --keep-newest says.\n", sparedNow)
	}
	keep := maps.Clone(recorded)
	maps.Copy(keep, spared)
	if rv := cleanKept(e, h, keep); status == exitOK {
		status = rv
	}
	return status
}

// newestVersions are the pkgvers of the newest n versions of each package
// that has a file in the cache or among those kept for going back, as
// xbps compares versions. Files of other architectures do not count.
func newestVersions(h *xbps.Handle, names []string, n int) map[string]bool {
	versions := map[string][]string{} // by package
	note := func(pkgver, arch string, ok bool) {
		if !ok || (arch != h.Arch() && arch != "noarch") {
			return
		}
		pkg, _ := xbps.PkgName(pkgver)
		if !slices.Contains(versions[pkg], pkgver) {
			versions[pkg] = append(versions[pkg], pkgver)
		}
	}
	for _, name := range names {
		note(cachedName(name))
	}
	// One that cannot be read is said by cleanKept.
	ents, _ := os.ReadDir(keptDir(h))
	for _, de := range ents {
		note(keptName(de.Name()))
	}
	newest := map[string]bool{}
	for _, list := range versions {
		slices.SortFunc(list, func(a, b string) int { return xbps.Cmpver(b, a) })
		for _, pkgver := range list[:min(n, len(list))] {
			newest[pkgver] = true
		}
	}
	return newest
}

// cleanKept removes the package files slxbps kept for going back
// (see keptPath) whose version is not among those of keep: all of them
// when there is no such list.
func cleanKept(e *env, h *xbps.Handle, keep map[string]bool) int {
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
		if !ok || err != nil || !fi.Mode().IsRegular() || keep[pkgver] {
			continue
		}
		if notMine {
			left++
			continue
		}
		if e.opts.has("dry-run") {
			e.sayf("%s would be removed\n", filepath.Join(dir, de.Name()))
		} else {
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
