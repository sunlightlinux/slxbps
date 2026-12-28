package xbps

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"io"
	"net"
	"os"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// Running a prepared transaction: download and verify the binary
// packages, read their metadata, work out the files, then remove,
// unpack, register and configure. Ported from lib/transaction_fetch.c,
// lib/transaction_internalize.c and lib/transaction_commit.c.

// libfetch's error categories, which upstream returns from a failed
// download and so are exit statuses of xbps-install.
const (
	fetchErrAbort     = 1
	fetchErrAuth      = 2
	fetchErrDown      = 3
	fetchErrExists    = 4
	fetchErrInfo      = 6
	fetchErrMoved     = 8
	fetchErrNetwork   = 9
	fetchErrOK        = 10
	fetchErrProto     = 11
	fetchErrResolv    = 12
	fetchErrServer    = 13
	fetchErrTemp      = 14
	fetchErrTimeout   = 15
	fetchErrUnavail   = 16
	fetchErrUnknown   = 17
	fetchErrURL       = 18
	fetchErrUnchanged = 20
)

// libfetchCode is fetchLastErrCode for an error of FetchFileDest: the
// category lib/fetch/http.errors and fetch_syserr() give it.
func libfetchCode(err error) int {
	var fe *FetchError
	var ce *connectError
	var dns *net.DNSError
	var e syscall.Errno
	if errors.As(err, new(*outputError)) {
		// Not libfetch's: the errno, as it is.
		return int(errno(err))
	}
	if errors.As(err, &ce) {
		// Not the errno it is wrapped in.
		err = ce
	}
	switch {
	case errors.As(err, new(*tlsError)):
		// errno is EAUTH there, EPERM by another name.
		return fetchErrAuth
	case errors.As(err, &fe):
		return httpError(fe.Status).cat
	case errors.Is(err, errMalformedURL), errors.Is(err, errInvalidPort), errors.Is(err, syscall.EPROTONOSUPPORT):
		return fetchErrURL
	case errors.As(err, &dns), errors.Is(err, errNoAddress):
		return fetchErrResolv
	case errors.As(err, &e):
		// Of a request that broke, the errno it broke with.
		if te, ok := transportErrno(err); ok {
			e = te
		}
		switch e {
		case syscall.ECONNABORTED, syscall.ECONNRESET:
			return fetchErrAbort
		case syscall.EPERM, syscall.EACCES, syscall.EROFS:
			return fetchErrAuth
		case syscall.ENOENT, syscall.EISDIR:
			return fetchErrUnavail
		case syscall.EAGAIN, syscall.EBUSY:
			return fetchErrTemp
		case syscall.EEXIST:
			return fetchErrExists
		case syscall.ETIMEDOUT:
			return fetchErrTimeout
		case syscall.ECONNREFUSED, syscall.EHOSTDOWN:
			return fetchErrDown
		case syscall.EADDRINUSE, syscall.EADDRNOTAVAIL, syscall.ENETDOWN, syscall.ENETUNREACH,
			syscall.ENETRESET, syscall.EHOSTUNREACH:
			return fetchErrNetwork
		}
	}
	return fetchErrUnknown
}

// verifyBinpkg is verify_binpkg(): a package of a remote repository
// that is in the cache has a valid signature, one of a local repository
// the hash its index records.
func (h *Handle) verifyBinpkg(pkgd *plist.Dict) int {
	repoloc, pkgver := pkgd.Str("repository"), pkgd.Str("pkgver")
	binfile, e := h.pkgPath(pkgd)
	if e != 0 {
		return int(e)
	}
	repo := h.RpoolGetRepo(repoloc)
	if repo == nil {
		Dbgf("%s: failed to get repository %s: %s\n", pkgver, repoloc, Strerror(syscall.ENOENT))
		return int(syscall.ENOENT)
	}
	if repo.IsRemote {
		h.setCbState(CbStateVerify, 0, pkgver, "%s: verifying RSA signature...", pkgver)
		if !repo.VerifyFileSignature(binfile) {
			rv := int(syscall.EPERM)
			h.setCbState(CbStateVerifyFail, rv, pkgver, "%s: the RSA signature is not valid!", pkgver)
			h.setCbState(CbStateVerifyFail, rv, pkgver, "%s: removed pkg archive and its signature.", pkgver)
			os.Remove(binfile)
			os.Remove(binfile + ".sig2")
			return rv
		}
		return 0
	}
	h.setCbState(CbStateVerify, 0, pkgver, "%s: verifying SHA256 hash...", pkgver)
	if rv := FileSHA256Check(binfile, pkgd.Str("filename-sha256")); rv != 0 {
		if rv == syscall.ERANGE {
			h.setCbState(CbStateVerifyFail, int(rv), pkgver, "%s: checksum does not match repository index", pkgver)
		} else {
			h.setCbState(CbStateVerifyFail, int(rv), pkgver, "%s: failed to checksum: %s", pkgver, Strerror(rv))
		}
		return int(rv)
	}
	return 0
}

