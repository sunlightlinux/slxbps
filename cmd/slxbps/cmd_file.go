package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"iter"
	"os"
	"path/filepath"
	"strings"

	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// listedFiles goes through the entries a package's list of files has
// under the keys given: "files", "conf_files", "links", "dirs". What is
// no entry, in a list that was damaged, is passed over.
func listedFiles(filesd *plist.Dict, keys ...string) iter.Seq[*plist.Dict] {
	return func(yield func(*plist.Dict) bool) {
		for _, key := range keys {
			for _, o := range filesd.GetArray(key).Items() {
				if fd, _ := o.(*plist.Dict); fd != nil && !yield(fd) {
					return
				}
			}
		}
	}
}

// confFilesOf goes through the configuration files of an installed
// package. Only one that says it has some is looked into: the package
// database has that of each, from the package's properties, and the
// lists of files, which are large, are read for those alone.
func confFilesOf(h *xbps.Handle, name string) iter.Seq[*plist.Dict] {
	return func(yield func(*plist.Dict) bool) {
		if d := h.PkgdbGetPkg(name); d == nil || d.GetArray("conf_files").Len() == 0 {
			return
		}
		if filesd := h.PkgdbGetPkgFiles(name); filesd != nil {
			listedFiles(filesd, "conf_files")(yield)
		}
	}
}

// keptPath is where, under the root directory, slxbps keeps the
// package files it installed: no repository has them, and without
// them the history could not go back to their versions. They are
// beside the history, which is what they are for, and out of the
// cache, where XBPS expects only what it downloaded.
const keptPath = statePath + "/files"

func keptDir(h *xbps.Handle) string { return filepath.Join(h.Rootdir, keptPath) }

// keptPackage finds the kept file of pkgver: of the build given, or,
// with none given, the one under the version's plain name. A version
// can have been built more than once; the file of the build kept
// last has the plain name, "pkgver.arch.xbps", and one that had to
// make room for it is beside it as "pkgver.arch.build-HEX.xbps". One
// that cannot be read to its end is no package any more.
func keptPackage(h *xbps.Handle, pkgver, build string) string {
	regular := func(p string) bool {
		st, err := os.Lstat(p)
		return err == nil && st.Mode().IsRegular()
	}
	for _, arch := range []string{h.Arch(), "noarch"} {
		p := filepath.Join(keptDir(h), pkgver+"."+arch+".xbps")
		if regular(p) && (build == "" || buildOf(p) == build) && readWhole(p) == nil {
			return p
		}
		if build == "" {
			continue
		}
		if p = filepath.Join(keptDir(h), asideName(pkgver, arch, build)); regular(p) && buildOf(p) == build && readWhole(p) == nil {
			return p
		}
	}
	return ""
}

// damagedFiles are the files of the cache and those slxbps kept that
// have the name of pkgver and cannot be read, each with the reason.
func damagedFiles(h *xbps.Handle, pkgver string) (bad []string) {
	for _, dir := range []string{h.Cachedir, keptDir(h)} {
		ents, _ := os.ReadDir(dir)
		for _, en := range ents {
			pv, arch, ok := keptName(en.Name())
			if !ok || pv != pkgver || (arch != h.Arch() && arch != "noarch") || !en.Type().IsRegular() {
				continue
			}
			p := filepath.Join(dir, en.Name())
			if err := readWhole(p); err != nil {
				bad = append(bad, p+": "+err.Error())
			}
		}
	}
	return bad
}

// asideLen is how much of a build's hash is in the name of a file set
// aside; the file is checked to be that build when it is looked for.
const asideLen = 16

func asideName(pkgver, arch, build string) string {
	if len(build) > asideLen {
		build = build[:asideLen]
	}
	return pkgver + "." + arch + ".build-" + build + ".xbps"
}

// keptName splits the name of a kept file, of either form, into the
// pkgver and the architecture.
func keptName(name string) (pkgver, arch string, ok bool) {
	base, ok := strings.CutSuffix(name, ".xbps")
	if !ok {
		return "", "", false
	}
	// What follows is a piece of a hash: a package named "x.build"
	// has a version there, which is not all hexadecimal digits.
	if i := strings.LastIndex(base, ".build-"); i > 0 && len(base)-i-len(".build-") == asideLen &&
		strings.Trim(base[i+len(".build-"):], "0123456789abcdef") == "" {
		base = base[:i]
	}
	return cachedName(base + ".xbps")
}

