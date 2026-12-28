package xbps

import (
	"bufio"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/internal/fnmatch"
	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// Configuration parsing, ported from lib/conf.c.

type confKey int

const (
	keyError confKey = iota
	keyArchitecture
	keyBestmatching
	keyCachedir
	keyIgnorepkg
	keyInclude
	keyNoextract
	keyPreserve
	keyRepository
	keyRootdir
	keyStaging
	keySyslog
	keyVirtualpkg
	keyKeepconf
)

// confKeys must stay sorted: it is searched with bsearch semantics.
var confKeys = []struct {
	name string
	key  confKey
}{
	{"architecture", keyArchitecture},
	{"bestmatching", keyBestmatching},
	{"cachedir", keyCachedir},
	{"ignorepkg", keyIgnorepkg},
	{"include", keyInclude},
	{"keepconf", keyKeepconf},
	{"noextract", keyNoextract},
	{"preserve", keyPreserve},
	{"repository", keyRepository},
	{"rootdir", keyRootdir},
	{"staging", keyStaging},
	{"syslog", keySyslog},
	{"virtualpkg", keyVirtualpkg},
}

func isblank(c byte) bool { return c == ' ' || c == '\t' }

// lookupConfKey reproduces upstream's bsearch() with its comparator,
// strncmp(needle, key, len(needle)). That comparator only looks at the
// length of what the user wrote, so any prefix of a key is accepted
// ("repo=..." is "repository=..."), and which key an ambiguous prefix
// selects is decided by the binary-search probe order. Configuration
// files in the wild may rely on it; the probe order is the same in
// glibc and musl.
func lookupConfKey(needle string) confKey {
	lo, hi := 0, len(confKeys)
	for lo < hi {
		mid := (lo + hi) / 2
		k := confKeys[mid].name
		// strncmp(needle, k, len(needle))
		cmp := 0
		for i := 0; i < len(needle); i++ {
			var kc byte
			if i < len(k) {
				kc = k[i]
			}
			if needle[i] != kc {
				cmp = int(needle[i]) - int(kc)
				break
			}
		}
		switch {
		case cmp < 0:
			hi = mid
		case cmp > 0:
			lo = mid + 1
		default:
			return confKeys[mid].key
		}
	}
	return keyError
}

// parseOption splits "key = value". line has no leading blanks.
func parseOption(line string) (confKey, string) {
	i := strings.IndexAny(line, " \t=")
	if i < 0 {
		return keyError, ""
	}
	needle := line[:i]
	for i < len(line) && isblank(line[i]) {
		i++
	}
	if i >= len(line) || line[i] != '=' {
		return keyError, ""
	}
	key := lookupConfKey(needle)
	if key == keyError {
		return keyError, ""
	}
	val := strings.TrimLeft(line[i+1:], " \t")
	// Upstream leaves these when there were blanks before the key
	// (doc/divergences.md).
	val = strings.TrimRight(val, " \t")
	return key, val
}

func vpkgMapAdd(d *plist.Dict, pkgname, vpkgver, provider string) {
	providers := d.GetDict(pkgname)
	if providers == nil {
		providers = plist.NewDict()
		d.Set(pkgname, providers)
	}
	providers.SetString(vpkgver, provider)
}

func (h *Handle) storeVirtualpkg(path string, line int, val string) {
	i := strings.IndexByte(val, ':')
	if i < 0 || i+1 == len(val) {
		Dbgf("%s: ignoring invalid virtualpkg option at line %d\n", path, line)
		return
	}
	vpkg, provider := val[:i], val[i+1:]
	var vpkgname, vpkgver string
	if n, ok := PkgName(vpkg); ok {
		vpkgname, vpkgver = n, vpkg
	} else {
		vpkgname, vpkgver = vpkg, vpkg+"-99999_1"
	}
	vpkgMapAdd(h.vpkgd, vpkgname, vpkgver, provider)
	vpkgMapAdd(h.vpkgdConf, vpkgname, vpkgver, provider)
	Dbgf("%s: added virtualpkg %s for %s\n", path, vpkg, provider)
}

func (h *Handle) storePreservedFile(file string) {
	if h.PreservedFiles == nil {
		h.PreservedFiles = plist.NewArray()
	}
	matches := fnmatch.Glob(h.Rootdir + file)
	if len(matches) == 0 {
		if !MatchStringInArray(h.PreservedFiles, file) {
			h.PreservedFiles.AddString(file)
			Dbgf("Added preserved file: %s\n", file)
		}
		return
	}
	for _, m := range matches {
		if len(m) < len(h.Rootdir) {
			// A root directory that is a pattern itself.
			continue
		}
		if MatchStringInArray(h.PreservedFiles, m) {
			continue
		}
		// In "/" the pattern starts with two slashes. Where glob(3) gives
		// back one, upstream loses it here, and the file its protection
		// (doc/divergences.md).
		p := m[len(h.Rootdir):]
		h.PreservedFiles.AddString(p)
		Dbgf("Added preserved file: %s (expanded from %s)\n", p, file)
	}
}

// parseFilesGlob parses every file matching pat, in byte order. seen,
// when not nil, masks a file name already parsed from an earlier
// directory: /etc/xbps.d/foo.conf hides /usr/share/xbps.d/foo.conf.
func (h *Handle) parseFilesGlob(seen map[string]bool, cwd, pat string, nested bool) syscall.Errno {
	base := cwd
	if strings.HasPrefix(pat, "/") {
		base = h.Rootdir
	}
	var rv syscall.Errno
	for _, m := range fnmatch.Glob(base + "/" + pat) {
		if seen != nil {
			name := filepath.Base(m)
			if seen[name] {
				continue
			}
			seen[name] = true
		}
		if rv2 := h.parseFile(m, nested); rv2 != 0 {
			rv = rv2
		}
	}
	return rv
}

func setFlag(f *Flags, bit Flags, on bool) {
	if on {
		*f |= bit
	} else {
		*f &^= bit
	}
}

// ConfRepository reports whether a line of a configuration file is one
// that xbps_conf_init() takes as repository=, and its value. It is not
// part of libxbps: the slxbps command, which edits these files, has to
// agree with the parser on what a repository line is, down to the
// abbreviated keys.
func ConfRepository(line string) (string, bool) {
	if i := strings.IndexByte(line, 0); i >= 0 {
		line = line[:i]
	}
	line = strings.TrimLeft(line, " \t")
	if line == "" || line[0] == '#' {
		return "", false
	}
	key, val := parseOption(line)
	if key != keyRepository || val == "" {
		return "", false
	}
	return val, true
}

// The sizes of the strings in struct xbps_handle, with the NUL: what is
// longer in a configuration file, or in XBPS_ARCH, is an error.
const (
	maxPath = 512
	maxArch = 64
)

func (h *Handle) parseFile(path string, nested bool) syscall.Errno {
	f, err := os.Open(path)
	if err != nil {
		rv := errno(err)
		if !h.Quiet {
			Errorf("cannot read configuration file %s: %s\n", path, Strerror(rv))
		}
		return rv
	}
	defer f.Close()

	Dbgf("Parsing configuration file: %s\n", path)

	var rv syscall.Errno
	// Upstream has the ENOMEM of a value that is too long in rv, where a
	// later virtualpkg= or include= overwrites it, and goes on with the
	// value cut. Here it stays an error (doc/divergences.md).
	tooLong := false
	r := bufio.NewReader(f)
	for nlines := 1; ; nlines++ {
		raw, rerr := r.ReadString('\n')
		if raw == "" && rerr != nil {
			break
		}
		line := strings.TrimSuffix(raw, "\n")
		// A NUL ends the line for the C parser.
		if i := strings.IndexByte(line, 0); i >= 0 {
			line = line[:i]
		}
		line = strings.TrimLeft(line, " \t")
		if line == "" || line[0] == '#' {
			continue
		}
		key, val := parseOption(line)
		isTrue := strings.EqualFold(val, "true")
		switch key {
		case keyError:
			Dbgf("%s: ignoring invalid option at line %d\n", path, nlines)
		case keyRootdir:
			if len(val) >= maxPath {
				tooLong = true
				break
			}
			h.Rootdir = val
			Dbgf("%s: rootdir set to %s\n", path, val)
		case keyCachedir:
			if len(val) >= maxPath {
				tooLong = true
				break
			}
			h.Cachedir = val
			Dbgf("%s: cachedir set to %s\n", path, val)
		case keyArchitecture:
			if len(val) >= maxArch {
				tooLong = true
				break
			}
			h.NativeArch = val
			Dbgf("%s: native architecture set to %s\n", path, val)
		case keyStaging:
			setFlag(&h.Flags, FlagUseStage, isTrue)
			Dbgf("%s: repository stage %s\n", path, enabled(isTrue))
		case keySyslog:
			setFlag(&h.Flags, FlagDisableSyslog, !isTrue)
			Dbgf("%s: syslog %s\n", path, enabled(isTrue))
		case keyRepository:
			if h.Flags&FlagIgnoreConfRepos == 0 && h.RepoStore(val) {
				Dbgf("%s: added repository %s\n", path, val)
			}
		case keyVirtualpkg:
			h.storeVirtualpkg(path, nlines, val)
			rv = 0
		case keyPreserve:
			h.storePreservedFile(val)
		case keyKeepconf:
			setFlag(&h.Flags, FlagKeepConfig, isTrue)
			Dbgf("%s: config preservation %s\n", path, enabled(isTrue))
		case keyBestmatching:
			setFlag(&h.Flags, FlagBestmatch, isTrue)
			Dbgf("%s: pkg best matching %s\n", path, enabled(isTrue))
		case keyIgnorepkg:
			if h.IgnoredPkgs == nil {
				h.IgnoredPkgs = plist.NewArray()
			}
			h.IgnoredPkgs.AddString(val)
			Dbgf("Added ignored package: %s\n", val)
		case keyNoextract:
			if val == "" {
				break
			}
			if h.Noextract == nil {
				h.Noextract = plist.NewArray()
			}
			h.Noextract.AddString(val)
			Dbgf("Added noextract pattern: %s\n", val)
		case keyInclude:
			// Includes nest one level only.
			if nested {
				Dbgf("%s: ignoring nested include\n", path)
				continue
			}
			rv = h.parseFilesGlob(nil, filepath.Dir(path), val, true)
			if rv == syscall.ENOMEM {
				tooLong = true
			}
		}
		if rerr != nil {
			break
		}
	}
	if tooLong {
		return syscall.ENOMEM
	}
	return rv
}

func enabled(on bool) string {
	if on {
		return "enabled"
	}
	return "disabled"
}

// confInit is xbps_conf_init(): the configuration directory first, then
// the system defaults, a file name in the former hiding the same name
// in the latter.
func (h *Handle) confInit() syscall.Errno {
	seen := map[string]bool{}
	if h.Confdir != "" {
		Dbgf("Processing configuration directory: %s\n", h.Confdir)
		if rv := h.parseFilesGlob(seen, h.Confdir, "*.conf", false); rv != 0 {
			return rv
		}
	}
	if h.Sysconfdir != "" {
		Dbgf("Processing system configuration directory: %s\n", h.Sysconfdir)
		if rv := h.parseFilesGlob(seen, h.Sysconfdir, "*.conf", false); rv != 0 {
			return rv
		}
	}
	return 0
}

// IsIgnored is xbps_pkg_is_ignored(): whether pkg (name, pkgver or
// pattern) is listed by an ignorepkg= option.
func (h *Handle) IsIgnored(pkg string) bool {
	if h.IgnoredPkgs == nil {
		return false
	}
	if n, ok := AnyName(pkg); ok {
		return MatchStringInArray(h.IgnoredPkgs, n)
	}
	return MatchStringInArray(h.IgnoredPkgs, pkg)
}

func realpath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}
