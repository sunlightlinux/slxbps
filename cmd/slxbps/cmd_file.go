package main

import (
	"io"
	"os"
	"path/filepath"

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
// kept, whatever happens to the file given. A file that cannot be
// copied is installed from where it is and not kept; that is said.
func keepFiles(e *env, files [][2]string) []keptFile {
	h, err := e.handle()
	if err != nil {
		return nil
	}
	dir := keptDir(h)
	var kept []keptFile
	for i, f := range files {
		tmp, err := copyInto(dir, f[1])
		if err != nil {
			e.errorf("%s is not kept for the history: %v", f[0], err)
			continue
		}
		pkgver, _, _ := cachedName(f[0])
		kept = append(kept, keptFile{pkgver, tmp, filepath.Join(dir, f[0])})
		files[i][1] = tmp
	}
	return kept
}

// copyInto copies the file at path into dir, under a new name that
// is returned, and syncs it.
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
		err = out.Chmod(0o644)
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

// settleKept gives the copies of the packages that are now installed
// their names. The others are removed by the caller.
func settleKept(e *env, kept []keptFile) {
	if len(kept) == 0 {
		return
	}
	cur, _, err := e.snapshot()
	if err != nil {
		return
	}
	installed := map[string]bool{}
	for _, p := range cur {
		installed[p.Pkgver] = true
	}
	for _, k := range kept {
		if !installed[k.pkgver] {
			continue
		}
		if err := os.Rename(k.tmp, k.final); err != nil {
			e.errorf("%s is not kept for the history: %v", filepath.Base(k.final), err)
		}
	}
}