// downloadBinpkg is download_binpkg(): fetch the signature and the
// package into the cache, the current directory, and verify the
// package against the signature with the repository's key. What does
// not verify is removed.
func (h *Handle) downloadBinpkg(repoPkgd *plist.Dict) int {
	rv, _ := h.downloadBinpkgFresh(repoPkgd)
	return rv
}

// downloadBinpkgFresh is downloadBinpkg, and says whether the package
// came over the network: not when the file was in the cache directory
// already and the repository has none newer.
func (h *Handle) downloadBinpkgFresh(repoPkgd *plist.Dict) (rv int, fresh bool) {
	repoloc := repoPkgd.Str("repository")
	if !IsRemote(repoloc) {
		return int(syscall.ENOTSUP), false
	}
	pkgver, arch := repoPkgd.Str("pkgver"), repoPkgd.Str("architecture")
	file := pkgver + "." + arch + ".xbps"
	// xbps_fetch_file() writes to what follows the last slash of the
	// URL, in the cache directory, whatever the index put in pkgver.
	dest := file[strings.LastIndexByte(file, '/')+1:]

	h.setCbState(CbStateDownload, 0, pkgver, "Downloading `%s' signature (from `%s')...", pkgver, repoloc)
	if rv, err := h.FetchFileDest(repoloc+"/"+file+".sig2", dest+".sig2"); rv == FetchFailed {
		code := libfetchCode(err)
		h.setCbState(CbStateDownloadFail, code, pkgver,
			"[trans] failed to download `%s' signature from `%s': %s", pkgver, repoloc, fetchFailureString(err))
		return code, false
	}
	h.setCbState(CbStateDownload, 0, pkgver, "Downloading `%s' package (from `%s')...", pkgver, repoloc)
	var digest [sha256.Size]byte
	res, err := h.FetchFileDestSHA256(repoloc+"/"+file, dest, &digest)
	if res == FetchFailed {
		code := libfetchCode(err)
		h.setCbState(CbStateDownloadFail, code, pkgver,
			"[trans] failed to download `%s' package from `%s': %s", pkgver, repoloc, fetchFailureString(err))
		return code, false
	}
	h.setCbState(CbStateVerify, 0, pkgver, "%s: verifying RSA signature...", pkgver)
	binfile := h.Cachedir + "/" + file
	repo := h.RpoolGetRepo(repoloc)
	if repo == nil {
		Dbgf("%s: failed to get repository %s: %s\n", pkgver, repoloc, Strerror(syscall.ENOENT))
		return int(syscall.ENOENT), false
	}
	// A package that was there already has no digest from the
	// transfer: it is read back.
	var ok bool
	if res == FetchUnchanged {
		ok = repo.VerifyFileSignature(binfile)
	} else {
		ok = repo.VerifySignature(binfile+".sig2", &digest)
	}
	if !ok {
		os.Remove(binfile)
		os.Remove(binfile + ".sig2")
		rv := int(syscall.EPERM)
		h.setCbState(CbStateVerifyFail, rv, pkgver, "%s: the RSA signature is not valid!", pkgver)
		h.setCbState(CbStateVerifyFail, rv, pkgver, "%s: removed pkg archive and its signature.", pkgver)
		return rv, false
	}
	return 0, res != FetchUnchanged
}

