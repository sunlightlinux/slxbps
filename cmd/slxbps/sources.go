package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// cachedPackage finds the binary package of pkgver in the cache.
func cachedPackage(h *xbps.Handle, pkgver string) string {
	for _, arch := range []string{h.Arch(), "noarch"} {
		p := filepath.Join(h.Cachedir, pkgver+"."+arch+".xbps")
		if st, err := os.Lstat(p); err == nil && st.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

// signedByTrustedKey reports whether file has, beside it, a signature
// made with the key of one of the configured repositories, that key
// being one the user has accepted. This is the check an installation
// from a remote repository makes; here it is made again, on a file
// that has been lying in the cache.
func signedByTrustedKey(h *xbps.Handle, file string) bool {
	if _, err := os.Stat(file + ".sig2"); err != nil {
		return false
	}
	digest, err := packageDigest(file)
	if err != nil {
		return false
	}
	ok := false
	h.RpoolForeach(func(r *xbps.Repo, done *bool) int {
		if r.IsSigned && r.VerifySignature(file+".sig2", &digest) {
			ok = true
			*done = true
		}
		return 0
	})
	return ok
}

// cacheRepository makes a repository of package files of the cache
// and of those slxbps kept, for xbps-install to install them from. A
// repository of a directory is not verified by XBPS: what is in it is
// what gets installed. A file of the cache that root alone may change
// is linked to, as a kept file is (they are root's, under
// var/db/slxbps). One another user may change (a -c DIR of a user's,
// say) is copied, and the signature of the copy checked again: that
// user cannot put another file in its place, nor take its signature
// away, between the check and the installation. With --unverified no
// signature is asked of the cache.
func cacheRepository(e *env, fromCache, fromKept []string) (string, error) {
	h, err := e.handle()
	if err != nil {
		return "", err
	}
	state := filepath.Join(h.Rootdir, statePath)
	if err := os.MkdirAll(state, 0o755); err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(state, runName(tempRepoPrefix))
	if err != nil {
		return "", err
	}
	e.tempRepos = append(e.tempRepos, dir)
	var files []string
	add := func(f string, copied bool) error {
		// A kept file of a build set aside goes by the plain name
		// of its version, which is what XBPS looks for.
		name := filepath.Base(f)
		if pkgver, arch, ok := keptName(name); ok {
			name = pkgver + "." + arch + ".xbps"
		}
		dest := filepath.Join(dir, name)
		files = append(files, dest)
		if !copied {
			return os.Symlink(f, dest)
		}
		// What was found out of the file was of another one, if it was
		// changed since: the copy is asked again.
		if err := copyAs(dir, f, dest, openPackage); err != nil {
			return err
		}
		if e.opts.has("unverified") {
			if err := readWhole(dest); err != nil {
				return fmt.Errorf("%s: it cannot be read any more: it was changed while it was used", f)
			}
			return nil
		}
		if err := copyAs(dir, f+".sig2", dest+".sig2", openPackage); err != nil {
			return fmt.Errorf("%s: its signature is gone: it was changed while it was used", f)
		}
		if !signedByTrustedKey(h, dest) {
			return fmt.Errorf("%s: its signature does not stand any more: it was changed while it was used", f)
		}
		return nil
	}
	for _, f := range fromCache {
		if err := add(f, rootsAlone(f) != nil); err != nil {
			return dir, err
		}
	}
	for _, f := range fromKept {
		if err := add(f, false); err != nil {
			return dir, err
		}
	}
	return dir, indexFiles(e, files)
}

// indexFiles makes the index of a repository of package files, which
// are in its directory.
func indexFiles(e *env, files []string) error {
	if out, rv := e.capture("xbps-rindex", append(e.toolArgs("xbps-rindex", "-a", "--"), files...)); rv != 0 {
		return fmt.Errorf("xbps-rindex failed with %d: %s", rv, strings.TrimSpace(e.hide(out)))
	}
	return nil
}

// noRepository says why the repository of package files was not made, and
// gives the status for that. A signal that ended the tool is no fault of
// the files, and nothing is said of it.
func (e *env) noRepository(err error) int {
	if rv := stoppedStatus(); rv != exitOK {
		return rv
	}
	e.errorf("%v", err)
	return exitFailure
}

// copyAs copies the file at path, opened by open, to dest, through a new
// file of dir.
func copyAs(dir, path, dest string, open func(string) (*os.File, error)) error {
	tmp, err := copyOpened(dir, path, open)
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, dest); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// linkPrefix begins the names of the directories of linkRepository, as
// runName has them.
const linkPrefix = "slxbps-repo-"

// linkRepository makes a repository in a new directory: links, each a
// name and the package file it points to, indexed by xbps-rindex. The
// directory is returned with an error too, where there is one to
// remove.
func linkRepository(e *env, named [][2]string) (string, error) {
	dir, err := tempDir(runName(linkPrefix))
	if err != nil {
		return "", err
	}
	removeLeft(filepath.Dir(dir), linkPrefix)
	e.tempRepos = append(e.tempRepos, dir)
	var links []string
	for _, n := range named {
		l := filepath.Join(dir, n[0])
		if err := os.Symlink(n[1], l); err != nil {
			return dir, err
		}
		links = append(links, l)
	}
	return dir, indexFiles(e, links)
}

// sources says where versions to install come from: package files of
// the cache and files slxbps kept, to be given to xbps-install as a
// repository; what is in neither list and not missing, unsigned or
// damaged comes from the repositories.
type sources struct {
	fromCache, fromKept []string // files
	missing, unsigned   []string // pkgvers
	damaged             []string // files that cannot be read, and why
}

// findSources looks for each of pkgvers: in the repositories, if they
// have exactly it, else in the cache and among the kept files. builds
// has the build wanted of a pkgver, where that is known. leaving says
// that the versions installed now are being left: a repository whose
// package is the file an installed version came from then has the
// build that is there, and not another one that is wanted.
func findSources(e *env, h *xbps.Handle, pkgvers []string, builds map[string]string, leaving bool) sources {
	var src sources
	for _, pkgver := range pkgvers {
		// Where the build of the version is known, a file of another
		// build is not that version: it is as if it were not there. A
		// file that is the build is taken before the repositories,
		// whose package of that version cannot be looked into from
		// here and may be another build.
		build := builds[pkgver]
		// Nor is one that cannot be read to its end, which would be
		// unpacked in part: a signature that stands is over all of it.
		file := cachedPackage(h, pkgver)
		signed := file != "" && signedByTrustedKey(h, file)
		if file != "" && (!signed && damaged(file) || build != "" && buildOf(file) != build) {
			file = ""
		}
		kept := keptPackage(h, pkgver, build)
		known := build != "" && (kept != "" || (file != "" && (e.opts.has("unverified") || signed)))
		if !known && !(leaving && build != "" && repoHasInstalledBuild(h, pkgver, build)) {
			out, rv := e.capture("xbps-query", e.toolArgs("xbps-query", "-R", "-p", "pkgver", "--", pkgver))
			if rv == 0 && strings.TrimSpace(out) == pkgver {
				continue
			}
		}
		// What is signed comes first. A file slxbps kept is the one
		// that was installed, on the word of whoever gave it, and is
		// taken on that word again: before a cached package that
		// nothing vouches for.
		switch {
		case file != "" && signed:
			src.fromCache = append(src.fromCache, file)
		case kept != "":
			src.fromKept = append(src.fromKept, kept)
		case file == "":
			if bad := damagedFiles(h, pkgver); len(bad) > 0 {
				src.damaged = append(src.damaged, bad...)
			} else {
				src.missing = append(src.missing, pkgver)
			}
		case !e.opts.has("unverified"):
			src.unsigned = append(src.unsigned, pkgver)
		default:
			src.fromCache = append(src.fromCache, file)
		}
	}
	return src
}

// refuseDamaged says which files have the name of a version that is
// nowhere else, and cannot be read.
func (src sources) refuseDamaged(e *env) int {
	e.errorf("these package files are damaged or were changed, or are not for you to read:\n  %s\n"+
		"Nothing was changed. --unverified does not install them either.", strings.Join(src.damaged, "\n  "))
	return exitFailure
}

// refuseUnsigned says which versions are only in the cache, and there
// without a signature that stands.
func (src sources) refuseUnsigned(e *env) int {
	e.errorf("these cached packages have no signature by a repository key you trust:\n  %s\n"+
		"Nothing was changed. --unverified installs them as they are.", strings.Join(src.unsigned, "\n  "))
	return exitFailure
}

// sayAvailable says, for a dry run, where each of the n versions looked
// for comes from.
func (src sources) sayAvailable(e *env, n int) {
	e.printf("Every version is available: %d from the cache, %d from the repositories",
		len(src.fromCache), n-len(src.fromCache)-len(src.fromKept))
	if len(src.fromKept) > 0 {
		e.printf(", %d from the package files slxbps kept", len(src.fromKept))
	}
	e.printf(".\n")
}

// installArgs are the arguments of the xbps-install that puts pkgvers
// there, over what is installed: from the repositories, and from one
// made of the files of the cache and of those kept, which clean
// removes. clean is to be called whatever the status is.
func (src sources) installArgs(e *env, pkgvers []string) (args []string, clean func(), rv int) {
	args, clean = e.toolArgs("xbps-install", "-f"), func() {}
	if len(src.fromCache)+len(src.fromKept) > 0 {
		repo, err := cacheRepository(e, src.fromCache, src.fromKept)
		if repo != "" {
			clean = func() { os.RemoveAll(repo) }
		}
		if err != nil {
			return nil, clean, e.noRepository(err)
		}
		args = append(args, "--repository="+repo)
	}
	return append(append(args, "--"), pkgvers...), clean, exitOK
}
