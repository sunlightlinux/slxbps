// Package xbps is a Go port of libxbps, the library behind the XBPS
// package manager (https://github.com/void-linux/xbps).
//
// It reads and writes the same on-disk formats (package database,
// repository data, binary packages, xbps.d configuration) and is meant
// to behave the same, quirks included, because other programs parse the
// output of the tools built on it.
package xbps

import (
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/sunlightlinux/slxbps/internal/cpath"
	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// Compile-time defaults of the upstream build as Void Linux ships it
// (configure --prefix=/usr --sysconfdir=/etc).
const (
	// UpstreamVersion is the xbps release this port tracks.
	UpstreamVersion = "0.60.7"
	// APIVersion is XBPS_API_VERSION.
	APIVersion = "20250629"

	SysconfPath    = "/etc/xbps.d"       // XBPS_SYSCONF_PATH
	SysdefconfPath = "/usr/share/xbps.d" // XBPS_SYSDEFCONF_PATH
	MetaPath       = "var/db/xbps"       // XBPS_META_PATH
	CachePath      = "var/cache/xbps"    // XBPS_CACHE_PATH

	PkgdbFile     = "pkgdb-0.38.plist" // XBPS_PKGDB
	RepodataIndex = "index.plist"
	RepodataStage = "stage.plist"
	RepodataMeta  = "index-meta.plist"
)

// Revision identifies this implementation; it takes the place of the
// git revision in the version banner. Set at build time with
// -ldflags "-X github.com/sunlightlinux/slxbps/pkg/xbps.Revision=...".
var Revision = "slxbps-dev"

// Relver is XBPS_RELVER, the banner every tool prints for -V. Scripts
// (xbps-src among them) take the second field as the xbps version, so
// it carries the upstream version this port is compatible with.
func Relver() string {
	return "XBPS: " + UpstreamVersion + " API: " + APIVersion + " GIT: " + Revision
}

// Flags are the XBPS_FLAG_* bits of struct xbps_handle.
type Flags uint32

const (
	FlagVerbose             Flags = 0x00000001
	FlagForceConfigure      Flags = 0x00000002
	FlagForceRemoveFiles    Flags = 0x00000004
	FlagInstallAuto         Flags = 0x00000010
	FlagDebug               Flags = 0x00000020
	FlagForceUnpack         Flags = 0x00000040
	FlagDisableSyslog       Flags = 0x00000080
	FlagBestmatch           Flags = 0x00000100
	FlagIgnoreConfRepos     Flags = 0x00000200
	FlagReposMemsync        Flags = 0x00000400
	FlagForceRemoveRevdeps  Flags = 0x00000800
	FlagUnpackOnly          Flags = 0x00001000
	FlagDownloadOnly        Flags = 0x00002000
	FlagIgnoreFileConflicts Flags = 0x00004000
	FlagInstallRepro        Flags = 0x00008000
	FlagKeepConfig          Flags = 0x00010000
	FlagUseStage            Flags = 0x00020000
)

// Handle is struct xbps_handle: the state of one libxbps session.
// Fill in the exported path fields and Flags that the command line
// set, then call Init.
type Handle struct {
	// FetchCb, when set, is told the progress of every download.
	FetchCb func(FetchCbData)
	// StateCb, when set, is told what the library is doing and is asked
	// its questions; see setCbState.
	StateCb func(StateCbData) int
	// UnpackCb, when set, is told of every file unpacked from a
	// binary package.
	UnpackCb func(UnpackCbData)

	Rootdir    string
	Confdir    string
	Sysconfdir string
	Cachedir   string
	Metadir    string
	NativeArch string
	TargetArch string
	Flags      Flags

	// Repositories is the ordered repository list: command-line ones
	// first, then those from xbps.d.
	Repositories []string

	// Quiet keeps Init from saying which configuration file it cannot
	// read, for a caller that has it said already.
	Quiet bool

	PreservedFiles *plist.Array
	IgnoredPkgs    *plist.Array
	Noextract      *plist.Array

	vpkgd     *plist.Dict // pkgname -> {vpkgver -> provider}; conf + pkgdb
	vpkgdConf *plist.Dict // same, configuration only

	pkgdb        *plist.Dict
	pkgdbPlist   string
	pkgdbRevdeps *plist.Dict
	pkgdbRv      syscall.Errno // cached failure of the first load
	lockFile     *os.File

	rpool []*Repo
	// selfDeps has, for a run_depends array of the index that
	// repoDeps() took a dependency of a package on itself out of,
	// the array as the index had it.
	selfDeps map[*plist.Array]*plist.Array
	// downloadFn stands for downloadBinpkg() in tests.
	downloadFn func(*plist.Dict) int

	// transd is the transaction being put together and run: see
	// transaction.go.
	transd *plist.Dict
}

// Arch returns the architecture packages are selected for: the target
// architecture when cross-building, the native one otherwise.
func (h *Handle) Arch() string {
	if h.TargetArch != "" {
		return h.TargetArch
	}
	return h.NativeArch
}

// errno converts an error to the errno libxbps would have reported.
// Exit statuses of the tools are errno values, so this is visible.
func errno(err error) syscall.Errno {
	if err == nil {
		return 0
	}
	var e syscall.Errno
	for cur := err; cur != nil; {
		if en, ok := cur.(syscall.Errno); ok {
			return en
		}
		u, ok := cur.(interface{ Unwrap() error })
		if !ok {
			break
		}
		cur = u.Unwrap()
	}
	if os.IsNotExist(err) {
		return syscall.ENOENT
	}
	if os.IsPermission(err) {
		return syscall.EACCES
	}
	_ = e
	return syscall.EINVAL
}

// Errno exposes the errno mapping to the command-line tools.
func Errno(err error) syscall.Errno { return errno(err) }

// cleanDir cleans one of the directories of the handle, or reports that
// it is longer than struct xbps_handle has room for. Upstream's tools
// cut an absolute directory given with -C, -c or -r to 511 characters
// and use another one than was meant: that is refused here as well
// (doc/divergences.md).
func cleanDir(dir *string) bool {
	if len(*dir) >= maxPath {
		return false
	}
	*dir = PathClean(*dir)
	return true
}

// Init is xbps_init(): resolve the directories, read xbps.d and settle
// the architecture. It returns 0 or the errno upstream would return.
func (h *Handle) Init() syscall.Errno {
	if h.Flags&FlagDebug != 0 {
		Debug = true
	}
	if h.Flags&FlagVerbose != 0 {
		Verbose = true
	}
	Dbgf("%s\n", Relver())

	if h.Rootdir == "" {
		h.Rootdir = "/"
	} else if h.Rootdir[0] != '/' {
		cwd, err := os.Getwd()
		if err != nil {
			return syscall.ENOBUFS
		}
		h.Rootdir = PathPrepend(h.Rootdir, cwd)
	}
	if !cleanDir(&h.Rootdir) {
		return syscall.ENOBUFS
	}

	if h.Confdir == "" {
		h.Confdir = PathJoin(h.Rootdir, SysconfPath)
	} else if h.Confdir[0] != '/' {
		h.Confdir = PathPrepend(h.Confdir, h.Rootdir)
	}
	if !cleanDir(&h.Confdir) {
		return syscall.ENOBUFS
	}

	if h.Sysconfdir == "" {
		h.Sysconfdir = PathJoin(h.Rootdir, SysdefconfPath)
	}
	if !cleanDir(&h.Sysconfdir) {
		return syscall.ENOBUFS
	}

	h.vpkgd = plist.NewDict()
	h.vpkgdConf = plist.NewDict()

	if rv := h.confInit(); rv != 0 {
		return rv
	}

	// The target architecture comes from the environment only.
	h.TargetArch = os.Getenv("XBPS_TARGET_ARCH")
	// XBPS_ARCH overrides both uname(2) and the configuration.
	if a := os.Getenv("XBPS_ARCH"); a != "" {
		if len(a) >= maxArch {
			return syscall.ENOBUFS
		}
		h.NativeArch = a
	}
	if h.NativeArch == "" {
		var un unix.Utsname
		if err := unix.Uname(&un); err != nil {
			return syscall.ENOTSUP
		}
		h.NativeArch = unix.ByteSliceToString(un.Machine[:])
	}

	if h.Cachedir == "" {
		h.Cachedir = PathJoin(h.Rootdir, CachePath)
	} else if h.Cachedir[0] != '/' {
		h.Cachedir = PathPrepend(h.Cachedir, h.Rootdir)
	}
	if !cleanDir(&h.Cachedir) {
		return syscall.ENOBUFS
	}

	if h.Metadir == "" {
		h.Metadir = PathJoin(h.Rootdir, MetaPath)
	} else if h.Metadir[0] != '/' {
		h.Metadir = PathPrepend(h.Metadir, h.Rootdir)
	}
	if !cleanDir(&h.Metadir) {
		return syscall.ENOBUFS
	}

	if p, ok := os.LookupEnv("XBPS_SYSLOG"); ok {
		if strings.EqualFold(p, "true") {
			h.Flags &^= FlagDisableSyslog
		} else if strings.EqualFold(p, "false") {
			h.Flags |= FlagDisableSyslog
		}
	}
	// Upstream has these two the wrong way round (XBPS_STAGING=true
	// clears the flag, =false sets it). Kept: it is what deployed
	// systems do today.
	if p, ok := os.LookupEnv("XBPS_STAGING"); ok {
		if strings.EqualFold(p, "true") {
			h.Flags &^= FlagUseStage
		} else if strings.EqualFold(p, "false") {
			h.Flags |= FlagUseStage
		}
	}

	if Debug {
		for i, r := range h.Repositories {
			Dbgf("Repository[%d]=%s\n", i, r)
		}
	}
	return 0
}

// End is xbps_end(): release the package database lock.
func (h *Handle) End() {
	h.PkgdbUnlock()
	Dbgf("[pkgdb] released ok.\n")
}

// RepoStore is xbps_repo_store(): append a repository unless already
// listed. A relative local path is made absolute.
func (h *Handle) RepoStore(repo string) bool {
	if !IsRemote(repo) && repo != "" && repo[0] != '/' {
		if abs, err := cpath.Realpath(repo); err == nil {
			repo = abs
		} else {
			Dbgf("[repo] %s: realpath %s\n", "xbps_repo_store", repo)
		}
	}
	for _, r := range h.Repositories {
		if r == repo {
			Dbgf("[repo] `%s' already stored\n", repo)
			return false
		}
	}
	h.Repositories = append(h.Repositories, repo)
	Dbgf("[repo] `%s' stored successfully\n", repo)
	return true
}

// RepoRemove is xbps_repo_remove().
func (h *Handle) RepoRemove(repo string) bool {
	for i, r := range h.Repositories {
		if r == repo {
			h.Repositories = append(h.Repositories[:i], h.Repositories[i+1:]...)
			Dbgf("[repo] `%s' removed\n", repo)
			return true
		}
	}
	return false
}

// PkgArchMatch is xbps_pkg_arch_match(): a package fits when it is
// "noarch" or built for target (or, with no target given, for the
// handle's architecture).
func (h *Handle) PkgArchMatch(orig, target string) bool {
	if target == "" {
		target = h.Arch()
	}
	return orig == "noarch" || orig == target
}