// remoteBinpkgExists is xbps_remote_binpkg_exists(): the package and
// its signature are both in the cache.
func (h *Handle) remoteBinpkgExists(pkgd *plist.Dict) bool {
	pkgver, ok1 := pkgd.GetString("pkgver")
	arch, ok2 := pkgd.GetString("architecture")
	if !ok1 || !ok2 {
		return false
	}
	path := h.Cachedir + "/" + pkgver + "." + arch + ".xbps"
	return syscall.Access(path+".sig2", 4) == nil && syscall.Access(path, 4) == nil
}

// transactionFetch is xbps_transaction_fetch(): download what is not
// in the cache, verify the rest. Nothing is unpacked that was not
// verified here. fetched gets the packages that were downloaded: the
// others were in the cache, or are of a local repository.
func (h *Handle) transactionFetch(pkgs []*plist.Dict, fetched map[*plist.Dict]bool) int {
	var fetch, verify []*plist.Dict
	for _, obj := range pkgs {
		switch TransactionPkgType(obj) {
		case TransRemove, TransHold, TransConfigure:
			continue
		}
		if IsRemote(obj.Str("repository")) && !h.remoteBinpkgExists(obj) {
			fetch = append(fetch, obj)
		} else {
			verify = append(verify, obj)
		}
	}
	if len(fetch) != 0 {
		h.setCbState(CbStateTransDownload, 0, "", "")
		Dbgf("[trans] downloading %d packages.\n", len(fetch))
	}
	for _, obj := range fetch {
		rv, fresh := h.downloadBinpkgFresh(obj)
		if rv != 0 {
			Dbgf("[trans] failed to download binpkgs: %s\n", cStrerror(rv))
			return rv
		}
		fetched[obj] = fresh
	}
	if len(verify) != 0 {
		h.setCbState(CbStateTransVerify, 0, "", "")
		Dbgf("[trans] verifying %d packages.\n", len(verify))
	}
	for _, obj := range verify {
		if rv := h.verifyBinpkg(obj); rv != 0 {
			Dbgf("[trans] failed to check binpkgs: %s\n", cStrerror(rv))
			return rv
		}
	}
	return 0
}

// internalizeBinpkg is internalize_binpkg(): take the INSTALL and
// REMOVE scripts of a verified binary package into its dictionary, and
// its alternatives, and refuse a package whose own metadata is missing or names another
// version than the repository index did, or says another thing than
// the index of what the transaction was made of. The result is 0 or a
// negative errno.
func (h *Handle) internalizeBinpkg(pkgRepod *plist.Dict) int {
	rv, pkgfile, key := h.internalizeBinpkgKey(pkgRepod)
	if key != "" {
		h.indexMismatch(pkgRepod, pkgfile, key)
	}
	return rv
}

// indexMismatch tells the client that the package file and the index
// differ in the property key.
func (h *Handle) indexMismatch(pkgRepod *plist.Dict, pkgfile, key string) {
	h.setCbState(CbStateFilesFail, int(syscall.EINVAL), pkgRepod.Str("pkgver"),
		"%s: [files] %s mismatch between repodata and binpkg.", pkgfile, key)
}

// internalizeCached is internalizeBinpkg for a package of a remote
// repository that was not downloaded by this transaction: its file
// was in the cache directory, with a signature of the repository's
// key. When that file and the index differ in what the transaction
// was made of, the file is one the repository had before under the
// same pkgver, a package built again: it is removed with its
// signature, as one whose signature is not valid is, and what the
// repository has now is downloaded, verified and read in its place,
// once. A file that was just downloaded and differs is refused.
func (h *Handle) internalizeCached(pkgRepod *plist.Dict) int {
	rv, pkgfile, key := h.internalizeBinpkgKey(pkgRepod)
	if key == "" {
		return rv
	}
	// The file of a local repository is the repository's own.
	if !IsRemote(pkgRepod.Str("repository")) {
		h.indexMismatch(pkgRepod, pkgfile, key)
		return rv
	}
	if rv := h.fetchAgain(pkgRepod, pkgfile, key); rv != 0 {
		return -rv
	}
	return h.internalizeBinpkg(pkgRepod)
}