// setAside makes room for another build of a version under its plain
// name: the file there, when it is a package, gets the name of its
// build. The caller holds the lock.
func setAside(plain string) {
	pkgver, arch, ok := cachedName(filepath.Base(plain))
	if !ok {
		return
	}
	if build := buildOf(plain); build != "" {
		os.Rename(plain, filepath.Join(filepath.Dir(plain), asideName(pkgver, arch, build)))
	}
}

// keptFile is a copy being made: tmp becomes final once the package
// is installed.
type keptFile struct{ pkgver, tmp, final string }

// keepFiles copies each package file about to be installed into the
// directory of kept files, under a temporary name, and points the
// entry of files at the copy: what is installed is then what is
// kept, whatever happens to the file given. The copy must be the
// package the file was found to be, since the file could have been
// exchanged since it was looked at. It reports false, having said
// why, when a file cannot be copied or is no longer that package;
// the copies made are returned for the caller to remove all the
// same. The caller holds the lock.
func keepFiles(e *env, files [][2]string) ([]keptFile, bool) {
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return nil, false
	}
	dir := keptDir(h)
	clearStaleCopies(dir)
	var kept []keptFile
	for i, f := range files {
		tmp, err := copyInto(dir, f[1])
		if err != nil {
			e.errorf("cannot keep a copy of %s: %v\nNothing was changed.", f[1], err)
			return kept, false
		}
		pkgver, arch, _ := cachedName(f[0])
		kept = append(kept, keptFile{pkgver, tmp, filepath.Join(dir, f[0])})
		props, err := xbps.ArchiveFetchPlist(tmp, "/props.plist")
		if err != nil || props.Str("pkgver") != pkgver || props.Str("architecture") != arch {
			e.errorf("%s changed while it was read: it is no longer the package %s\nNothing was changed.", f[1], pkgver)
			return kept, false
		}
		files[i][1] = tmp
	}
	return kept, true
}

// clearStaleCopies removes the copies an interrupted slxbps left
// under their temporary names. Only the holder of the lock makes
// such copies, and the caller holds it: none is in use.
func clearStaleCopies(dir string) {
	clearStale(dir, ".new-")
	clearStale(dir, repackPrefix)
}

// clearStale removes the regular files of dir whose names begin with
// prefix.
func clearStale(dir, prefix string) {
	ents, _ := os.ReadDir(dir)
	for _, de := range ents {
		if strings.HasPrefix(de.Name(), prefix) && de.Type().IsRegular() {
			os.Remove(filepath.Join(dir, de.Name()))
		}
	}
}

// copyInto copies the file at path into dir, under a new name that
// is returned, and syncs it. The copy can be read by everybody only
// if the file could.
func copyInto(dir, path string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	in, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer in.Close()
	mode := os.FileMode(0o600)
	if fi, serr := in.Stat(); serr == nil && fi.Mode().Perm()&0o004 != 0 {
		mode = 0o644
	}
	return newFile(dir, in, mode)
}

// newFile writes what in has to a new file in dir, under a name that
// nothing had, to be renamed to its own.
func newFile(dir string, in io.Reader, mode os.FileMode) (string, error) {
	out, err := os.CreateTemp(dir, ".new-*")
	if err != nil {
		return "", err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		err = out.Chmod(mode)
	}
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(out.Name())
		return "", err
	}
	return out.Name(), nil
}

