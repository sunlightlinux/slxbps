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
	ents, _ := os.ReadDir(dir)
	for _, de := range ents {
		if strings.HasPrefix(de.Name(), ".new-") && de.Type().IsRegular() {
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
