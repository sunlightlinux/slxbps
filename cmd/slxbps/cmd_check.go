package main

import (
	"os"
	"path/filepath"
	"sort"
	"syscall"

	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// jsonConfFile is a configuration file that is not as its package
// has it: "changed", "missing", or "unreadable" when it could not be
// compared.
type jsonConfFile struct {
	File    string `json:"file"`
	Package string `json:"package"`
	Pkgver  string `json:"pkgver"`
	State   string `json:"state"`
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
				list = append(list, jsonConfFile{file, n, cur[n].Pkgver, "changed"})
				continue
			}
			switch rv := xbps.FileSHA256Check(path, fd.Str("sha256")); rv {
			case 0:
				continue
			case syscall.ERANGE:
				state = "changed"
			case syscall.ENOENT:
				state = "missing"
			default:
				state = "unreadable"
			}
			list = append(list, jsonConfFile{file, n, cur[n].Pkgver, state})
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
		rows = append(rows, []string{c.File, c.Package, c.State})
	}
	e.table([]string{"FILE", "PACKAGE", "STATE"}, rows)
	return exitOK
}