// fetchAgain removes pkgfile, a package of a remote repository in the
// cache directory that differs from the index in the property key,
// and its signature, and downloads and verifies what the repository
// has. It returns an errno.
func (h *Handle) fetchAgain(pkgRepod *plist.Dict, pkgfile, key string) int {
	h.setCbState(CbStateVerify, 0, pkgRepod.Str("pkgver"),
		"%s: the cached package is not the one the repository has now (%s), fetching it again...", pkgfile, key)
	os.Remove(pkgfile)
	os.Remove(pkgfile + ".sig2")
	download := h.downloadBinpkg
	if h.downloadFn != nil {
		download = h.downloadFn
	}
	rv := download(pkgRepod)
	if rv != 0 {
		Dbgf("[trans] failed to download binpkgs: %s\n", cStrerror(rv))
	}
	return rv
}

// internalizeTrans is internalizeBinpkg for a package of the
// transaction; fetched has the packages the transaction downloaded.
// With downloadOnly nothing is installed and no package is refused:
// a cached package that is not the one of the index is still
// replaced by the repository's, so that what was asked to be
// downloaded for a later installation is there for it.
func (h *Handle) internalizeTrans(obj *plist.Dict, fetched map[*plist.Dict]bool, downloadOnly bool) int {
	cached := IsRemote(obj.Str("repository")) && !fetched[obj]
	switch {
	case downloadOnly && !cached:
		return 0
	case downloadOnly:
		if _, pkgfile, key := h.internalizeBinpkgKey(obj); key != "" {
			return -h.fetchAgain(obj, pkgfile, key)
		}
		return 0
	case cached:
		return h.internalizeCached(obj)
	}
	return h.internalizeBinpkg(obj)
}

// internalizeBinpkgKey does the work of internalizeBinpkg. When the
// package is refused because it and the index differ in one of
// indexAgreeKeys, key is that property and pkgfile the file, and
// nothing was said of it yet.
func (h *Handle) internalizeBinpkgKey(pkgRepod *plist.Dict) (rv int, pkgfile, key string) {
	pkgver := pkgRepod.Str("pkgver")
	pkgfile, e := h.pkgPath(pkgRepod)
	if e != 0 {
		return -int(e), "", ""
	}
	f, err := os.Open(pkgfile)
	if err != nil {
		rv := -int(errno(err))
		h.setCbState(CbStateFilesFail, -rv, pkgver,
			"%s: failed to open binary package `%s': %s", pkgver, pkgfile, cStrerror(rv))
		return rv, pkgfile, ""
	}
	// The scripts are the verified package's and nobody else's: the
	// repository index, which is not signed, has no say. Upstream
	// leaves what the index put under these keys in place for a
	// package that has no script of its own.
	pkgRepod.Remove("install-script")
	pkgRepod.Remove("remove-script")
	var propsd, filesd *plist.Dict
	if ar, err := NewArchive(f, f); err != nil {
		f.Close()
	} else {
		defer ar.Close()
	members:
		for i := 0; i < 4; i++ {
			hdr, err := ar.Next()
			if err != nil {
				break
			}
			switch hdr.Name {
			case "./INSTALL", "./REMOVE":
				if hdr.Size == 0 {
					continue
				}
				// Upstream's malloc() of the size fails.
				if hdr.Size < 0 || hdr.Size > maxPlistEntry {
					return -int(syscall.ENOMEM), pkgfile, ""
				}
				buf, err := readScript(ar, hdr.Size)
				if err != nil {
					return -int(syscall.EIO), pkgfile, ""
				}
				key := "install-script"
				if hdr.Name == "./REMOVE" {
					key = "remove-script"
				}
				pkgRepod.Set(key, plist.Data(buf))
			case "./files.plist", "./props.plist":
				buf, err := readEntry(ar, hdr)
				if err != nil {
					return -int(syscall.EINVAL), pkgfile, ""
				}
				d, err := plist.InternalizeDict(buf)
				if err != nil {
					return -int(syscall.EINVAL), pkgfile, ""
				}
				if hdr.Name == "./files.plist" {
					filesd = d
				} else {
					propsd = d
				}
			default:
				break members
			}
		}
	}
	if propsd == nil || filesd == nil {
		h.setCbState(CbStateFilesFail, int(syscall.ENODEV), pkgver,
			"%s: [files] invalid binary package `%s'.", pkgver, pkgfile)
		return -int(syscall.ENODEV), pkgfile, ""
	}
	// A repository index that advertises an old, signed package under
	// a new version is a downgrade attack.
	if binpkgPkgver := propsd.Str("pkgver"); pkgver != binpkgPkgver {
		h.setCbState(CbStateFilesFail, int(syscall.EINVAL), pkgver,
			"%s: [files] pkgver mismatch repodata: `%s' binpkg: `%s'.", pkgfile, pkgver, binpkgPkgver)
		return -int(syscall.EINVAL), pkgfile, ""
	}
	// What the transaction was made of, before the package could be
	// read, is the package's own word too, or nothing is done.
	if key := h.indexDisagrees(pkgRepod, propsd); key != "" {
		return -int(syscall.EINVAL), pkgfile, key
	}
	// The alternatives are the verified package's too. They become
	// symlinks made as root and are kept in the package database,
	// from where they act again when the package is removed, updated
	// or chosen for a group; upstream takes them from the index.
	if alts := propsd.GetDict("alternatives"); alts != nil {
		pkgRepod.Set("alternatives", alts)
	} else {
		pkgRepod.Remove("alternatives")
	}
	return 0, pkgfile, ""
}

