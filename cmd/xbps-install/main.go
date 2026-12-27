// xbps-install installs and updates packages, and synchronises the
// repository indexes. Port of bin/xbps-install.
package main

import (
	"fmt"
	"os"
	"syscall"

	"github.com/sunlightlinux/slxbps/internal/ccrash"
	"github.com/sunlightlinux/slxbps/internal/cstdio"
	"github.com/sunlightlinux/slxbps/internal/csyslog"
	"github.com/sunlightlinux/slxbps/internal/fetchcb"
	"github.com/sunlightlinux/slxbps/internal/getopt"
	"github.com/sunlightlinux/slxbps/internal/term"
	"github.com/sunlightlinux/slxbps/internal/txn"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

func usage(fail bool) {
	fmt.Fprint(cstdio.Out,
		"Usage: xbps-install [OPTIONS] [PKGNAME...]\n\n"+
			"OPTIONS\n"+
			" -A, --automatic             Set automatic installation mode\n"+
			" -C, --config <dir>          Path to confdir (xbps.d)\n"+
			" -c, --cachedir <dir>        Path to cachedir\n"+
			" -d, --debug                 Debug mode shown to stderr\n"+
			" -D, --download-only         Download packages and check integrity, nothing else\n"+
			" -f, --force                 Force package re-installation\n"+
			"                             If specified twice, all files will be overwritten.\n"+
			" -h, --help                  Show usage\n"+
			" -i, --ignore-conf-repos     Ignore repositories defined in xbps.d\n"+
			" -I, --ignore-file-conflicts Ignore detected file conflicts\n"+
			" -U, --unpack-only           Unpack packages in transaction, do not configure them\n"+
			" -M, --memory-sync           Remote repository data is fetched and stored\n"+
			"                             in memory, ignoring on-disk repodata archives\n"+
			" -n, --dry-run               Dry-run mode\n"+
			" -R, --repository <url>      Add repository to the top of the list\n"+
			"                             This option can be specified multiple times\n"+
			" -r, --rootdir <dir>         Full path to rootdir\n"+
			"     --reproducible          Enable reproducible mode in pkgdb\n"+
			"     --staging               Enable use of staged packages\n"+
			" -S, --sync                  Sync remote repository index\n"+
			" -u, --update                Update target package(s)\n"+
			" -v, --verbose               Verbose messages\n"+
			" -y, --yes                   Assume yes to all questions\n"+
			" -V, --version               Show XBPS version\n")
	if fail {
		cstdio.Exit(1)
	}
	cstdio.Exit(0)
}

const tag = "xbps-install"

// stateCb is state_cb(): what the library does, on stdout; failures on
// stderr; what changed the system, to the system log as well.
func stateCb(h *xbps.Handle) func(xbps.StateCbData) int {
	return func(d xbps.StateCbData) int {
		slog := h.Flags&xbps.FlagDisableSyslog == 0
		verbose := h.Flags&xbps.FlagVerbose != 0
		switch d.State {
		case xbps.CbStateTransDownload:
			cstdio.Printf("\n[*] Downloading packages\n")
		case xbps.CbStateTransVerify:
			cstdio.Printf("\n[*] Verifying package integrity\n")
		case xbps.CbStateTransFiles:
			cstdio.Printf("\n[*] Collecting package files\n")
		case xbps.CbStateTransRun:
			cstdio.Printf("\n[*] Unpacking packages\n")
		case xbps.CbStateTransConfigure:
			cstdio.Printf("\n[*] Configuring unpacked packages\n")
		case xbps.CbStatePkgdb:
			cstdio.Printf("[*] pkgdb upgrade in progress, please wait...\n")
		case xbps.CbStateReposync:
			cstdio.Printf("[*] Updating repository `%s' ...\n", d.Arg)
		case xbps.CbStateTransAddpkg:
			if verbose {
				cstdio.Printf("%s\n", d.Desc)
			}
		case xbps.CbStateVerify, xbps.CbStateFiles, xbps.CbStateUnpackFilePreserved:
			cstdio.Printf("%s\n", d.Desc)
		case xbps.CbStateConfigFile:
			if d.Desc != "" {
				cstdio.Printf("%s\n", d.Desc)
			}
		case xbps.CbStateRemove:
			cstdio.Printf("%s: removing ...\n", d.Arg)
		case xbps.CbStateConfigure:
			cstdio.Printf("%s: configuring ...\n", d.Arg)
		case xbps.CbStateUnpack:
			cstdio.Printf("%s: unpacking ...\n", d.Arg)
		case xbps.CbStateConfigureDone, xbps.CbStateInstall, xbps.CbStateDownload:
		case xbps.CbStateUpdate:
			pkgname, _ := xbps.PkgName(d.Arg)
			newver, _ := xbps.PkgVersion(d.Arg)
			instver := h.PkgdbGetPkg(pkgname).Str("pkgver")
			cstdio.Printf("%s: updating to %s ...\n", instver, newver)
			if slog {
				csyslog.Notice(tag, fmt.Sprintf("%s: updating to %s ... (rootdir: %s)\n", instver, newver, h.Rootdir))
			}
		case xbps.CbStateRemoveFile, xbps.CbStateRemoveFileObsolete:
			cstdio.Printf("%s\n", d.Desc)
			if !verbose {
				// The next line overwrites it.
				cstdio.Printf("\033[1A\033[K")
			}
		case xbps.CbStateInstallDone:
			cstdio.Printf("%s: installed successfully.\n", d.Arg)
			if slog {
				csyslog.Notice(tag, fmt.Sprintf("Installed `%s' successfully (rootdir: %s).", d.Arg, h.Rootdir))
			}
		case xbps.CbStateUpdateDone:
			cstdio.Printf("%s: updated successfully.\n", d.Arg)
			if slog {
				csyslog.Notice(tag, fmt.Sprintf("Updated `%s' successfully (rootdir: %s).", d.Arg, h.Rootdir))
			}
		case xbps.CbStateRemoveDone:
			cstdio.Printf("%s: removed successfully.\n", d.Arg)
			if slog {
				csyslog.Notice(tag, fmt.Sprintf("Removed `%s' successfully (rootdir: %s).", d.Arg, h.Rootdir))
			}
		case xbps.CbStatePkgdbDone:
			cstdio.Printf("The pkgdb file has been upgraded successfully, please reexec the command again.\n")
		case xbps.CbStateRepoKeyImport:
			cstdio.Printf("%s\n", d.Desc)
			cstdio.Printf("Fingerprint: %s\n", d.Arg)
			if txn.Yesno("Do you want to import this public key?") {
				return 1
			}
		case xbps.CbStateTransFail, xbps.CbStateUnpackFail, xbps.CbStateUpdateFail, xbps.CbStateConfigureFail,
			xbps.CbStateRemoveFail, xbps.CbStateVerifyFail, xbps.CbStateFilesFail, xbps.CbStateDownloadFail,
			xbps.CbStateReposyncFail, xbps.CbStateConfigFileFail:
			xbps.Errorf("%s\n", d.Desc)
			if slog {
				csyslog.Err(tag, d.Desc)
			}
		case xbps.CbStateRemoveFileFail, xbps.CbStateRemoveFileHashFail, xbps.CbStateRemoveFileObsoleteFail:
			// A directory that is not empty, or is a mount point,
			// stays, and that is not an error.
			if d.Err == int(syscall.ENOTEMPTY) || d.Err == int(syscall.EBUSY) {
				return 0
			}
			xbps.Errorf("%s\n", d.Desc)
			if slog {
				csyslog.Err(tag, d.Desc)
			}
		default:
			if d.Desc != "" {
				cstdio.Printf("%s\n", d.Desc)
			} else {
				xbps.Dbgf("%s: unknown state %d\n", d.Arg, d.State)
			}
		}
		return 0
	}
}

const xbpsMustUpdate = "The 'xbps' package must be updated, please run `xbps-install -u xbps`\n"

// distUpgrade is dist_upgrade().
func distUpgrade(h *xbps.Handle, cols int, yes, drun bool) int {
	rv := h.TransactionUpdatePackages()
	switch syscall.Errno(rv) {
	case 0:
	case syscall.ENOENT:
		xbps.Errorf("No packages currently registered.\n")
		return 0
	case syscall.EBUSY:
		if !drun {
			xbps.Errorf(xbpsMustUpdate)
			return rv
		}
	case syscall.EEXIST:
		return 0
	case syscall.ENOTSUP:
		xbps.Errorf("No repositories currently registered!\n")
		return rv
	default:
		xbps.Errorf("Unexpected error: %s\n", xbps.Strerror(syscall.Errno(rv)))
		return -1
	}
	return txn.Exec(h, cols, yes, drun)
}

// installNewPkg is install_new_pkg().
func installNewPkg(h *xbps.Handle, pkg string, force bool) int {
	rv := h.TransactionInstallPkg(pkg, force)
	switch syscall.Errno(rv) {
	case 0:
	case syscall.EEXIST:
		xbps.Errorf("Package `%s' already installed.\n", pkg)
	case syscall.ENOENT:
		xbps.Errorf("Package '%s' not found in repository pool.\n", pkg)
	case syscall.ENOTSUP:
		xbps.Errorf("No repositories currently registered!\n")
	case syscall.ENXIO:
		xbps.Errorf("Package `%s' contains invalid dependencies, exiting.\n", pkg)
	case syscall.EBUSY:
		xbps.Errorf(xbpsMustUpdate)
	default:
		xbps.Errorf("Unexpected error: %s\n", xbps.Strerror(syscall.Errno(rv)))
		rv = -1
	}
	return rv
}

// updatePkg is update_pkg().
func updatePkg(h *xbps.Handle, pkg string, force bool) int {
	rv := h.TransactionUpdatePkg(pkg, force)
	switch syscall.Errno(rv) {
	case 0:
	case syscall.EEXIST:
		fmt.Fprintf(xbps.Stderr, "Package '%s' is up to date.\n", pkg)
	case syscall.ENOENT:
		xbps.Errorf("Package '%s' not found in repository pool.\n", pkg)
	case syscall.ENODEV:
		xbps.Errorf("Package '%s' not installed.\n", pkg)
	case syscall.ENOTSUP:
		xbps.Errorf("No repositories currently registered!\n")
	case syscall.ENXIO:
		xbps.Errorf("Package `%s' contains invalid dependencies, exiting.\n", pkg)
	case syscall.EBUSY:
		xbps.Errorf(xbpsMustUpdate)
	default:
		xbps.Errorf("Unexpected error: %s\n", xbps.Strerror(syscall.Errno(rv)))
		return -1
	}
	return rv
}

func main() {
	ccrash.LikeC()
	p := getopt.New(os.Args, "AC:c:DdfhIiMnR:r:SuUVvy", []getopt.Option{
		{Name: "automatic", Val: 'A'},
		{Name: "config", HasArg: true, Val: 'C'},
		{Name: "cachedir", HasArg: true, Val: 'c'},
		{Name: "debug", Val: 'd'},
		{Name: "download-only", Val: 'D'},
		{Name: "force", Val: 'f'},
		{Name: "help", Val: 'h'},
		{Name: "ignore-conf-repos", Val: 'i'},
		{Name: "ignore-file-conflicts", Val: 'I'},
		{Name: "memory-sync", Val: 'M'},
		{Name: "dry-run", Val: 'n'},
		{Name: "repository", HasArg: true, Val: 'R'},
		{Name: "rootdir", HasArg: true, Val: 'r'},
		{Name: "sync", Val: 'S'},
		{Name: "unpack-only", Val: 'U'},
		{Name: "update", Val: 'u'},
		{Name: "verbose", Val: 'v'},
		{Name: "version", Val: 'V'},
		{Name: "yes", Val: 'y'},
		{Name: "reproducible", Val: 1},
		{Name: "staging", Val: 2},
	})
	var h xbps.Handle
	syncf, yes, force, drun, update := false, false, false, false, false
	fflag := 0
	for {
		c, arg := p.Next()
		if c == -1 {
			break
		}
		switch c {
		case 1:
			h.Flags |= xbps.FlagInstallRepro
		case 2:
			h.Flags |= xbps.FlagUseStage
		case 'A':
			h.Flags |= xbps.FlagInstallAuto
		case 'C':
			h.Confdir = arg
		case 'c':
			h.Cachedir = arg
		case 'd':
			h.Flags |= xbps.FlagDebug
		case 'D':
			h.Flags |= xbps.FlagDownloadOnly
		case 'f':
			if fflag++; fflag > 1 {
				h.Flags |= xbps.FlagForceUnpack
			}
			force = true
		case 'h':
			usage(false)
		case 'I':
			h.Flags |= xbps.FlagIgnoreFileConflicts
		case 'i':
			h.Flags |= xbps.FlagIgnoreConfRepos
		case 'M':
			h.Flags |= xbps.FlagReposMemsync
		case 'n':
			drun = true
		case 'R':
			h.RepoStore(arg)
		case 'r':
			h.Rootdir = arg
		case 'S':
			syncf = true
		case 'U':
			h.Flags |= xbps.FlagUnpackOnly
		case 'u':
			update = true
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
	if !update && !syncf && len(args) == 0 {
		usage(true)
	}
	h.StateCb = stateCb(&h)
	xfer := fetchcb.Xferstat{Transd: h.Transd, Out: cstdio.Out, Flush: cstdio.Flush}
	h.FetchCb = xfer.Callback
	if h.Flags&xbps.FlagVerbose != 0 {
		// unpack_progress_cb()
		h.UnpackCb = func(d xbps.UnpackCbData) {
			if d.Entry == "" || d.EntryTotalCount <= 0 {
				return
			}
			conf := ""
			if d.EntryIsConf {
				conf = "configuration "
			}
			cstdio.Printf("%s: unpacked %sfile `%s' (%d bytes)\n", d.Pkgver, conf, d.Entry, d.EntrySize)
		}
	}
	if rv := h.Init(); rv != 0 {
		xbps.Errorf("Failed to initialize libxbps: %s\n", xbps.Strerror(rv))
		cstdio.Exit(1)
	}
	maxcols := term.MaxCols()

	// The indexes of the remote repositories, and the keys of the
	// ones not seen before.
	if syncf && !drun {
		if h.RpoolSync("") != 0 {
			h.End()
			cstdio.Exit(1)
		}
		rv := h.RpoolForeach(func(r *xbps.Repo, done *bool) int {
			rv := r.KeyImport()
			if rv != 0 {
				xbps.Errorf("Failed to import pubkey from %s: %s\n", r.URI, xbps.Strerror(rv))
			}
			return int(rv)
		})
		if rv != 0 {
			h.End()
			cstdio.Exit(1)
		}
	}
	if syncf && !update && len(args) == 0 {
		cstdio.Exit(0)
	}
	if h.Flags&xbps.FlagDownloadOnly == 0 && !drun {
		if h.PkgdbLock() != nil {
			h.End()
			cstdio.Exit(1)
		}
	}
	rv := 0
	if update && len(args) == 0 {
		rv = distUpgrade(&h, maxcols, yes, drun)
	} else {
		queue := installNewPkg
		if update {
			queue = updatePkg
		}
		// A package that is installed, or up to date, already is not
		// an error; when all are there is nothing to do.
		eexist := 0
		for _, pkg := range args {
			rv = queue(&h, pkg, force)
			if rv == int(syscall.EEXIST) {
				rv = 0
				eexist++
			} else if rv != 0 {
				h.End()
				cstdio.Exit(rv)
			}
		}
		if eexist != len(args) {
			rv = txn.Exec(&h, maxcols, yes, drun)
		}
	}
	h.End()
	cstdio.Exit(rv)
}
