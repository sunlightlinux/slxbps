package xbps

import (
	"os"
	"sort"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// What a transaction does to files: which package brings each path,
// which one had it, and from the two which paths have to be removed and
// by whom. Ported from lib/transaction_files.c.

type fileType uint8

const (
	typeLink fileType = iota + 1
	typeDir
	typeFile
	typeConffile
)

func (t fileType) String() string {
	switch t {
	case typeLink:
		return "symlink"
	case typeDir:
		return "directory"
	case typeFile:
		return "file"
	case typeConffile:
		return "configuration file"
	}
	return "(null)"
}

// fileSide is one side of a path: the package that had it (old) or the
// one that brings it (new).
type fileSide struct {
	pkgname, pkgver string
	sha256          string
	hasSHA256       bool
	target          string
	typ             fileType
	// index is the place of the package in the transaction: it
	// decides which package removes the path.
	index     int
	preserve  bool
	removepkg bool
}

type fileItem struct {
	file     string // relative to the root directory: "./usr/bin/x"
	old, new fileSide
	deleted  bool
}

// transFiles is the state upstream keeps in file-scope variables.
type transFiles struct {
	tab   map[string]*fileItem
	items []*fileItem
}

// canDeleteDirectory is can_delete_directory(): everything in dir is
// removed by the transaction. items[:max] are the paths longer than
// dir.
func (tf *transFiles) canDeleteDirectory(dir string, max int) bool {
	ents, err := os.ReadDir(dir)
	if err != nil {
		if errno(err) == syscall.ENOENT {
			return true
		}
		Dbgf("[files] can_delete_directory: %s: %s\n", dir, Strerror(errno(err)))
		return false
	}
	rmcount := 0
	for _, item := range tf.items[:max] {
		if strings.HasPrefix(item.file, dir+"/") {
			if !item.deleted {
				return false
			}
			rmcount++
		}
	}
	if len(ents) <= rmcount {
		Dbgf("[files] only removed %d out of %d files: %s\n", rmcount, len(ents), dir)
	}
	return len(ents) <= rmcount
}

// baseSymlinks are symlinks of the root directory on Void: never
// removed.
var baseSymlinks = map[string]bool{
	"/bin": true, "/sbin": true, "/usr/sbin": true, "/lib": true, "/lib32": true,
	"/lib64": true, "/usr/lib32": true, "/usr/lib64": true, "/var/run": true,
}

// collectObsoletes is collect_obsoletes(): fill "obsolete_files" of the
// transaction, per package the paths it removes, longest first. The
// current directory is the root directory.
func (h *Handle) collectObsoletes(tf *transFiles) int {
	obsd := h.transd.GetDict("obsolete_files")
	if obsd == nil {
		return int(syscall.ENOENT)
	}
	// As upstream's rv: what the last hash check said when that was
	// neither a match, a missing file nor another hash. The file is
	// listed like one that matched, and the error is returned at the
	// end, so that nothing is removed.
	var rv syscall.Errno
	for i, item := range tf.items {
		if h.PreservedFiles != nil && MatchStringInArray(h.PreservedFiles, item.file[1:]) {
			Dbgf("[obsoletes] %s: file exists on disk and must be preserved: %s\n", cNull(item.old.pkgver), item.file)
			continue
		}
		switch {
		case item.new.typ == 0:
			// Removed and brought by no package.
			if item.old.preserve {
				Dbgf("[files] %s: skipping `preserve` %s: %s\n", item.old.pkgver, item.old.typ, item.file)
				continue
			}
		case item.new.typ == typeConffile, item.old.typ == 0:
			continue
		case item.old.typ == typeDir && item.new.typ != typeDir:
			// A directory becomes a file or a symlink: it has to go.
			Dbgf("[files] %s: directory changed to %s: %s\n", item.new.pkgver, item.new.typ, item.file)
			if !tf.canDeleteDirectory(item.file, i) {
				h.setCbState(CbStateFilesFail, int(syscall.ENOTEMPTY), item.old.pkgver,
					"%s: directory `%s' can not be deleted.", item.old.pkgver, item.file)
				return int(syscall.ENOTEMPTY)
			}
		case item.new.typ != item.old.typ:
			// The type changes: removed before the new one is
			// unpacked.
		default:
			continue
		}
		if baseSymlinks[item.file[1:]] {
			continue
		}
		// The path is the one the files list of the root directory
		// gives, reached through the directories of that root: what
		// it names outside the root directory, by ".." or through a
		// symlink that leads out, is not this package's. Upstream
		// removes it; see doc/divergences.md.
		if !h.underRoot(item.file[1:], false) {
			Dbgf("[obsoletes] %s: outside the root directory, not removed: %s\n", cNull(item.old.pkgname), item.file[1:])
			// Like a file that is gone: it does not keep a
			// directory of the root from being removed.
			item.deleted = true
			continue
		}
		// Files that are gone are skipped, modified ones are kept.
		if item.old.hasSHA256 {
			switch rv = FileSHA256Check(item.file, item.old.sha256); rv {
			case 0:
			case syscall.ENOENT:
				rv = 0
				item.deleted = true
				continue
			case syscall.ERANGE:
				rv = 0
				if item.old.removepkg && item.new.pkgname == "" && h.Flags&FlagForceRemoveFiles != 0 {
					Dbgf("[obsoletes] %s: SHA256 mismatch, force remove %s: %s\n",
						item.old.pkgname, item.old.typ, item.file[1:])
					break
				}
				Dbgf("[obsoletes] %s: SHA256 mismatch, skipping remove %s: %s\n",
					item.old.pkgname, item.old.typ, item.file[1:])
				continue
			}
		}
		// Removing a package keeps a symlink that was pointed
		// somewhere else, unless forced.
		if item.old.pkgname != "" && item.old.removepkg && item.old.typ == typeLink &&
			item.new.pkgname == "" && h.Flags&FlagForceRemoveFiles == 0 {
			file := item.file[1:]
			if h.Rootdir != "/" {
				file = h.Rootdir + file
			}
			lnk, ok := h.SymlinkTarget(file, item.old.target)
			if !ok {
				Dbgf("[obsoletes] %s symlink_target: %s\n", item.file[1:], "")
				continue
			}
			if lnk != item.old.target {
				Dbgf("[obsoletes] %s: skipping modified symlink (stored `%s' current `%s'): %s\n",
					item.old.pkgname, item.old.target, lnk, item.file[1:])
				continue
			}
		}
		// The package that is installed or removed first removes the
		// path, so that it is not removed after another one made it.
		pkgname := item.new.pkgname
		if item.old.pkgname != "" {
			pkgname = item.old.pkgname
			if item.new.pkgname != "" && item.old.index > item.new.index {
				pkgname = item.new.pkgname
			}
		}
		Dbgf("[obsoletes] %s: removes %s: %s\n", pkgname, item.old.typ, item.file[1:])
		item.deleted = true
		a := obsd.GetArray(pkgname)
		if a == nil {
			a = plist.NewArray()
			obsd.Set(pkgname, a)
		}
		a.AddString(item.file)
	}
	return int(rv)
}

// cNull is how printf("%s") shows a null string.
func cNull(s string) string {
	if s == "" {
		return "(null)"
	}
	return s
}

// collectFile is collect_file(): record that a package removes
// (removefile) or brings a path.
func (h *Handle) collectFile(tf *transFiles, file string, side fileSide, removefile bool) int {
	item := tf.tab[file]
	pkgver := side.pkgver
	switch {
	case item == nil:
		item = &fileItem{file: "." + file}
		tf.tab[file] = item
		tf.items = append(tf.items, item)
	case removefile:
		switch {
		case item.old.typ == 0:
		case side.typ == typeDir && item.old.typ == typeDir:
			// Several packages remove the directory: the last one
			// does.
			if side.index < item.old.index || item.old.preserve {
				return 0
			}
			item.old.pkgname = side.pkgname
			item.old.pkgver = side.pkgver
			item.old.index = side.index
			item.old.preserve = side.preserve
			item.old.removepkg = side.removepkg
			return 0
		default:
			Dbgf("[files] %s: file already removed by package `%s': %s\n", pkgver, item.old.pkgver, file)
			if item.old.preserve && !side.preserve {
				h.setCbState(CbStateFilesFail, int(syscall.EPERM), item.old.pkgver,
					"%s: preserved file `%s' removed by %s.", item.old.pkgver, file, pkgver)
				return int(syscall.EPERM)
			} else if side.preserve && !item.old.preserve {
				h.setCbState(CbStateFilesFail, int(syscall.EPERM), pkgver,
					"%s: preserved file `%s' removed by %s.", pkgver, file, item.old.pkgver)
				return int(syscall.EPERM)
			}
			return 0
		}
	default:
		switch {
		case item.new.typ == 0:
		case side.typ == typeDir && item.new.typ == typeDir:
			return 0
		default:
			// Two packages of the transaction bring the same file.
			h.setCbState(CbStateFilesFail, int(syscall.EEXIST), pkgver,
				"%s: file `%s' already installed by package %s.", pkgver, file, item.new.pkgver)
			if h.Flags&FlagIgnoreFileConflicts != 0 {
				return 0
			}
			return int(syscall.EEXIST)
		}
	}
	if removefile {
		// A hash already recorded for the path stays when this
		// package has none for it.
		if !side.hasSHA256 {
			side.sha256, side.hasSHA256 = item.old.sha256, item.old.hasSHA256
		}
		item.old = side
	} else {
		side.sha256, side.hasSHA256 = "", false
		item.new = side
	}
	if item.old.typ != 0 && item.new.typ != 0 && item.new.pkgname != item.old.pkgname {
		if removefile {
			Dbgf("[files] %s: %s moved to package `%s': %s\n", pkgver, item.old.typ, item.new.pkgver, file)
		} else {
			Dbgf("[files] %s: %s moved from package `%s': %s\n", pkgver, item.new.typ, item.old.pkgver, file)
		}
	}
	return 0
}

// collectFiles is collect_files(): every path of a files dictionary.
func (h *Handle) collectFiles(tf *transFiles, d *plist.Dict, side fileSide, removefile bool) int {
	conflict := false
	// As upstream's variable, the hash of an entry that has none is
	// the one of the entry before it.
	sha256, hasSHA256 := "", false
	for _, e := range []struct {
		key string
		typ fileType
	}{{"files", typeFile}, {"conf_files", typeConffile}, {"links", typeLink}, {"dirs", typeDir}} {
		for _, o := range d.GetArray(e.key).Items() {
			filed, _ := o.(*plist.Dict)
			s := side
			s.typ = e.typ
			switch e.typ {
			case typeFile, typeConffile:
				if removefile {
					if v, ok := filed.GetString("sha256"); ok {
						sha256, hasSHA256 = v, true
					}
				}
				s.sha256, s.hasSHA256 = sha256, hasSHA256
			case typeLink:
				s.target = filed.Str("target")
			}
			rv := h.collectFile(tf, filed.Str("file"), s, removefile)
			if rv == int(syscall.EEXIST) {
				conflict = true
			} else if rv != 0 {
				return rv
			}
		}
	}
	if conflict {
		return int(syscall.EEXIST)
	}
	return 0
}

// collectBinpkgFiles is collect_binpkg_files(): the paths a binary
// package of the transaction brings.
func (h *Handle) collectBinpkgFiles(tf *transFiles, pkgRepod *plist.Dict, idx int) int {
	pkgver, pkgname := pkgRepod.Str("pkgver"), pkgRepod.Str("pkgname")
	bpkg, e := h.repositoryPkgPath(pkgRepod)
	if e != 0 {
		return int(e)
	}
	f, err := os.Open(bpkg)
	if err != nil {
		rv := errno(err)
		h.setCbState(CbStateFilesFail, int(rv), pkgver,
			"%s: failed to open binary package `%s': %s", pkgver, bpkg, Strerror(rv))
		return int(rv)
	}
	a, err := NewArchive(f, f)
	if err != nil {
		f.Close()
		h.setCbState(CbStateFilesFail, int(syscall.EINVAL), pkgver,
			"%s: failed to read binary package `%s': %s", pkgver, bpkg, Strerror(syscall.EINVAL))
		return int(syscall.EINVAL)
	}
	defer a.Close()
	// Upstream looks at the first four members, whatever they are.
	for i := 0; i < 4; i++ {
		hdr, err := a.Next()
		if err != nil {
			break
		}
		if hdr.Name != "./files.plist" {
			continue
		}
		buf, err := readEntry(a, hdr)
		if err != nil {
			return int(syscall.EINVAL)
		}
		filesd, err := plist.InternalizeDict(buf)
		if err != nil {
			return int(syscall.EINVAL)
		}
		return h.collectFiles(tf, filesd, fileSide{pkgname: pkgname, pkgver: pkgver, index: idx}, false)
	}
	return 0
}

// repositoryPkgPath is xbps_repository_pkg_path(): the cached binary
// package when there is one, the one in the repository otherwise.
func (h *Handle) repositoryPkgPath(pkgd *plist.Dict) (string, syscall.Errno) {
	pkgver, ok1 := pkgd.GetString("pkgver")
	arch, ok2 := pkgd.GetString("architecture")
	repoloc, ok3 := pkgd.GetString("repository")
	if !ok1 || !ok2 || !ok3 {
		return "", syscall.EINVAL
	}
	file := pkgver + "." + arch + ".xbps"
	if IsRemote(repoloc) {
		if cached := h.Cachedir + "/" + file; syscall.Access(cached, 4 /* R_OK */) == nil {
			return cached, 0
		}
	}
	return repoloc + "/" + file, 0
}

// transactionFiles is xbps_transaction_files(): collect the paths of
// the packages installed and of the ones the transaction brings, refuse
// two packages that bring the same file, and work out the removals.
func (h *Handle) transactionFiles() int {
	tf := &transFiles{tab: map[string]*fileItem{}}
	for i, o := range h.transd.GetArray("packages").Items() {
		obj, _ := o.(*plist.Dict)
		idx := i + 1
		ttype := TransactionPkgType(obj)
		if ttype == TransHold || ttype == TransConfigure {
			continue
		}
		pkgver, ok := obj.GetString("pkgver")
		if !ok {
			return int(syscall.EINVAL)
		}
		pkgname, ok := obj.GetString("pkgname")
		if !ok {
			return int(syscall.EINVAL)
		}
		if ttype == TransInstall || ttype == TransReinstall || ttype == TransUpdate {
			h.setCbState(CbStateFiles, 0, pkgver, "%s: collecting files...", pkgver)
			if rv := h.collectBinpkgFiles(tf, obj, idx); rv != 0 {
				return rv
			}
		}
		// Whatever happens to it, an installed package of that name
		// gives up its files: an install may be a reinstall.
		pkgd := h.PkgdbGetPkg(pkgname)
		if pkgd == nil {
			continue
		}
		oldpkgver := pkgd.Str("pkgver")
		preserve, _ := obj.GetBool("preserve")
		filesd := h.PkgdbGetPkgFiles(pkgname)
		if filesd == nil {
			continue
		}
		h.setCbState(CbStateFiles, 0, oldpkgver, "%s: collecting files...", oldpkgver)
		side := fileSide{pkgname: pkgname, pkgver: pkgver, index: idx, preserve: preserve, removepkg: ttype == TransRemove}
		if rv := h.collectFiles(tf, filesd, side, true); rv != 0 {
			return rv
		}
	}
	// Longest paths first, so that what is in a directory comes
	// before it. glibc's qsort() is a merge sort here: stable.
	sort.SliceStable(tf.items, func(i, j int) bool { return len(tf.items[i].file) > len(tf.items[j].file) })
	if err := os.Chdir(h.Rootdir); err != nil {
		rv := errno(err)
		h.setCbState(CbStateFilesFail, int(rv), h.Rootdir,
			"failed to chdir to rootdir `%s': %s", h.Rootdir, Strerror(rv))
		return int(rv)
	}
	return h.collectObsoletes(tf)
}