// readScript reads the size bytes of a script of a package. Like
// readEntry, it does not set aside more than maxPreallocate on the word
// of the header.
func readScript(r io.Reader, size int64) ([]byte, error) {
	// With the room that ReadFrom wants free for its last read, so
	// that a script of this size is not copied once more.
	b := bytes.NewBuffer(make([]byte, 0, min(size, maxPreallocate)+bytes.MinRead))
	_, err := io.CopyN(b, r, size)
	return b.Bytes(), err
}

// indexAgreeKeys are the properties of a package that a transaction
// acts on before the package is there to be read: what else is
// installed with it or refused, what it removes, which version it
// takes the place of, whether the files of the old version stay. And
// its architecture: the name of the file is made of the index's, and
// a signature is of what a file holds, not of its name.
// xbps-rindex copies them from the package into the index.
var indexAgreeKeys = []string{
	"architecture", "conflicts", "preserve", "provides", "replaces", "reverts", "run_depends", "shlib-provides",
	"shlib-requires",
}

// indexDisagrees returns the first of indexAgreeKeys that pkgRepod,
// the entry of the repository index as the transaction has it, and
// propsd, the props.plist of the verified binary package, do not have
// the same value for, or "". The index is not signed. Upstream acts on
// what it says and never asks the package.
func (h *Handle) indexDisagrees(pkgRepod, propsd *plist.Dict) string {
	self := pkgRepod.Str("pkgname") + ">=0"
	// notSelf is a copy of the array o without the package's
	// replacement of itself; nil for nothing left.
	notSelf := func(o plist.Object) plist.Object {
		a, ok := o.(*plist.Array)
		if !ok || a == nil {
			return o
		}
		n := plist.NewArray()
		for _, it := range a.Items() {
			n.Add(it)
		}
		for RemoveStringFromArray(n, self) {
		}
		if n.Len() == 0 {
			return nil
		}
		return n
	}
	for _, key := range indexAgreeKeys {
		idx, own := pkgRepod.Get(key), propsd.Get(key)
		switch key {
		case "replaces":
			// The transaction made the package replace itself.
			idx, own = notSelf(idx), notSelf(own)
		case "run_depends":
			// Dependency resolution took out of the index's array
			// what made the package depend on itself: the array
			// as it was is the one compared, so that an index
			// cannot have the walk end early with a dependency
			// the package does not have.
			if a := pkgRepod.GetArray(key); a != nil && h.selfDeps[a] != nil {
				idx = h.selfDeps[a]
			}
		}
		if idx == nil && own == nil {
			continue
		}
		if idx == nil || own == nil || !plist.Equal(idx, own) {
			return key
		}
	}
	return ""
}

// runPostRemoveScripts is run_post_remove_scripts(): the post and purge
// actions of the REMOVE scripts of packages that are gone.
func (h *Handle) runPostRemoveScripts(scripts []*plist.Dict) int {
	for _, d := range scripts {
		pkgver := d.Str("pkgver")
		script, _ := d.Get("remove-script").(plist.Data)
		for _, action := range []string{"post", "purge"} {
			if rv := h.PkgExecBuffer(script, pkgver, action, false); rv != 0 {
				h.setCbState(CbStateTransFail, rv, pkgver,
					"%s: [trans] REMOVE script failed to execute pre ACTION: %s", pkgver, cStrerror(rv))
				return rv
			}
		}
	}
	return 0
}

