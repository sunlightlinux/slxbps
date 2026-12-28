// xbps-remove removes packages, orphans and outdated files of the
// package cache. Port of bin/xbps-remove.
package main

import (
	"fmt"
	"os"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/internal/ccrash"
	"github.com/sunlightlinux/slxbps/internal/cstdio"
	"github.com/sunlightlinux/slxbps/internal/csyslog"
	"github.com/sunlightlinux/slxbps/internal/getopt"
	"github.com/sunlightlinux/slxbps/internal/term"
	"github.com/sunlightlinux/slxbps/internal/txn"
	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

func usage(fail bool) {
	fmt.Fprint(cstdio.Out,
		"Usage: xbps-remove [OPTIONS] [PKGNAME...]\n\n"+
			"OPTIONS\n"+
			" -C, --config <dir>        Path to confdir (xbps.d)\n"+
			" -c, --cachedir <dir>      Path to cachedir\n"+
			" -d, --debug               Debug mode shown to stderr\n"+
			" -F, --force-revdeps       Force package removal even with revdeps or\n"+
			"                           unresolved shared libraries\n"+
			" -f, --force               Force package files removal\n"+
			" -h, --help                Show usage\n"+
			" -n, --dry-run             Dry-run mode\n"+
			" -O, --clean-cache         Remove outdated packages from the cache\n"+
			"                           If specified twice, also remove uninstalled packages\n"+
			" -o, --remove-orphans      Remove package orphans\n"+
			" -R, --recursive           Recursively remove dependencies\n"+
			" -r, --rootdir <dir>       Full path to rootdir\n"+
			" -v, --verbose             Verbose messages\n"+
			" -y, --yes                 Assume yes to all questions\n"+
			" -V, --version             Show XBPS version\n")
	if fail {
		cstdio.Exit(1)
	}
	cstdio.Exit(0)
}

const tag = "xbps-remove"

// stateCb is state_cb_rm().
func stateCb(h *xbps.Handle) func(xbps.StateCbData) int {
	return func(d xbps.StateCbData) int {
		slog := h.Flags&xbps.FlagDisableSyslog == 0
		switch d.State {
		case xbps.CbStateRemove:
			cstdio.Printf("Removing `%s' ...\n", d.Arg)
		case xbps.CbStateRemoveFile, xbps.CbStateRemoveFileObsolete:
			if h.Flags&xbps.FlagVerbose != 0 {
				cstdio.Printf("%s\n", d.Desc)
			}
		case xbps.CbStateRemoveDone:
			cstdio.Printf("Removed `%s' successfully.\n", d.Arg)
			if slog {
				csyslog.Notice(tag, fmt.Sprintf("Removed `%s' successfully (rootdir: %s).", d.Arg, h.Rootdir))
			}
		case xbps.CbStateRemoveFail:
			xbps.Errorf("%s\n", d.Desc)
			if slog {
				csyslog.Err(tag, d.Desc)
			}
		case xbps.CbStateRemoveFileFail, xbps.CbStateRemoveFileHashFail, xbps.CbStateRemoveFileObsoleteFail:
			// Not errors: a directory that is not empty or is a
			// mount point, a file that is not there.
			switch syscall.Errno(d.Err) {
			case syscall.ENOTEMPTY, syscall.EBUSY, syscall.ENOENT:
				return 0
			}
			xbps.Errorf("%s\n", d.Desc)
			if slog {
				csyslog.Err(tag, d.Desc)
			}
		case xbps.CbStateAltgroupAdded, xbps.CbStateAltgroupRemoved, xbps.CbStateAltgroupSwitched,
			xbps.CbStateAltgroupLinkAdded, xbps.CbStateAltgroupLinkRemoved:
			if d.Desc != "" {
				cstdio.Printf("%s\n", d.Desc)
				if slog {
					csyslog.Notice(tag, d.Desc)
				}
			}
		}
		return 0
	}
}

// binpkgParse is binpkg_parse(): "name-1.0_1.x86_64.xbps" is the
// package version and the architecture.
func binpkgParse(path string) (pkgver, arch string, ok bool) {
	// The last five bytes go, whatever they are after the last dot.
	buf := path[:len(path)-len(".xbps")]
	dot := strings.LastIndexByte(buf, '.')
	if dot <= 0 {
		return "", "", false
	}
	pkgver, arch = buf[:dot], buf[dot+1:]
	if _, ok := xbps.PkgVersion(pkgver); !ok {
		return "", "", false
	}
	return pkgver, arch, true
}

// cleaner is cleaner_cb(): remove a binary package of the cache that
// no repository has any more, or with uninstalled that is not
// installed, or that is not the file its record says.
func cleaner(h *xbps.Handle, binpkg string, uninstalled, dry bool) {
	binpkgver, binpkgarch, ok := binpkgParse(binpkg)
	if !ok {
		xbps.Errorf("Binary package filename: %s: %s\n", binpkg, xbps.Strerror(syscall.EINVAL))
		return
	}
	arch := h.TargetArch
	if arch == "" {
		arch = h.NativeArch
	}
	if binpkgarch != arch && binpkgarch != "noarch" {
		xbps.Dbgf("%s: ignoring binpkg with unmatched arch\n", binpkg)
		return
	}
	var pkgd *plist.Dict
	if uninstalled {
		pkgd = h.PkgdbGetPkg(binpkgver)
	} else {
		pkgd, _ = h.RpoolGetPkg(binpkgver)
	}
	if pkgd != nil {
		switch r := xbps.FileSHA256Check(binpkg, pkgd.Str("filename-sha256")); r {
		case 0:
			return
		case syscall.ERANGE:
		default:
			xbps.Errorf("Failed to checksum `%s': %s\n", binpkg, xbps.Strerror(r))
			return
		}
	}
	if err := error(nil); !dry {
		if err = syscall.Unlink(binpkg); err != nil {
			xbps.Errorf("Failed to remove `%s': %s\n", binpkg, xbps.Strerror(err.(syscall.Errno)))
		}
		if err == nil {
			cstdio.Printf("Removed %s from cachedir (obsolete)\n", binpkg)
		}
		for _, sig := range []string{binpkg + ".sig", binpkg + ".sig2"} {
			if err := syscall.Unlink(sig); err != nil && err != syscall.ENOENT {
				xbps.Errorf("Failed to remove `%s': %s\n", sig, xbps.Strerror(err.(syscall.Errno)))
			}
		}
		return
	}
	cstdio.Printf("Removed %s from cachedir (obsolete)\n", binpkg)
}

// cleanCachedir is clean_cachedir(). Upstream hands the files to
// several threads; here they are taken one by one, in the order the
// directory lists them.
//
// Nothing is removed over a package database that cannot be read: with
// uninstalled every file would be of a package that is not installed.
func cleanCachedir(h *xbps.Handle, uninstalled, drun bool) int {
	h.PkgdbGetPkg("foo")
	if h.PkgdbErrno() != 0 {
		return -1
	}
	if err := os.Chdir(h.Cachedir); err != nil {
		return -1
	}
	dir, err := os.Open(h.Cachedir)
	if err != nil {
		return 0
	}
	entries, _ := dir.Readdirnames(-1)
	dir.Close()
	var names []string
	for _, name := range entries {
		dot := strings.LastIndexByte(name, '.')
		if dot < 0 {
			continue
		}
		if name[dot:] != ".xbps" {
			xbps.Dbgf("ignoring unknown file: %s\n", name)
			continue
		}
		names = append(names, name)
	}
	if len(names) > 0 && !uninstalled && !indexesKnown(h) {
		return -1
	}
	for _, name := range names {
		cleaner(h, name, uninstalled, drun)
	}
	return 0
}

// indexesKnown says whether it is known what every repository has, and
// names those of which it is not: a remote one that was never synced,
// and any whose index is there and cannot be read. The pool drops them
// from its list, and the cached packages they have would be of none. A
// local repository without an index is an empty one, as upstream: the
// configuration can name directories that are built into later.
func indexesKnown(h *xbps.Handle) bool {
	uris := append([]string{}, h.Repositories...)
	h.RpoolForeach(func(*xbps.Repo, *bool) int { return 0 })
	known := true
	for _, uri := range uris {
		if h.RpoolGetRepo(uri) != nil {
			continue
		}
		if !xbps.IsRemote(uri) {
			if _, err := os.Stat(uri + "/" + h.Arch() + "-repodata"); os.IsNotExist(err) {
				continue
			}
		}
		xbps.Errorf("%s: the index of this repository is missing or cannot be read, not cleaning the cache\n", uri)
		known = false
	}
	return known
}

func main() {
	ccrash.LikeC()
	p := getopt.New(os.Args, txn.RemoveOptions.Short, txn.RemoveOptions.Long)
	var h xbps.Handle
	yes, drun, recursive, orphans := false, false, false, false
	cleanCache := 0
	for {
		c, arg := p.Next()
		if c == -1 {
			break
		}
		switch c {
		case 'C':
			h.Confdir = arg
		case 'c':
			h.Cachedir = arg
		case 'd':
			h.Flags |= xbps.FlagDebug
		case 'F':
			h.Flags |= xbps.FlagForceRemoveRevdeps
		case 'f':
			h.Flags |= xbps.FlagForceRemoveFiles
		case 'h':
			usage(false)
		case 'n':
			drun = true
		case 'O':
			cleanCache++
		case 'o':
			orphans = true
		case 'R':
			recursive = true
		case 'r':
			h.Rootdir = arg
		case 'v':
			h.Flags |= xbps.FlagVerbose
		case 'V':
			cstdio.Printf("%s\n", xbps.Relver())
			cstdio.Exit(0)
		case 'y':
			yes = true
		default:
			usage(true)
		}
	}
	args := p.Args()
	if cleanCache == 0 && !orphans && len(args) == 0 {
		usage(true)
	}
	h.StateCb = stateCb(&h)
	if rv := h.Init(); rv != 0 {
		xbps.Errorf("Failed to initialize libxbps: %s\n", xbps.Strerror(rv))
		cstdio.Exit(1)
	}
	maxcols := term.MaxCols()

	if cleanCache > 0 {
		if cleanCachedir(&h, cleanCache > 1, drun) != 0 {
			h.End()
			cstdio.Exit(1)
		}
		if !orphans {
			cstdio.Exit(0)
		}
	}
	if !drun && h.PkgdbLock() != nil {
		h.End()
		cstdio.Exit(1)
	}
	if orphans {
		if rv := h.TransactionAutoremovePkgs(); rv != 0 {
			h.End()
			if rv != int(syscall.ENOENT) {
				xbps.Errorf("Failed to queue package orphans: %s\n", xbps.Strerror(syscall.Errno(rv)))
				cstdio.Exit(1)
			}
			cstdio.Exit(0)
		}
	}
	rv := 0
	missing := 0
	for _, pkg := range args {
		// remove_pkg()
		rv = h.TransactionRemovePkg(pkg, recursive)
		switch syscall.Errno(rv) {
		case 0:
		case syscall.ENOENT:
			cstdio.Printf("Package `%s' is not currently installed.\n", pkg)
			missing++
		case syscall.EEXIST:
			h.End()
			cstdio.Exit(rv)
		default:
			xbps.Errorf("Failed to queue `%s' for removing: %s\n", pkg, xbps.Strerror(syscall.Errno(rv)))
			h.End()
			cstdio.Exit(rv)
		}
	}
	if orphans || (len(args) > 0 && missing != len(args)) {
		rv = txn.Exec(&h, maxcols, yes, drun)
	}
	h.End()
	cstdio.Exit(rv)
}