// settleKept gives their names to the copies that were installed: a
// copy is what is installed when the database has the package at
// that version with the hash of the copy, which XBPS records of the
// file it unpacked. A package of that version that was there before,
// of another build, is not the copy, and the copy is not what to go
// back with. The others are removed by the caller.
func settleKept(e *env, kept []keptFile) {
	if len(kept) == 0 {
		return
	}
	h, err := e.handle()
	if err != nil {
		return
	}
	if rv := h.PkgdbInit(); rv != 0 {
		return
	}
	for _, k := range kept {
		name, _ := xbps.PkgName(k.pkgver)
		d := h.PkgdbGetPkg(name)
		if d == nil || d.Str("pkgver") != k.pkgver ||
			xbps.FileSHA256Check(k.tmp, d.Str("filename-sha256")) != 0 {
			continue
		}
		// A kept file of another build of this version stays, under
		// the name of its build: the record may go back to it.
		if b := buildOf(k.final); b != "" && b != buildOf(k.tmp) {
			setAside(k.final)
		}
		if err := os.Rename(k.tmp, k.final); err != nil {
			e.errorf("%s is not kept for the history: %v", filepath.Base(k.final), err)
		}
	}
}

// packageFiles takes the package files out of the operands of
// "install": it returns the operands with each file replaced by the
// pkgver the file says it has, and for each file the name it gets in
// a repository and its path. What a file is comes from its
// properties, not from its name. Nothing is changed when one of them
// cannot be installed.
func packageFiles(e *env, operands []string) (pkgs []string, files [][2]string, rv int) {
	any := false
	for _, o := range operands {
		any = any || strings.HasSuffix(o, ".xbps")
	}
	if !any {
		return operands, nil, exitOK
	}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return nil, nil, exitFailure
	}
	seen := map[string]string{}
	for _, o := range operands {
		if !strings.HasSuffix(o, ".xbps") {
			pkgs = append(pkgs, o)
			continue
		}
		pkgver, arch, path, rv := packageFile(e, h, o)
		if rv != exitOK {
			return nil, nil, rv
		}
		// XBPS would find that out when it has unpacked a part.
		if err := readWhole(path); err != nil {
			e.errorf("%s is damaged and cannot be installed: %v", o, err)
			return nil, nil, exitFailure
		}
		name, _ := xbps.PkgName(pkgver)
		if other, dup := seen[name]; dup {
			e.errorf("%s and %s are both the package %s", other, o, name)
			return nil, nil, exitFailure
		}
		seen[name] = o
		if d := h.PkgdbGetPkg(name); d != nil && !e.opts.has("force") && xbps.Cmpver(d.Str("pkgver"), pkgver) == 1 {
			e.errorf("%s is installed, which is newer than %s (%s); --force installs the older one",
				d.Str("pkgver"), o, pkgver)
			return nil, nil, exitFailure
		}
		pkgs = append(pkgs, pkgver)
		files = append(files, [2]string{pkgver + "." + arch + ".xbps", path})
	}
	return pkgs, files, exitOK
}

// packageFile reads what a package file given on the command line
// is: the pkgver and the architecture its properties say, and its
// path. What a file is comes from its properties, not from its name.
func packageFile(e *env, h *xbps.Handle, o string) (pkgver, arch, path string, rv int) {
	path, err := filepath.Abs(o)
	if err != nil {
		e.errorf("%v", err)
		return "", "", "", exitFailure
	}
	if fi, err := os.Stat(path); err != nil {
		e.errorf("%v", err)
		return "", "", "", exitFailure
	} else if !fi.Mode().IsRegular() {
		e.errorf("%s is not a file", o)
		return "", "", "", exitFailure
	}
	props, err := xbps.ArchiveFetchPlist(path, "/props.plist")
	if err != nil {
		e.errorf("%s is not a package of XBPS", o)
		return "", "", "", exitFailure
	}
	pkgver, arch = props.Str("pkgver"), props.Str("architecture")
	_, ok := xbps.PkgName(pkgver)
	// Both become part of a file name, and are printed.
	if !ok || !plainName(pkgver) || !plainName(arch) {
		e.errorf("%s: its properties do not name a package", o)
		return "", "", "", exitFailure
	}
	if arch != h.Arch() && arch != "noarch" {
		e.errorf("%s is a package for %s; this system is %s", o, arch, h.Arch())
		return "", "", "", exitFailure
	}
	return pkgver, arch, path, exitOK
}

