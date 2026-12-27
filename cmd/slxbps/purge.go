package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// purgeFlag is the option of the commands that remove packages to
// leave nothing of them: eopkg's --purge.
var purgeFlag = flag{"purge", 0, "", "Remove the files changed since installation too (-f), and the new configuration files XBPS left beside them"}

// purgeTargets says what --purge removes besides what xbps-remove
// does without -f, for the packages a dry run of the tool says go
// (gone, their pkgvers). changed are the files and configuration files of theirs
// changed since they were installed, which the tool removes with -f
// (so does it links pointed elsewhere, which are not listed).
// leftover are, by package, the files "<file>.new-<version>" XBPS
// left beside a configuration file at an upgrade, which belong to
// no package and which nothing removes: only those whose version is
// one the package could have had, no newer than the installed one,
// so that a file of the administrator's ("pg.conf.new-mine") stays.
// Paths are as the system has them, under the root directory.
func purgeTargets(e *env, gone []string) (changed []string, leftover map[string][]string) {
	leftover = map[string][]string{}
	h, err := e.handle()
	if err != nil {
		return nil, leftover
	}
	for _, pkgver := range gone {
		name, _ := xbps.PkgName(pkgver)
		version, _ := xbps.PkgVersion(pkgver)
		filesd := h.PkgdbGetPkgFiles(name)
		if filesd == nil {
			continue
		}
		for _, key := range []string{"files", "conf_files"} {
			for fd := range listedFiles(filesd, key) {
				file := fd.Str("file")
				// A path of the package database is absolute and
				// has no "..": one that climbs out of the root
				// directory is no file of the package.
				if !strings.HasPrefix(file, "/") || filepath.Clean(file) != file {
					continue
				}
				path := filepath.Join(h.Rootdir, file)
				if fi, err := os.Lstat(path); err == nil && fi.Mode().IsRegular() &&
					xbps.FileSHA256Check(path, fd.Str("sha256")) == syscall.ERANGE {
					changed = append(changed, path)
				}
				if key != "conf_files" {
					continue
				}
				for _, n := range waitingNew(path, file) {
					v := n[strings.LastIndex(n, ".new-")+len(".new-"):]
					if pv, ok := xbps.PkgVersion(name + "-" + v); !ok || pv != v || strings.ContainsAny(v, "/-") || xbps.Cmpver(v, version) > 0 {
						continue
					}
					leftover[name] = append(leftover[name], filepath.Join(h.Rootdir, n))
				}
			}
		}
	}
	sort.Strings(changed)
	for _, l := range leftover {
		sort.Strings(l)
	}
	return changed, leftover
}

// purgeLeftover removes the files purgeTargets found beside the
// configuration files of the packages that are gone (the tool exits
// 0 also when it was told not to go on), those that are still
// regular files. It fails when one could not be removed.
func purgeLeftover(e *env, leftover map[string][]string) int {
	cur, _, err := e.snapshot()
	if err != nil {
		e.errorf("--purge: %v", err)
		return exitFailure
	}
	names := make([]string, 0, len(leftover))
	for name := range leftover {
		names = append(names, name)
	}
	sort.Strings(names)
	n, rv := 0, exitOK
	for _, name := range names {
		if _, ok := cur[name]; ok {
			continue
		}
		for _, f := range leftover[name] {
			if fi, err := os.Lstat(f); err != nil || !fi.Mode().IsRegular() || !inRoot(e, f) {
				continue
			}
			if err := os.Remove(f); err != nil {
				e.errorf("--purge: %v", err)
				rv = exitFailure
				continue
			}
			n++
		}
	}
	if n > 0 {
		e.printf("Removed %s left beside configuration files.\n", plural(n, "file"))
	}
	return rv
}

// inRoot says whether path, its directories' links resolved, is under
// the root directory of this command: a directory of the root that is
// a link out of it does not take a removal elsewhere.
func inRoot(e *env, path string) bool {
	h, err := e.handle()
	if err != nil {
		return false
	}
	root, err := filepath.EvalSymlinks(h.Rootdir)
	if err != nil {
		return false
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return false
	}
	return root == "/" || dir == root || strings.HasPrefix(dir, root+"/")
}
