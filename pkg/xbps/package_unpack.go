package xbps

import (
	"archive/tar"
	"io"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// Unpacking, registering and removing one package of a transaction.
// Ported from lib/package_unpack.c, lib/package_config_files.c,
// lib/package_register.c and lib/package_remove.c.

// UnpackCbData is struct xbps_unpack_cb_data.
type UnpackCbData struct {
	Pkgver            string
	Entry             string
	EntrySize         int64
	EntryExtractCount int
	EntryTotalCount   int
	EntryIsConf       bool
}

// entryMode is archive_entry_mode(): the type and permissions of a
// member. A hard link has no type.
func entryMode(hdr *tar.Header) uint32 {
	m := uint32(hdr.Mode) & 0o7777
	switch hdr.Typeflag {
	case tar.TypeReg, tar.TypeRegA: //nolint:staticcheck // old archives
		m |= syscall.S_IFREG
	case tar.TypeSymlink:
		m |= syscall.S_IFLNK
	case tar.TypeChar:
		m |= syscall.S_IFCHR
	case tar.TypeBlock:
		m |= syscall.S_IFBLK
	case tar.TypeDir:
		m |= syscall.S_IFDIR
	case tar.TypeFifo:
		m |= syscall.S_IFIFO
	}
	return m
}

// entryIsAConfFile is xbps_entry_is_a_conf_file().
func entryIsAConfFile(filesd *plist.Dict, file string) bool {
	for _, o := range filesd.GetArray("conf_files").Items() {
		if d, _ := o.(*plist.Dict); d.Str("file") == file {
			return true
		}
	}
	return false
}

// entryInstallConfFile is xbps_entry_install_conf_file(): what to do
// with a configuration file that exists on disk, from the hash it was
// installed with, the one it has now and the new one. It returns 1 to
// install the member, under *name which may have been changed to
// "<file>.new-<version>", 0 to keep what is there, -1 on error.
func (h *Handle) entryInstallConfFile(binpkgFilesd, pkgFilesd *plist.Dict, name *string, pkgver string, mysymlink bool) (rv int) {
	entry := *name
	defer func() { Dbgf("%s: conf_file %s returned %d\n", pkgver, entry, rv) }()
	if binpkgFilesd.GetArray("conf_files") == nil {
		return -1
	}
	Dbgf("%s: processing conf_file %s\n", pkgver, entry)
	version, _ := PkgVersion(pkgver)
	if pkgFilesd == nil || mysymlink {
		// It is there but not this package's, or it is a symlink.
		Dbgf("%s: conf_file %s not currently installed, renaming to %s.new-%s\n", pkgver, entry, entry, version)
		buf := entry + ".new-" + version
		h.setCbState(CbStateConfigFile, 0, pkgver,
			"File `%s' exists, installing configuration file to `%s'.", entry, buf)
		*name = buf
		return 1
	}
	sha256Orig, haveOrig := "", false
	for _, o := range pkgFilesd.GetArray("conf_files").Items() {
		d, _ := o.(*plist.Dict)
		if "."+d.Str("file") == entry {
			sha256Orig, haveOrig = d.GetString("sha256")
			break
		}
	}
	if !haveOrig {
		Dbgf("%s: conf_file %s not installed\n", pkgver, entry)
		return 1
	}
	for _, o := range binpkgFilesd.GetArray("conf_files").Items() {
		d, _ := o.(*plist.Dict)
		cffile := d.Str("file")
		if "."+cffile != entry {
			continue
		}
		sha256Cur, err := FileSHA256("." + cffile)
		if err != nil {
			if errno(err) == syscall.ENOENT {
				Dbgf("%s: conf_file %s not installed\n", pkgver, entry)
				return 1
			}
			return -1
		}
		sha256New := d.Str("sha256")
		keep := h.Flags&FlagKeepConfig != 0
		switch {
		case sha256Orig == sha256Cur && sha256Orig == sha256New:
			Dbgf("%s: conf_file %s orig = X, cur = X, new = X\n", pkgver, entry)
			return 0
		case sha256Orig == sha256Cur && !keep:
			// Not modified: the new one replaces it.
			h.setCbState(CbStateConfigFile, 0, pkgver,
				"Updating configuration file `%s' provided by `%s'.", cffile, pkgver)
			return 1
		case sha256Orig == sha256New && sha256Cur != sha256New:
			// Modified, and the package's did not change.
			h.setCbState(CbStateConfigFile, 0, pkgver, "Keeping modified configuration file `%s'.", cffile)
			return 0
		case sha256Cur == sha256New && sha256Orig != sha256New:
			Dbgf("%s: conf_file %s orig = X, cur = Y, new = Y\n", pkgver, entry)
			return 0
		default:
			// All three differ, or keepconf is set: the new one is
			// installed beside it.
			buf := "." + cffile + ".new-" + version
			h.setCbState(CbStateConfigFile, 0, pkgver,
				"File `%s' exists, installing configuration file to `%s'.", cffile, buf)
			*name = buf
			return 1
		}
	}
	return 0
}

// fileHashCheckDictionary is xbps_file_hash_check_dictionary(): 0 when
// file has the hash that the array key of d records for it, 1 when it
// has not or is not recorded, -1 on error.
func (h *Handle) fileHashCheckDictionary(d *plist.Dict, key, file string) int {
	sha256d, found := "", false
	for _, o := range d.GetArray(key).Items() {
		if fd, _ := o.(*plist.Dict); fd.Str("file") == file {
			sha256d, found = fd.GetString("sha256")
			break
		}
	}
	if !found {
		return 1
	}
	path := file
	if h.Rootdir != "/" {
		path = h.Rootdir + "/" + file
	}
	switch FileSHA256Check(path, sha256d) {
	case 0:
		return 0
	case syscall.ERANGE, syscall.ENOENT:
		return 1
	}
	return -1
}

// memberInPlace says whether the archive member name is one the
// extraction accepts and reaches its place inside the root directory:
// no directory on the way to it is a symlink that leads out of it. A
// symlink to another directory of the root is followed, as upstream
// follows any.
func (h *Handle) memberInPlace(name string) bool {
	path, ok := cleanMemberPath(name)
	return ok && h.underRoot(path, false)
}

// unpackArchive is unpack_archive(). The current directory is the root
// directory.
func (h *Handle) unpackArchive(pkgRepod *plist.Dict, pkgver, fname string, ar *Archive) (rv int) {
	preserve, _ := pkgRepod.GetBool("preserve")
	euid := syscall.Geteuid()
	pkgname, ok := pkgRepod.GetString("pkgname")
	if !ok {
		return int(syscall.EINVAL)
	}
	force := h.Flags&FlagForceUnpack != 0
	// The files list is written in the metadata directory under the
	// package's name: with a slash in it, wherever that leads. No
	// package has such a name; upstream unpacks one that has. See
	// doc/divergences.md.
	if strings.Contains(pkgname, "/") {
		Dbgf("%s: [unpack] a slash in the package name `%s'\n", pkgver, pkgname)
		return int(syscall.EINVAL)
	}

	// What the transaction decided this package removes first.
	if !preserve {
		for _, obsolete := range h.transd.GetDict("obsolete_files").GetArray(pkgname).Strings() {
			// It was inside the root directory when the files
			// were collected; a package unpacked since may have
			// brought a symlink that leads out.
			if !h.underRoot(obsolete, false) {
				Dbgf("%s: obsolete entry outside the root directory, not removed: %s\n", pkgver, obsolete)
				continue
			}
			if err := cRemove(obsolete); err != nil {
				h.setCbState(CbStateRemoveFileObsoleteFail, int(errno(err)), pkgver,
					"%s: failed to remove obsolete entry `%s': %s", pkgver, obsolete, Strerror(errno(err)))
				continue
			}
			h.setCbState(CbStateRemoveFileObsolete, 0, pkgver, "%s: removed obsolete entry: %s", pkgver, obsolete)
		}
	}

	metafile := h.Metadir + "/." + pkgname + "-files.plist"
	var binpkgFilesd *plist.Dict
	defer func() {
		// A fault in the program: the files list is that of the version
		// that is installed, and stays, as when the C tool crashes.
		if r := recover(); r != nil {
			panic(r)
		}
		// A package without files has no files list.
		if binpkgFilesd.Len() == 0 {
			syscall.Unlink(metafile)
		}
	}()
	// The metadata comes first: INSTALL, REMOVE, props.plist, then
	// files.plist.
	var arErr error
meta:
	for i := 0; i < 4; i++ {
		hdr, err := ar.Next()
		if err != nil {
			if err != io.EOF {
				arErr = err
			}
			break
		}
		switch hdr.Name {
		case "./INSTALL", "./REMOVE", "./props.plist":
		case "./files.plist":
			buf, err := readEntry(ar, hdr)
			if err != nil {
				return int(syscall.EINVAL)
			}
			if binpkgFilesd, err = plist.InternalizeDict(buf); err != nil {
				binpkgFilesd = nil
				return int(syscall.EINVAL)
			}
			break meta
		default:
			break meta
		}
	}
	if arErr != nil {
		h.setCbState(CbStateUnpackFail, 0, pkgver, "%s: [unpack] 1: failed to extract files: %s", pkgver, arErr.Error())
		return int(syscall.EINVAL)
	}
	if binpkgFilesd == nil {
		h.setCbState(CbStateUnpackFail, int(syscall.ENODEV), pkgver,
			"%s: [unpack] invalid binary package `%s'.", pkgver, fname)
		return int(syscall.ENODEV)
	}
	pkgFilesd := h.PkgdbGetPkgFiles(pkgname)

	xucd := UnpackCbData{Pkgver: pkgver}
	for _, k := range []string{"files", "conf_files", "links"} {
		xucd.EntryTotalCount += binpkgFilesd.GetArray(k).Len()
	}
	var ids idCache
	var extractErr syscall.Errno
	for {
		hdr, err := ar.Next()
		if err != nil {
			if err != io.EOF {
				arErr = err
			}
			break
		}
		entry := hdr.Name
		if hdr.Typeflag == tar.TypeDir {
			continue
		}
		if len(entry) < 2 || entry[0] != '.' || entry[1] != '/' {
			Errorf("%s: invalid archive entry: %s\n", pkgver, entry)
			continue
		}
		xucd.Entry = entry
		xucd.EntrySize = hdr.Size
		xucd.EntryIsConf = false
		if h.Noextract != nil && PatternsMatch(h.Noextract, entry[1:]) {
			Dbgf("[unpack] %s skipped (matched by a pattern)\n", entry[1:])
			h.setCbState(CbStateUnpackFilePreserved, 0, pkgver,
				"%s: file `%s' won't be extracted, it matches a noextract pattern.", pkgver, entry)
			continue
		}
		// What is in the member's place is looked at, and may be
		// removed or have its owner and mode changed, before the
		// member is extracted. Upstream does that with the name as
		// the archive has it; here not for a name that the
		// extraction refuses or that reaches its place through a
		// symlink out of the root directory: such a member is left
		// to the extraction alone, which replaces the symlink.
		var st syscall.Stat_t
		fileExists := h.memberInPlace(entry) && syscall.Lstat(entry, &st) == nil
		if fileExists && h.PreservedFiles != nil && MatchStringInArray(h.PreservedFiles, entry[1:]) {
			Dbgf("[unpack] `%s' exists on disk and must be preserved, skipping.\n", entry)
			h.setCbState(CbStateUnpackFilePreserved, 0, pkgver,
				"%s: file `%s' won't be extracted, it's preserved.", pkgver, entry)
			continue
		}
		mode := entryMode(hdr)
		isReg := mode&syscall.S_IFMT == syscall.S_IFREG
		file := entry[1:]
		keepConfFile := !force && isReg && entryIsAConfFile(binpkgFilesd, file)
		// Something of another type in its place goes, unless it
		// stands for a configuration file.
		if fileExists && !keepConfFile && mode&syscall.S_IFMT != st.Mode&syscall.S_IFMT {
			cRemove(entry)
		}
		skipExtract := false
		stType := st.Mode & syscall.S_IFMT
		if !force && isReg && fileExists && (stType == syscall.S_IFREG || stType == syscall.S_IFLNK) {
			if keepConfFile {
				xucd.EntryIsConf = true
				switch h.entryInstallConfFile(binpkgFilesd, pkgFilesd, &entry, pkgver, stType == syscall.S_IFLNK) {
				case -1:
					return -1
				case 0:
					skipExtract = true
				}
			} else {
				switch h.fileHashCheckDictionary(binpkgFilesd, "files", file) {
				case -1:
					Dbgf("%s: failed to check hash for `%s': %s\n", pkgver, entry, "")
					return -1
				case 0:
					// Same contents: not written again.
					Dbgf("%s: file %s matches existing SHA256, skipping...\n", pkgver, entry)
					skipExtract = true
				}
			}
		}
		if !force && fileExists && skipExtract {
			// A file that stays still takes the owner and mode of
			// the package's.
			if euid == 0 && (uint32(hdr.Uid) != st.Uid || uint32(hdr.Gid) != st.Gid) {
				if err := syscall.Lchown(entry, hdr.Uid, hdr.Gid); err != nil {
					Dbgf("%s: failed to set uid/gid to %d:%d (%s)\n", pkgver, hdr.Uid, hdr.Gid, Strerror(errno(err)))
				} else {
					Dbgf("%s: entry %s changed uid/gid to %d:%d.\n", pkgver, entry, hdr.Uid, hdr.Gid)
				}
			}
			if mode != st.Mode {
				if err := syscall.Chmod(entry, mode&0o7777); err != nil {
					Dbgf("%s: failed to set perms %s to %s: %s\n", pkgver,
						os.FileMode(mode&0o777).String(), entry, Strerror(errno(err)))
					return int(syscall.EINVAL)
				}
				Dbgf("%s: entry %s changed file mode to %s.\n", pkgver, entry, os.FileMode(mode&0o777).String())
			}
		}
		if !force && skipExtract {
			continue
		}
		if e := extractEntry(hdr, ar, entry, euid == 0, &ids); e != 0 {
			extractErr = e
			h.setCbState(CbStateUnpackFail, int(e), pkgver,
				"%s: [unpack] failed to extract file `%s': %s", pkgver, entry, Strerror(e))
			break
		}
		if h.UnpackCb != nil {
			xucd.Entry = entry
			xucd.EntryExtractCount++
			h.UnpackCb(xucd)
		}
	}
	if extractErr != 0 || arErr != nil {
		rv = int(extractErr)
		if rv == 0 {
			rv = -30 // ARCHIVE_FATAL
		}
		h.setCbState(CbStateUnpackFail, rv, pkgver, "%s: [unpack] failed to extract files: %s", pkgver, cStrerror(rv))
		return rv
	}
	if binpkgFilesd.Len() != 0 {
		old := syscall.Umask(0o22)
		err := plist.WriteFile(metafile, binpkgFilesd)
		syscall.Umask(old)
		if err != nil {
			rv = int(errno(err))
			h.setCbState(CbStateUnpackFail, rv, pkgver,
				"%s: [unpack] failed to externalize pkg pkg metadata files: %s", pkgver, cStrerror(rv))
			return rv
		}
	}
	return 0
}

// pkgPath is xbps_pkg_path(): the binary package in the cache, or in
// its local repository.
func (h *Handle) pkgPath(pkgd *plist.Dict) (string, syscall.Errno) {
	pkgver, ok1 := pkgd.GetString("pkgver")
	arch, ok2 := pkgd.GetString("architecture")
	repoloc, ok3 := pkgd.GetString("repository")
	if !ok1 || !ok2 || !ok3 {
		return "", syscall.EINVAL
	}
	if IsRemote(repoloc) {
		repoloc = h.Cachedir
	}
	return repoloc + "/" + pkgver + "." + arch + ".xbps", 0
}

// unpackBinaryPkg is xbps_unpack_binary_pkg(): unpack the binary
// package of pkgRepod in the root directory, write its files list in
// the metadata directory and register its alternatives.
func (h *Handle) unpackBinaryPkg(pkgRepod *plist.Dict) int {
	pkgver := pkgRepod.Str("pkgver")
	h.setCbState(CbStateUnpack, 0, pkgver, "")
	bpkg, e := h.pkgPath(pkgRepod)
	if e != 0 {
		h.setCbState(CbStateUnpackFail, 0, pkgver,
			"%s: [unpack] cannot determine binary package file: Success", pkgver)
		return int(e)
	}
	defer syscall.Umask(syscall.Umask(0o22))
	f, err := os.Open(bpkg)
	if err != nil {
		rv := errno(err)
		h.setCbState(CbStateUnpackFail, int(rv), pkgver,
			"%s: [unpack] failed to open binary package `%s': %s", pkgver, bpkg, Strerror(rv))
		return int(rv)
	}
	ar, err := NewArchive(f, f)
	if err != nil {
		f.Close()
		rv := syscall.EINVAL
		h.setCbState(CbStateUnpackFail, int(rv), pkgver,
			"%s: [unpack] failed to read binary package `%s': %s", pkgver, bpkg, Strerror(rv))
		return int(rv)
	}
	defer ar.Close()
	if err := syscall.Access(h.Metadir, 5 /* R_OK|X_OK */); err != nil {
		if err != syscall.ENOENT {
			return int(errno(err))
		}
		if err := os.MkdirAll(h.Metadir, 0o755); err != nil {
			return int(errno(err))
		}
	}
	if rv := h.unpackArchive(pkgRepod, pkgver, bpkg, ar); rv != 0 {
		h.setCbState(CbStateUnpackFail, rv, pkgver,
			"%s: [unpack] failed to unpack files from archive: %s", pkgver, cStrerror(rv))
		return rv
	}
	SetPkgState(pkgRepod, StateUnpacked)
	rv := h.AlternativesRegister(pkgRepod)
	if rv != 0 {
		h.setCbState(CbStateUnpackFail, rv, pkgver,
			"%s: [unpack] failed to register alternatives: %s", pkgver, cStrerror(rv))
	}
	return rv
}

// registerPkg is xbps_register_pkg(): put the package in the package
// database, as the transaction leaves it.
func (h *Handle) registerPkg(pkgrd *plist.Dict) int {
	pkgd := pkgrd.Copy()
	pkgname := pkgd.Str("pkgname")
	if h.Flags&FlagInstallRepro != 0 {
		// Nothing that differs from one installation to another.
		pkgd.Remove("repository")
	} else {
		pkgd.SetString("install-date", time.Now().Format("2006-01-02 15:04 MST"))
	}
	if sha256, err := FileSHA256(h.Metadir + "/." + pkgname + "-files.plist"); err == nil {
		pkgd.SetString("metafile-sha256", sha256)
	}
	// The replacement of itself that the transaction added.
	if replaces := pkgd.GetArray("replaces"); replaces != nil {
		RemoveStringFromArray(replaces, pkgname+">=0")
		if replaces.Len() == 0 {
			pkgd.Remove("replaces")
		}
	}
	for _, k := range []string{"download", "remove-and-update", "transaction", "skip-obsoletes", "pkgname", "version"} {
		pkgd.Remove(k)
	}
	h.pkgdb.Set(pkgname, pkgd)
	return 0
}

// removePkg is xbps_remove_pkg(): remove an installed package: its
// alternatives, the files the transaction found to be its own, its
// files list and its entry in the database. With update only the
// alternatives go, the new version's files replace the others.
func (h *Handle) removePkg(pkgver string, update bool) (rv int) {
	pkgname, _ := PkgName(pkgver)
	euid := syscall.Geteuid()
	defer func() {
		if rv != 0 {
			h.setCbState(CbStateRemoveFail, rv, pkgver, "%s: failed to remove package: %s", pkgver, cStrerror(rv))
		}
	}()
	pkgd := h.PkgdbGetPkg(pkgname)
	if pkgd == nil {
		Dbgf("[remove] cannot find %s in pkgdb: %s\n", pkgver, Strerror(syscall.ENOENT))
		return int(syscall.ENOENT)
	}
	state := PkgState(pkgd)
	if state == 0 {
		Dbgf("[remove] cannot find %s in pkgdb: %s\n", pkgver, Strerror(syscall.EINVAL))
		return int(syscall.EINVAL)
	}
	Dbgf("attempting to remove %s state %d\n", pkgver, state)
	if !update {
		h.setCbState(CbStateRemove, 0, pkgver, "")
	}
	if err := os.Chdir(h.Rootdir); err != nil {
		rv = int(errno(err))
		h.setCbState(CbStateRemoveFail, rv, pkgver,
			"%s: [remove] failed to chdir to rootdir `%s': %s", pkgver, h.Rootdir, cStrerror(rv))
		return rv
	}
	if state != StateHalfRemoved {
		if update {
			pkgd.SetBool("alternatives-update", true)
		}
		if rv = h.AlternativesUnregister(pkgd); rv != 0 {
			return rv
		}
		if update {
			return 0
		}
		obsoletes := h.transd.GetDict("obsolete_files").GetArray(pkgname).Strings()
		// First whether everything can be removed, then the removal.
		if euid != 0 {
			fail := false
			for _, file := range obsoletes {
				var st syscall.Stat_t
				err := syscall.Lstat(file, &st)
				if err == nil {
					if uint32(euid) == st.Uid {
						continue
					}
					// 0.60.7 reads an errno that nothing set
					// here; see doc/divergences.md.
					err = syscall.EPERM
				}
				if err != syscall.ENOENT {
					fail = true
					h.setCbState(CbStateRemoveFileFail, int(errno(err)), pkgver,
						"%s: cannot remove `%s': %s", pkgver, file, Strerror(errno(err)))
				}
			}
			if fail {
				return int(syscall.EPERM)
			}
		}
		for _, file := range obsoletes {
			// As in unpackArchive: asked again, now.
			if !h.underRoot(file, false) {
				Dbgf("[remove] %s: outside the root directory, not removed: %s\n", pkgver, file)
				continue
			}
			if err := cRemove(file); err != nil {
				h.setCbState(CbStateRemoveFileFail, int(errno(err)), pkgver,
					"%s: failed to remove `%s': %s", pkgver, file, Strerror(errno(err)))
			} else {
				h.setCbState(CbStateRemoveFile, 0, pkgver, "Removed `%s'", file)
			}
		}
		SetPkgState(pkgd, StateHalfRemoved)
	}
	metafile := h.Metadir + "/." + pkgname + "-files.plist"
	// Not what a name with a slash in it leads to: see unpackArchive.
	if strings.Contains(pkgname, "/") {
		Dbgf("[remove] %s: a slash in the package name, no files list removed\n", pkgver)
	} else if err := cRemove(metafile); err != nil && err != syscall.ENOENT {
		h.setCbState(CbStateRemoveFail, 0, pkgver,
			"%s: failed to remove metadata file: %s", pkgver, Strerror(errno(err)))
	}
	Dbgf("[remove] unregister %s returned %d\n", pkgver, 0)
	h.setCbState(CbStateRemoveDone, 0, pkgver, "")
	h.pkgdb.Remove(pkgname)
	return 0
}
