package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// keptPath is where, under the root directory, slxbps keeps the
// package files it installed: no repository has them, and without
// them the history could not go back to their versions. They are
// beside the history, which is what they are for, and out of the
// cache, where XBPS expects only what it downloaded.
const keptPath = "var/db/slxbps/files"

func keptDir(h *xbps.Handle) string { return filepath.Join(h.Rootdir, keptPath) }

// keptPackage finds the kept file of pkgver.
func keptPackage(h *xbps.Handle, pkgver string) string {
	for _, arch := range []string{h.Arch(), "noarch"} {
		p := filepath.Join(keptDir(h), pkgver+"."+arch+".xbps")
		if st, err := os.Lstat(p); err == nil && st.Mode().IsRegular() {
			return p
		}
	}
	return ""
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
	out, err := os.CreateTemp(dir, ".new-*")
	if err != nil {
		return "", err
	}
	_, err = io.Copy(out, in)
	if err == nil {
		mode := os.FileMode(0o600)
		if fi, serr := in.Stat(); serr == nil && fi.Mode().Perm()&0o004 != 0 {
			mode = 0o644
		}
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
		path, err := filepath.Abs(o)
		if err != nil {
			e.errorf("%v", err)
			return nil, nil, exitFailure
		}
		if fi, err := os.Stat(path); err != nil {
			e.errorf("%v", err)
			return nil, nil, exitFailure
		} else if !fi.Mode().IsRegular() {
			e.errorf("%s is not a file", o)
			return nil, nil, exitFailure
		}
		props, err := xbps.ArchiveFetchPlist(path, "/props.plist")
		if err != nil {
			e.errorf("%s is not a package of XBPS", o)
			return nil, nil, exitFailure
		}
		pkgver, arch := props.Str("pkgver"), props.Str("architecture")
		name, ok := xbps.PkgName(pkgver)
		// Both become part of a file name, and are printed.
		if !ok || !plainName(pkgver) || !plainName(arch) {
			e.errorf("%s: its properties do not name a package", o)
			return nil, nil, exitFailure
		}
		if arch != h.Arch() && arch != "noarch" {
			e.errorf("%s is a package for %s; this system is %s", o, arch, h.Arch())
			return nil, nil, exitFailure
		}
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
