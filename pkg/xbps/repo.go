package xbps

import (
	"errors"
	"io"
	"strconv"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// Repositories, ported from lib/repo.c and lib/rpool.c.
//
// A repository is a directory (or URL) holding binary packages and one
// "<arch>-repodata" archive with three members in fixed order:
// index.plist (name -> package dictionary), index-meta.plist (signing
// key, or empty when unsigned) and stage.plist (staged packages, may be
// absent in old repositories).

// Repo is struct xbps_repo.
type Repo struct {
	h        *Handle
	URI      string
	Arch     string
	Idx      *plist.Dict // index merged with the stage, when staging applies
	Index    *plist.Dict
	Stage    *plist.Dict
	Idxmeta  *plist.Dict
	IsRemote bool
	IsSigned bool
}

// RemoteRepoString is xbps_get_remote_repo_string(): the directory name
// under metadir where the repodata of a remote repository is cached,
// "http://host:8080/repo/x86_64" -> "http___host_8080_repo_x86_64".
func RemoteRepoString(uri string) (string, bool) {
	scheme, rest, ok := strings.Cut(uri, "://")
	if !ok {
		return "", false
	}
	switch scheme {
	case "http", "https", "ftp", "socks5":
	default:
		return "", false
	}
	// Drop user[:password]@ when it precedes the first '/'.
	if i := strings.IndexAny(rest, "/@"); i >= 0 && rest[i] == '@' {
		if _, _, _, ok := fetchUserinfo("http://" + rest); !ok {
			return "", false
		}
		rest = rest[i+1:]
	}
	host, tail := rest, ""
	if i := ipv6End(rest); i > 0 {
		host, tail = rest[1:i-1], rest[i:]
	} else if i := strings.IndexAny(rest, "/:"); i >= 0 {
		host, tail = rest[:i], rest[i:]
	}
	// URL_HOSTLEN: the rest of a longer name is dropped.
	host = host[:min(len(host), 255)]
	// An int of C, printed with %u.
	var port int32
	if strings.HasPrefix(tail, ":") {
		j := 1
		for ; j < len(tail) && tail[j] != '/'; j++ {
			if !isdigit(tail[j]) {
				return "", false
			}
			port = port*10 + int32(tail[j]-'0')
		}
		tail = tail[j:]
	}
	if tail == "" {
		tail = "/"
	}
	var b strings.Builder
	b.WriteString(scheme)
	b.WriteString("://")
	b.WriteString(host)
	if port != 0 {
		b.WriteByte(':')
		b.WriteString(strconv.FormatUint(uint64(uint32(port)), 10))
	}
	const hexdigits = "0123456789abcdef"
	for i := 0; i < len(tail); i++ {
		c := tail[i]
		if urlPathSafe(c) {
			b.WriteByte(c)
		} else {
			b.WriteByte('%')
			b.WriteByte(hexdigits[c>>4])
			b.WriteByte(hexdigits[c&0xf])
		}
	}
	// Byte by byte: a name need not be UTF-8.
	dir := []byte(b.String())
	for i, c := range dir {
		if c == '.' || c == '/' || c == ':' {
			dir[i] = '_'
		}
	}
	return string(dir), true
}

// ipv6End is the place after the "]" of an address in brackets at the
// start of host, or 0 when there is none: nothing but a port or the
// document may follow it.
func ipv6End(host string) int {
	if !strings.HasPrefix(host, "[") {
		return 0
	}
	i := strings.IndexByte(host, ']')
	if i < 0 {
		return 0
	}
	if i++; i < len(host) && host[i] != '/' && host[i] != ':' {
		return 0
	}
	return i
}

func urlPathSafe(c byte) bool {
	if isdigit(c) || isalpha(c) {
		return true
	}
	return strings.IndexByte("$-_.+!*'(),?:@&=/;~%", c) >= 0
}

func (r *Repo) readMember(a *Archive, want string) (string, bool, syscall.Errno) {
	hdr, err := a.Next()
	if errors.Is(err, io.EOF) {
		return "", false, syscall.EIO
	}
	if err != nil {
		Errorf("failed to read repository: %s: %s\n", r.URI, err)
		return "", false, errno(err)
	}
	if hdr.Name != want {
		return "", false, syscall.EBADMSG
	}
	if hdr.Size == 0 {
		return "", true, 0
	}
	b, err := readEntry(a, hdr)
	if err != nil {
		// The member is there and could not be read.
		return "", true, errno(err)
	}
	return b, true, 0
}

func (r *Repo) read(a *Archive) syscall.Errno {
	// index.plist
	b, found, rv := r.readMember(a, RepodataIndex)
	if rv == syscall.EBADMSG {
		Errorf("failed to read repository index: %s: unexpected archive entry\n", r.URI)
		return syscall.EINVAL
	} else if rv != 0 {
		if found {
			Errorf("failed to open repository: %s: failed to read index: %s\n", r.URI, Strerror(rv))
		}
		return rv
	}
	if b == "" {
		r.Index = plist.NewDict()
	} else {
		d, err := plist.InternalizeWhole(b)
		if err != nil {
			Errorf("failed to open repository: %s: failed to parse index: %s\n",
				r.URI, Strerror(errno(err)))
			return errno(err)
		}
		r.Index = d
	}

	// index-meta.plist
	b, found, rv = r.readMember(a, RepodataMeta)
	if rv == syscall.EBADMSG {
		Errorf("failed to read repository metadata: %s: unexpected archive entry\n", r.URI)
		return syscall.EINVAL
	} else if rv != 0 {
		if found {
			Errorf("failed to read repository metadata: %s: failed to read metadata: %s\n", r.URI, Strerror(rv))
		}
		return rv
	}
	// "DEADBEEF" is what very old xbps-rindex wrote for "unsigned".
	if b != "" && b != "DEADBEEF" {
		d, err := plist.InternalizeDict(b)
		if err != nil {
			Errorf("failed to read repository metadata: %s: failed to parse metadata: %s\n",
				r.URI, Strerror(errno(err)))
			return errno(err)
		}
		r.Idxmeta = d
		r.IsSigned = true
	}

	// stage.plist; old repodata simply ends here.
	b, found, rv = r.readMember(a, RepodataStage)
	switch {
	case found && rv != 0:
		// Not the end of an old index, whatever the errno: upstream
		// prints libarchive's text for it and fails with EIO.
		msg := Strerror(rv)
		if rv == syscall.EINVAL {
			msg = truncatedTar
		}
		Errorf("failed to open repository: %s: reading stage: %s\n", r.URI, msg)
		return syscall.EIO
	case rv == syscall.EIO:
		r.Stage = plist.NewDict()
		return 0
	case rv == syscall.EBADMSG:
		Errorf("failed to read repository stage: %s: unexpected archive entry\n", r.URI)
		return syscall.EINVAL
	case rv != 0:
		return rv
	}
	if b == "" {
		r.Stage = plist.NewDict()
		return 0
	}
	d, err := plist.InternalizeDict(b)
	if err != nil {
		// Upstream prints the archive's error, and the archive has none.
		Errorf("failed to open repository: %s: reading stage: %s\n", r.URI, "(null)")
		return syscall.EIO
	}
	r.Stage = d
	return 0
}

func (r *Repo) open() syscall.Errno {
	var path string
	memsync := r.IsRemote && r.h.Flags&FlagReposMemsync != 0
	switch {
	case memsync:
		path = r.URI + "/" + r.Arch + "-repodata"
	case r.IsRemote:
		dir, ok := RemoteRepoString(r.URI)
		if !ok {
			Errorf("failed to open repository: %s: invalid repository url\n", r.URI)
			return syscall.EINVAL
		}
		path = r.h.Metadir + "/" + dir + "/" + r.Arch + "-repodata"
	default:
		path = r.URI + "/" + r.Arch + "-repodata"
	}
	a, err := OpenArchive(path)
	if err != nil {
		rv := errno(err)
		if memsync {
			Errorf("failed to open repository: %s: %s\n", r.URI, Strerror(rv))
		} else if rv != syscall.ENOENT {
			Errorf("failed to open repodata: %s: %s\n", path, Strerror(rv))
		}
		return rv
	}
	defer a.Close()
	return r.read(a)
}

// RepoOpen is xbps_repo_open(): read the repodata of the repository at
// url for the handle's architecture.
func (h *Handle) RepoOpen(url string) (*Repo, syscall.Errno) {
	r := &Repo{h: h, URI: url, Arch: h.Arch(), IsRemote: IsRemote(url)}
	if rv := r.open(); rv != 0 {
		return nil, rv
	}
	// Staged packages are visible in local repositories always, in
	// remote ones only when staging is enabled.
	if r.Stage.Len() == 0 || (r.IsRemote && h.Flags&FlagUseStage == 0) {
		r.Idx = r.Index
		return r, 0
	}
	idx := r.Index.Copy()
	for _, k := range r.Stage.Keys() {
		idx.Set(k, r.Stage.Get(k))
	}
	r.Idx = idx
	return r, 0
}

// annotate adds the derived "repository" and "pkgname" properties to a
// package dictionary handed out of a repository index: the repository
// that holds the entry, and the name of its pkgver. Upstream takes an
// entry that has both for one it has been through already and leaves
// them as they are; an index that is not signed can carry them, and
// they decide which installed package a transaction replaces and
// where the binary package is looked for and how it is verified. Here
// they are left only when they are what would be set.
func (r *Repo) annotate(pkgd *plist.Dict, fn string) *plist.Dict {
	pkgver, ok := pkgd.GetString("pkgver")
	if !ok {
		return nil
	}
	name, ok := PkgName(pkgver)
	if !ok {
		return nil
	}
	// The index is a dictionary by package name. An entry it has
	// under another name than its own is not found: who asked for
	// that name would be given another package, with the version
	// and the hold of the one asked for already looked at.
	if r.Idx.GetDict(name) != pkgd {
		return nil
	}
	// The binary package is the file "<pkgver>.<architecture>.xbps"
	// of the repository, or of the cache directory. An entry with a
	// slash in either would have it looked for, verified, unpacked
	// and, when it does not verify, removed somewhere else: it is
	// not found.
	if entryNamesPath(pkgd) {
		return nil
	}
	// How a package was installed, and whether it is on hold or
	// locked to its repository, is what the user decided: it is in
	// the package database, from where the transaction copies it
	// into the entry it then stores a copy of. "alternatives-update"
	// is the library's own mark on an installed package that is
	// being updated, and "replaced" on one that another takes the
	// place of; "install-date" and "metafile-sha256" are what it
	// records when it registers a package. What an index says of
	// these is not used; upstream acts on it and stores it.
	for _, k := range []string{
		"alternatives-update", "automatic-install", "hold", "install-date", "metafile-sha256", "replaced", "repolock",
	} {
		pkgd.Remove(k)
	}
	if repo, _ := pkgd.GetString("repository"); repo == r.URI {
		if pkgname, _ := pkgd.GetString("pkgname"); pkgname == name {
			return pkgd
		}
	}
	pkgd.SetString("repository", r.URI)
	pkgd.SetString("pkgname", name)
	Dbgf("%s: found %s\n", fn, pkgver)
	return pkgd
}

// entryNamesPath says whether the pkgver or the architecture of an
// index entry has a slash, so that the file name made of them is a
// path.
func entryNamesPath(pkgd *plist.Dict) bool {
	return strings.Contains(pkgd.Str("pkgver"), "/") || strings.Contains(pkgd.Str("architecture"), "/")
}

// GetVirtualpkg is xbps_repo_get_virtualpkg().
func (r *Repo) GetVirtualpkg(pkg string) *plist.Dict {
	if r == nil || r.Idx == nil || pkg == "" {
		return nil
	}
	pkgd := r.h.FindVirtualpkgInDict(r.Idx, pkg)
	if pkgd == nil {
		return nil
	}
	return r.annotate(pkgd, "xbps_repo_get_virtualpkg")
}

// GetPkg is xbps_repo_get_pkg(): a package by name, pkgver or pattern,
// honouring virtualpkg= overrides from the configuration first. The
// errno is ENOENT for "not there" and EINVAL for a malformed request.
func (r *Repo) GetPkg(pkg string) (*plist.Dict, syscall.Errno) {
	if r == nil || r.Idx == nil || pkg == "" {
		return nil, syscall.ENOENT
	}
	pkgd, rv := r.h.FindVirtualpkgInConf(r.Idx, pkg)
	if pkgd == nil {
		var rv2 syscall.Errno
		pkgd, rv2 = FindPkgInDict(r.Idx, pkg)
		if pkgd == nil {
			if rv2 == 0 {
				rv2 = rv
			}
			return nil, rv2
		}
	}
	if d := r.annotate(pkgd, "xbps_repo_get_pkg"); d != nil {
		return d, 0
	}
	// An entry under another name is not there, and the other
	// repositories are still asked; one without a name in its
	// pkgver is an error, as it was.
	if name, ok := PkgName(pkgd.Str("pkgver")); ok && (r.Idx.GetDict(name) != pkgd || entryNamesPath(pkgd)) {
		return nil, syscall.ENOENT
	}
	return nil, syscall.EINVAL
}

func (r *Repo) revdepsMatch(tpkgd *plist.Dict, str string) *plist.Array {
	var revdeps *plist.Array
	added := map[string]bool{}
	add := func(pkgd *plist.Dict) {
		if !r.h.PkgArchMatch(pkgd.Str("architecture"), "") {
			return
		}
		if revdeps == nil {
			revdeps = plist.NewArray()
		}
		// Each once: thousands depend on some packages.
		if pkgver := pkgd.Str("pkgver"); !added[pkgver] {
			added[pkgver] = true
			revdeps.AddString(pkgver)
		}
	}
	for _, o := range r.Idx.All() {
		pkgd, _ := o.(*plist.Dict)
		if pkgd == nil || plist.Equal(pkgd, tpkgd) {
			continue
		}
		pkgdeps := pkgd.GetArray("run_depends")
		if pkgdeps.Len() == 0 {
			continue
		}
		if str != "" {
			if MatchPkgdepInArray(pkgdeps, str) {
				add(pkgd)
			}
			continue
		}
		for _, vpkg := range tpkgd.GetArray("provides").Strings() {
			if MatchPkgdepInArray(pkgdeps, vpkg) {
				add(pkgd)
			}
		}
		if MatchPkgdepInArray(pkgdeps, tpkgd.Str("pkgver")) {
			add(pkgd)
		}
	}
	return revdeps
}

// GetPkgRevdeps is xbps_repo_get_pkg_revdeps(): pkgvers of the packages
// in this repository that depend on pkg.
func (r *Repo) GetPkgRevdeps(pkg string) (*plist.Array, syscall.Errno) {
	if r.Idx == nil {
		return nil, 0
	}
	pkgd, _ := r.GetPkg(pkg)
	if pkgd == nil {
		if pkgd = r.GetVirtualpkg(pkg); pkgd == nil {
			return nil, syscall.ENOENT
		}
	}
	// When pkg names a virtual package, match that instead of the
	// real package providing it.
	for _, vpkg := range pkgd.GetArray("provides").Strings() {
		if n, ok := PkgName(vpkg); ok && n == pkg {
			return r.revdepsMatch(pkgd, vpkg), 0
		}
	}
	return r.revdepsMatch(pkgd, ""), 0
}

// RpoolGetRepo is xbps_rpool_get_repo(): an already opened repository.
func (h *Handle) RpoolGetRepo(url string) *Repo {
	for _, r := range h.rpool {
		if r.URI == url {
			return r
		}
	}
	return nil
}

// rpoolReggetRepo is xbps_regget_repo(): the repository url of the
// pool, opened and put in the pool when the pool is still empty.
func (h *Handle) rpoolReggetRepo(url string) *Repo {
	if len(h.rpool) == 0 {
		for _, uri := range h.Repositories {
			if uri != url {
				continue
			}
			r, e := h.RepoOpen(uri)
			if e != 0 {
				return nil
			}
			h.rpool = append(h.rpool, r)
			Dbgf("[rpool] `%s' registered.\n", uri)
		}
	}
	return h.RpoolGetRepo(url)
}

// RepoCallback is the callback of RpoolForeach.
type RepoCallback func(r *Repo, done *bool) int

// RpoolForeach is xbps_rpool_foreach(): call fn for every repository in
// order, opening each on first use. A repository that cannot be opened
// is dropped from the list. With no usable repository at all the result
// is ENOTSUP.
func (h *Handle) RpoolForeach(fn RepoCallback) int {
	found, done := false, false
	rv := 0
	for i := 0; i < len(h.Repositories); {
		uri := h.Repositories[i]
		Dbgf("[rpool] checking `%s' at index %d\n", uri, i)
		r := h.RpoolGetRepo(uri)
		if r == nil {
			var e syscall.Errno
			if r, e = h.RepoOpen(uri); e != 0 {
				h.RepoRemove(uri)
				continue
			}
			h.rpool = append(h.rpool, r)
			Dbgf("[rpool] `%s' registered.\n", uri)
		}
		found = true
		if rv = fn(r, &done); rv != 0 || done {
			break
		}
		i++
	}
	if !found {
		rv = int(syscall.ENOTSUP)
	}
	return rv
}

// RpoolGetVirtualpkg is xbps_rpool_get_virtualpkg().
func (h *Handle) RpoolGetVirtualpkg(pkg string) (*plist.Dict, syscall.Errno) {
	var pkgd *plist.Dict
	rv := h.RpoolForeach(func(r *Repo, done *bool) int {
		if pkgd = r.GetVirtualpkg(pkg); pkgd != nil {
			*done = true
		}
		return 0
	})
	if rv != 0 {
		return nil, syscall.Errno(rv)
	}
	if pkgd == nil {
		return nil, syscall.ENOENT
	}
	return pkgd, 0
}

// RpoolGetPkg is xbps_rpool_get_pkg(): the first repository that has
// the package wins, unless bestmatching is on, in which case the newest
// version across all repositories does.
func (h *Handle) RpoolGetPkg(pkg string) (*plist.Dict, syscall.Errno) {
	var pkgd *plist.Dict
	var rv int
	if h.Flags&FlagBestmatch != 0 {
		best := ""
		rv = h.RpoolForeach(func(r *Repo, done *bool) int {
			d, e := r.GetPkg(pkg)
			if d == nil {
				if e != 0 && e != syscall.ENOENT {
					return int(e)
				}
				Dbgf("[rpool] Package '%s' not found in repository '%s'.\n", pkg, r.URI)
				return 0
			}
			ver := d.Str("pkgver")
			if best == "" {
				Dbgf("[rpool] Found match '%s' (%s).\n", ver, r.URI)
				pkgd, best = d, ver
			} else if Cmpver(ver, best) == 1 {
				Dbgf("[rpool] Found best match '%s' (%s).\n", ver, r.URI)
				pkgd, best = d, ver
			}
			return 0
		})
	} else {
		rv = h.RpoolForeach(func(r *Repo, done *bool) int {
			if pkgd, _ = r.GetPkg(pkg); pkgd != nil {
				*done = true
			}
			return 0
		})
	}
	if rv != 0 {
		return nil, syscall.Errno(rv)
	}
	if pkgd == nil {
		return nil, syscall.ENOENT
	}
	return pkgd, 0
}

// RpoolGetPkgRevdeps is xbps_rpool_get_pkg_revdeps(): reverse
// dependencies of pkg across all repositories. Entries are not
// de-duplicated across repositories, as upstream.
func (h *Handle) RpoolGetPkgRevdeps(pkg string) (*plist.Array, syscall.Errno) {
	var all *plist.Array
	rv := h.RpoolForeach(func(r *Repo, done *bool) int {
		revdeps, _ := r.GetPkgRevdeps(pkg)
		if revdeps.Len() > 0 {
			if all == nil {
				all = plist.NewArray()
			}
			for _, s := range revdeps.Strings() {
				all.AddString(s)
			}
		}
		return 0
	})
	if rv != 0 {
		return nil, syscall.Errno(rv)
	}
	if all == nil {
		return nil, syscall.ENOENT
	}
	return all, 0
}

// PkgPathOrURL is xbps_pkg_path_or_url(): where the binary package of a
// repository package dictionary can be read from: the cache when it was
// already downloaded, the repository otherwise.
func (h *Handle) PkgPathOrURL(pkgd *plist.Dict) (string, syscall.Errno) {
	pkgver, ok1 := pkgd.GetString("pkgver")
	arch, ok2 := pkgd.GetString("architecture")
	repoloc, ok3 := pkgd.GetString("repository")
	if !ok1 || !ok2 || !ok3 {
		return "", syscall.EINVAL
	}
	file := pkgver + "." + arch + ".xbps"
	if IsRemote(repoloc) {
		cached := h.Cachedir + "/" + file
		err := syscall.Access(cached, 4 /* R_OK */)
		if err == nil {
			return cached, 0
		}
		if err != syscall.ENOENT {
			return "", errno(err)
		}
	}
	return repoloc + "/" + file, 0
}