// queryFiles lets a command that asks about packages be asked about
// package files: each operand that is one is replaced by the pkgver
// the file has, and a repository of links to the files, made as for
// "install", is put before the others for this run. The packages of
// files are then asked of the repositories and not of the system
// (fromFile). done removes the repository.
func (e *env) queryFiles(operands []string) (pkgs []string, done func(), rv int) {
	done = func() {}
	any := false
	for _, o := range operands {
		any = any || strings.HasSuffix(o, ".xbps")
	}
	if !any {
		return operands, done, exitOK
	}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return nil, done, exitFailure
	}
	var files [][2]string
	e.fromFile = map[string]string{}
	for _, o := range operands {
		if !strings.HasSuffix(o, ".xbps") {
			pkgs = append(pkgs, o)
			continue
		}
		pkgver, arch, path, rv := packageFile(e, h, o)
		if rv != exitOK {
			return nil, done, rv
		}
		if e.fromFile[pkgver] == "" {
			files = append(files, [2]string{pkgver + "." + arch + ".xbps", path})
			e.fromFile[pkgver] = path
		}
		pkgs = append(pkgs, pkgver)
	}
	repo, err := linkRepository(e, files)
	if repo != "" {
		done = func() { os.RemoveAll(repo) }
	}
	if err != nil {
		e.errorf("%v", err)
		return nil, done, exitFailure
	}
	e.opts["repository"] = append([]string{repo}, e.opts["repository"]...)
	e.fileRepo = repo
	return pkgs, done, exitOK
}

// available says whether a package is to be asked of the
// repositories without looking at the system first.
func (e *env) available(pkg string) bool { return e.opts.has("available") || e.fromFile[pkg] != "" }

// plainName reports whether s, a pkgver or an architecture read from
// a file somebody gave, is made of what such names are made of:
// letters, digits, and ". _ + -" after the first character. That
// leaves out what means something to a shell, a terminal, a file
// system or the option parser of a tool.
func plainName(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case i > 0 && (c == '.' || c == '_' || c == '+' || c == '-'):
		default:
			return false
		}
	}
	return s != ""
}

// readWhole reads a package file to its end, as the unpacking of it
// does, and says why that cannot be done. The properties and the list
// of files are at the start, and tell nothing of what follows them.
func readWhole(file string) error {
	a, err := xbps.OpenArchive(file)
	if err != nil {
		return err
	}
	defer a.Close()
	props := false
	for {
		hdr, err := a.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		props = props || strings.TrimPrefix(hdr.Name, ".") == "/props.plist"
		if _, err := io.Copy(io.Discard, a); err != nil {
			return err
		}
	}
	if !props {
		return errors.New("it has no props.plist")
	}
	return nil
}

// buildOf is the build of a package file, as history.Pkg has it of an
// installed package: the hash of its list of files as XBPS writes the
// list beside the package database. Empty when the file cannot be
// read as a package.
func buildOf(file string) string {
	if st, err := os.Lstat(file); err != nil || !st.Mode().IsRegular() {
		return ""
	}
	// Read here and not with xbps.ArchiveFetchPlist, which complains
	// aloud: a cache has files that are no packages, and that one of
	// them is not this build is all there is to say.
	a, err := xbps.OpenArchive(file)
	if err != nil {
		return ""
	}
	defer a.Close()
	for {
		hdr, err := a.Next()
		if err != nil {
			return ""
		}
		if strings.TrimPrefix(hdr.Name, ".") != "/files.plist" {
			continue
		}
		// A list of files is small; one that is not is no list.
		b, err := io.ReadAll(io.LimitReader(a, 64<<20))
		if err != nil {
			return ""
		}
		d, err := plist.InternalizeDict(b)
		if err != nil {
			return ""
		}
		sum := sha256.Sum256(plist.Externalize(d))
		return hex.EncodeToString(sum[:])
	}
}

// repoHasInstalledBuild reports whether the repositories' package of
// pkgver is the very file the installed package of that version was
// unpacked from: then it is the build that is there now, and not
// another one the record asks for.
func repoHasInstalledBuild(h *xbps.Handle, pkgver string) bool {
	name, _ := xbps.PkgName(pkgver)
	inst := h.PkgdbGetPkg(name)
	if inst == nil || inst.Str("pkgver") != pkgver || inst.Str("filename-sha256") == "" {
		return false
	}
	d, _ := h.RpoolGetPkg(pkgver)
	return d != nil && d.Str("pkgver") == pkgver && d.Str("filename-sha256") == inst.Str("filename-sha256")
}
