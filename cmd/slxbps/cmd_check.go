package main

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// jsonConfFile is a configuration file that is not as its package
// has it: "changed", "missing", or "unreadable" when it could not be
// compared. New are the files XBPS left beside it, "<file>.new-
// <version>": what a later version of the package brought for a file
// that had been changed, to be merged by hand. A file that is as its
// package has it and still has such files beside it is listed too, as
// "unchanged".
type jsonConfFile struct {
	File    string   `json:"file"`
	Package string   `json:"package"`
	Pkgver  string   `json:"pkgver"`
	State   string   `json:"state"`
	New     []string `json:"new"`
}

// waitingNew lists the "<file>.new-<version>" files beside the
// configuration file at path, as paths of the root directory.
func waitingNew(path, file string) []string {
	out := []string{}
	ents, _ := os.ReadDir(filepath.Dir(path))
	prefix := filepath.Base(path) + ".new-"
	for _, de := range ents {
		if strings.HasPrefix(de.Name(), prefix) && de.Type().IsRegular() {
			out = append(out, file+strings.TrimPrefix(de.Name(), filepath.Base(path)))
		}
	}
	return out
}

// checkConfFiles is check --conf-files: the configuration files of
// the packages named, or of all, that differ from what the package
// brought. XBPS keeps such a file through upgrades; this lists them.
func checkConfFiles(e *env, names []string) int {
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	cur, _, err := e.snapshot()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	if len(names) == 0 {
		names = cur.Names()
	} else {
		for _, n := range names {
			if _, ok := cur[n]; !ok {
				e.errorf("check: %s is not installed", n)
				return int(syscall.ENOENT)
			}
		}
		names = append([]string{}, names...)
		sort.Strings(names)
	}
	list := []jsonConfFile{}
	for _, n := range names {
		filesd := h.PkgdbGetPkgFiles(n)
		if filesd == nil {
			continue
		}
		conf := filesd.GetArray("conf_files")
		for i := 0; i < conf.Len(); i++ {
			fd, _ := conf.Get(i).(*plist.Dict)
			if fd == nil {
				continue
			}
			file := fd.Str("file")
			state := ""
			path := filepath.Join(h.Rootdir, file)
			// What is not a regular file is not read: a link would
			// be followed, a pipe waited on.
			if fi, err := os.Lstat(path); err == nil && !fi.Mode().IsRegular() {
				state = "changed"
			} else {
				switch rv := xbps.FileSHA256Check(path, fd.Str("sha256")); rv {
				case 0:
					state = "unchanged"
				case syscall.ERANGE:
					state = "changed"
				case syscall.ENOENT:
					state = "missing"
				default:
					state = "unreadable"
				}
			}
			waiting := waitingNew(path, file)
			if state == "unchanged" && len(waiting) == 0 {
				continue
			}
			list = append(list, jsonConfFile{file, n, cur[n].Pkgver, state, waiting})
		}
	}
	if e.opts.has("json") {
		return e.jsonOut(list)
	}
	if len(list) == 0 {
		e.printf("Every configuration file is as its package has it.\n")
		return exitOK
	}
	rows := make([][]string, 0, len(list))
	for _, c := range list {
		waiting := "-"
		if len(c.New) > 0 {
			waiting = strings.Join(c.New, " ")
		}
		rows = append(rows, []string{c.File, c.Package, c.State, waiting})
	}
	e.table([]string{"FILE", "PACKAGE", "STATE", "TO MERGE"}, rows)
	return exitOK
}

// filesToMerge counts the configuration files that have a
// "<file>.new-<version>" beside them. Only the packages that say
// they have configuration files are looked into: the package
// database has that of each, from the package's properties, and the
// lists of files, which are large, are read for those alone.
func filesToMerge(h *xbps.Handle, names []string) int {
	n := 0
	for _, name := range names {
		if d := h.PkgdbGetPkg(name); d == nil || d.GetArray("conf_files").Len() == 0 {
			continue
		}
		filesd := h.PkgdbGetPkgFiles(name)
		if filesd == nil {
			continue
		}
		conf := filesd.GetArray("conf_files")
		for i := 0; i < conf.Len(); i++ {
			fd, _ := conf.Get(i).(*plist.Dict)
			if fd == nil {
				continue
			}
			if file := fd.Str("file"); len(waitingNew(filepath.Join(h.Rootdir, file), file)) > 0 {
				n++
			}
		}
	}
	return n
}