// TransactionCommit is xbps_transaction_commit(): run the prepared
// transaction. The result is 0, an errno, the status of a script that
// failed, or a negative errno when a binary package is not what the
// repository said.
func (h *Handle) TransactionCommit() int {
	rv := h.transactionCommit()
	if rv == 0 {
		// Whatever was unpacked is in the database on disk.
		rv = int(h.PkgdbFlush())
	}
	return rv
}

func (h *Handle) transactionCommit() int {
	if err := os.MkdirAll(h.Cachedir, 0o755); err != nil {
		rv := errno(err)
		h.setCbState(CbStateTransFail, int(rv), "", "[trans] cannot create cachedir `%s': %s", h.Cachedir, Strerror(rv))
		return int(rv)
	}
	if err := os.Chdir(h.Cachedir); err != nil {
		rv := errno(err)
		h.setCbState(CbStateTransFail, int(rv), "",
			"[trans] failed to change dir to cachedir `%s': %s", h.Cachedir, Strerror(rv))
		return int(rv)
	}
	var pkgs []*plist.Dict
	for _, o := range h.transd.GetArray("packages").Items() {
		d, _ := o.(*plist.Dict)
		pkgs = append(pkgs, d)
	}
	fetched := map[*plist.Dict]bool{}
	if rv := h.transactionFetch(pkgs, fetched); rv != 0 {
		Dbgf("[trans] failed to fetch and verify binpkgs: %s\n", cStrerror(rv))
		return rv
	}
	downloadOnly := h.Flags&FlagDownloadOnly != 0
	for _, obj := range pkgs {
		switch TransactionPkgType(obj) {
		case TransInstall, TransUpdate, TransReinstall:
			if rv := h.internalizeTrans(obj, fetched, downloadOnly); rv < 0 {
				Dbgf("[trans] failed to internalize transaction binpkgs: %s\n", cStrerror(-rv))
				return rv
			}
		}
	}
	if downloadOnly {
		return 0
	}
	h.setCbState(CbStateTransFiles, 0, "", "")
	if rv := h.transactionFiles(); rv != 0 {
		Dbgf("[trans] failed to verify transaction files: %s\n", cStrerror(rv))
		return rv
	}
	h.setCbState(CbStateTransRun, 0, "", "")
	if err := os.MkdirAll(h.Rootdir, 0o750); err != nil {
		rv := errno(err)
		h.setCbState(CbStateTransFail, int(rv), h.Rootdir,
			"[trans] failed to create rootdir `%s': %s", h.Rootdir, Strerror(rv))
		return int(rv)
	}
	if err := os.Chdir(h.Rootdir); err != nil {
		rv := errno(err)
		h.setCbState(CbStateUnpackFail, int(rv), h.Rootdir,
			"[trans] failed to chdir to rootdir `%s': %s", h.Rootdir, Strerror(rv))
		return int(rv)
	}

	// The pre action of the REMOVE script of everything that goes or
	// is replaced by another version. The scripts of the packages that
	// go are kept: their post and purge actions run when the package
	// is out of the database.
	var removeScripts []*plist.Dict
	for _, obj := range pkgs {
		pkgver, pkgname := obj.Str("pkgver"), obj.Str("pkgname")
		ttype := TransactionPkgType(obj)
		if ttype == TransInstall || ttype == TransHold || ttype == TransConfigure {
			Dbgf("xbps_transaction_commit: skipping pre-remove script for %s: %d\n", pkgver, ttype)
			continue
		}
		pkgdbPkgd := h.PkgdbGetPkg(pkgname)
		if pkgdbPkgd == nil {
			if replaced, _ := obj.GetBool("replaced"); replaced {
				continue
			}
			Dbgf("[trans] cannot find %s in pkgdb: %s\n", pkgname, Strerror(syscall.ENOENT))
			return int(syscall.ENOENT)
		}
		script := pkgdbPkgd.Get("remove-script")
		if script == nil {
			continue
		}
		update := ttype == TransUpdate
		if rv := h.PkgExecScript(pkgdbPkgd, "remove-script", "pre", update); rv != 0 {
			h.setCbState(CbStateTransFail, rv, pkgver,
				"%s: [trans] REMOVE script failed to execute pre ACTION: %s", pkgver, cStrerror(rv))
			return rv
		}
		if update {
			continue
		}
		d := plist.NewDict()
		d.SetString("pkgver", pkgdbPkgd.Str("pkgver"))
		d.Set("remove-script", script)
		removeScripts = append(removeScripts, d)
	}
	// The pre action of the INSTALL script of everything that comes.
	for _, obj := range pkgs {
		pkgver := obj.Str("pkgver")
		ttype := TransactionPkgType(obj)
		if ttype == TransRemove || ttype == TransHold {
			Dbgf("xbps_transaction_commit: skipping pre-install script for %s: %d\n", pkgver, ttype)
			continue
		}
		if rv := h.PkgExecScript(obj, "install-script", "pre", ttype == TransUpdate); rv != 0 {
			h.setCbState(CbStateTransFail, rv, pkgver,
				"%s: [trans] INSTALL script failed to execute pre ACTION: %s", pkgver, cStrerror(rv))
			return rv
		}
	}
	// Remove, unpack, register, in the transaction's order.
	for _, obj := range pkgs {
		pkgver, pkgname := obj.Str("pkgver"), obj.Str("pkgname")
		switch TransactionPkgType(obj) {
		case TransRemove:
			update, _ := obj.GetBool("remove-and-update")
			if replaced, _ := obj.GetBool("replaced"); replaced && h.PkgdbGetPkg(pkgname) == nil {
				continue
			}
			if rv := h.removePkg(pkgver, update); rv != 0 {
				Dbgf("[trans] failed to remove %s: %s\n", pkgver, cStrerror(rv))
				return rv
			}
			continue
		case TransUpdate:
			h.setCbState(CbStateUpdate, 0, pkgver, "")
			if rv := h.removePkg(pkgver, true); rv != 0 {
				h.setCbState(CbStateUpdateFail, rv, pkgver,
					"%s: [trans] failed to update package `%s'", pkgver, cStrerror(rv))
				return rv
			}
		case TransConfigure, TransHold:
			continue
		default:
			h.setCbState(CbStateInstall, 0, pkgver, "")
		}
		if rv := h.unpackBinaryPkg(obj); rv != 0 {
			Dbgf("[trans] failed to unpack %s: %s\n", pkgver, cStrerror(rv))
			return rv
		}
		if rv := h.registerPkg(obj); rv != 0 {
			Dbgf("[trans] failed to register %s: %s\n", pkgver, cStrerror(rv))
			return rv
		}
	}
	// Packages for another architecture cannot be configured here,
	// and with unpack-only they are not.
	if (h.TargetArch != "" && h.NativeArch != h.TargetArch) || h.Flags&FlagUnpackOnly != 0 {
		return 0
	}
	if rv := h.PkgdbFlush(); rv != 0 {
		return int(rv)
	}
	// As upstream: a REMOVE script that fails here is reported and
	// the transaction goes on, unless its status is negative. The
	// status is the transaction's when no package is configured after.
	rv := h.runPostRemoveScripts(removeScripts)
	if rv < 0 {
		return -rv
	}
	h.setCbState(CbStateTransConfigure, 0, "", "")
	for _, obj := range pkgs {
		pkgver := obj.Str("pkgver")
		ttype := TransactionPkgType(obj)
		if ttype == TransRemove || ttype == TransHold {
			Dbgf("xbps_transaction_commit: skipping configuration for %s: %d\n", pkgver, ttype)
			continue
		}
		update := ttype == TransUpdate
		if rv = h.ConfigurePkg(pkgver, false, update); rv != 0 {
			Dbgf("xbps_transaction_commit: configure failed for %s: %s\n", pkgver, cStrerror(rv))
			return rv
		}
		if update {
			h.setCbState(CbStateUpdateDone, 0, pkgver, "")
		} else {
			h.setCbState(CbStateInstallDone, 0, pkgver, "")
		}
	}
	return rv
}
