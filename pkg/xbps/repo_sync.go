package xbps

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"unicode"
	"unicode/utf8"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// RepoSync is xbps_repo_sync(): bring the cached index of a remote
// repository up to date. It returns -1 on error, and 0 when the index
// was downloaded or was already current; a local repository needs no
// cache and is 0 too.
//
// The index is stored as <metadir>/<repository string>/<arch>-repodata,
// readable by everybody whatever the caller's umask, because
// unprivileged users query what root synchronised.
//
// Upstream changes into that directory to download; here the path is
// given in full and the working directory is left alone.
func (h *Handle) RepoSync(uri string) int {
	if !IsRemote(uri) {
		return 0
	}
	fixed, ok := RemoteRepoString(uri)
	if !ok {
		return -1
	}
	lrepodir := filepath.Join(h.Metadir, fixed)

	prev := syscall.Umask(0o22)
	defer syscall.Umask(prev)
	if err := os.MkdirAll(lrepodir, 0o755); err != nil {
		h.setCbState(CbStateReposyncFail, int(Errno(err)), "",
			"[reposync] failed to create repodir `%s': %s", lrepodir, Strerror(Errno(err)))
		return -1
	}
	// As upstream, the file is fetched into the current directory.
	if err := os.Chdir(lrepodir); err != nil {
		h.setCbState(CbStateReposyncFail, int(Errno(err)), "",
			"[reposync] failed to change dir to repodir `%s': %s", lrepodir, Strerror(Errno(err)))
		return -1
	}
	name := h.Arch() + "-repodata"
	repodata := uri + "/" + name

	h.setCbState(CbStateReposync, 0, repodata, "")
	rv, err := h.FetchFileDest(repodata, name)
	if rv == FetchFailed {
		h.setCbState(CbStateReposyncFail, fetchErrCode(err), "",
			"[reposync] failed to fetch file `%s': %s", repodata, FetchErrorString(err))
		return -1
	}
	return 0
}

// fetchErrCode is what upstream passes with a failed sync: libfetch's
// error code when the transfer failed, errno otherwise. libfetch's
// codes are its own small enumeration; the HTTP status says more and is
// what a client here gets.
func fetchErrCode(err error) int {
	var fe *FetchError
	if errors.As(err, &fe) {
		return fe.Status
	}
	return int(Errno(err))
}

// RpoolSync is xbps_rpool_sync(): synchronise every repository of the
// pool, or only uri when it is not empty. A repository that fails is
// reported through the state callback and does not stop the others.
func (h *Handle) RpoolSync(uri string) int {
	for _, repouri := range h.Repositories {
		if uri != "" && repouri != uri {
			continue
		}
		if h.RepoSync(repouri) == -1 {
			Dbgf("[rpool] `%s' failed to fetch repository data\n", repouri)
		}
	}
	return 0
}

// Printable says whether s can be shown on a terminal as it is: no
// control character of ASCII (escape, carriage return, newline,
// backspace, ...) or of the C1 set, in UTF-8 or as a byte of its own.
func Printable(s string) bool {
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && n == 1 {
			r = rune(s[i])
		}
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) {
			return false
		}
		i += n
	}
	return true
}

// maxSignerShown is how many characters of a signer's name are shown: one
// less than "Fingerprint: " and a fingerprint have.
const maxSignerShown = len("Fingerprint: ") + 16*3 - 1 - 1

// notInSigner is where the name of a signer is cut: what reads as a
// fingerprint, the word or three pairs of hexadecimal digits, and three
// blanks, of any kind, which move what follows them.
var notInSigner = regexp.MustCompile(`(?i)fingerprint|[0-9a-f]{2}(?::[0-9a-f]{2}){2}|[\s\pZ\x{2800}\x{3164}\x{ffa0}\x{115f}\x{1160}]{3}`)

// SignerShown is a signer's name as it is shown to somebody who decides
// about a key, or looks at those accepted: whole, or cut, with "..." at
// its end. The name is the repository's to choose, and a terminal breaks
// a long line: where the text before the name fills its lines, or blanks
// in the name do, what comes next stands at the beginning of a line, as
// the fingerprint of the key does. So the name is cut where one of
// notInSigner begins, seen without the characters that do not show; at a
// character that turns the direction of the text; and when it is longer
// than maxSignerShown. Letters of another script that look like those of
// the word are not known here.
func SignerShown(name string) string {
	var seen strings.Builder
	var at []int // where in name each byte of seen is from
	end := len(name)
	for i, r := range name {
		if unicode.Is(unicode.Bidi_Control, r) {
			end = i
			break
		}
		if unicode.In(r, unicode.Cf, unicode.Variation_Selector, unicode.Other_Default_Ignorable_Code_Point) && !strings.ContainsRune("\u115f\u1160\u3164\uffa0", r) {
			continue
		}
		for range utf8.RuneLen(r) {
			at = append(at, i)
		}
		seen.WriteRune(r)
	}
	if m := notInSigner.FindStringIndex(seen.String()); m != nil {
		end = at[m[0]]
	}
	cut := name[:end]
	if utf8.RuneCountInString(cut) > maxSignerShown {
		cut = string([]rune(cut)[:maxSignerShown-len("...")])
	} else if end == len(name) {
		return name
	}
	return cut + "..."
}

// KeyImport is xbps_repo_key_import(): store the public key a signed
// repository declares, if the user agrees.
//
// This is the one place where trust is decided. The key arrives in the
// repository's own index, so anybody who can serve an index can propose
// a key; it becomes trusted only when the state callback is shown its
// fingerprint and the signer's name (CbStateRepoKeyImport) and answers
// with a positive number. No callback, or any other answer, is EAGAIN
// and nothing is written. A key already stored is not asked about
// again, and is never replaced.
//
// It returns 0 for an unsigned repository: there is nothing to import,
// and nothing from it will verify either.
func (r *Repo) KeyImport() syscall.Errno {
	if r.Idxmeta.Len() == 0 {
		Dbgf("[repo] `%s' unsigned repository!\n", r.URI)
		return 0
	}
	signedby, hasSigner := r.Idxmeta.GetString("signature-by")
	size, _ := r.Idxmeta.GetNumber("public-key-size")
	pubkey, isData := r.Idxmeta.Get("public-key").(plist.Data)
	// The size is read as a uint16 upstream; out of that range is absent.
	if !hasSigner || !isData || size.Int64() <= 0 || size.Int64() > 0xffff {
		Dbgf("[repo] `%s': incomplete signed repository (missing objs)\n", r.URI)
		return syscall.EINVAL
	}
	hexfp := Pubkey2fp(pubkey)
	if hexfp == "" {
		return syscall.EINVAL
	}
	dbkeyd := filepath.Join(r.h.Metadir, "keys")
	rkeyfile := filepath.Join(dbkeyd, hexfp+".plist")
	if _, err := plist.DictFromFile(rkeyfile); err == nil {
		Dbgf("[repo] `%s' public key already stored.\n", r.URI)
		return 0
	}
	// The name is shown to the user above the fingerprint, in the one
	// question that decides what is trusted, and it is the index's to
	// choose: with control characters in it a terminal would show
	// another fingerprint and another question than the ones asked.
	if !Printable(signedby) {
		Dbgf("[repo] `%s': signature-by has control characters\n", r.URI)
		return syscall.EINVAL
	}
	if r.h.setCbState(CbStateRepoKeyImport, 0, hexfp,
		"`%s' repository has been RSA signed by \"%s\"", r.URI, SignerShown(signedby)) <= 0 {
		return syscall.EAGAIN
	}
	if err := os.MkdirAll(dbkeyd, 0o755); err != nil {
		Dbgf("[repo] `%s' cannot create %s: %s\n", r.URI, dbkeyd, Strerror(Errno(err)))
		return Errno(err)
	}
	repokeyd := plist.NewDict()
	repokeyd.Set("public-key", pubkey)
	repokeyd.Set("public-key-size", plist.Uint(uint64(size.Int64())))
	repokeyd.SetString("signature-by", signedby)
	if err := plist.WriteFile(rkeyfile, repokeyd); err != nil {
		Dbgf("[repo] `%s' failed to externalize %s: %s\n", r.URI, rkeyfile, Strerror(Errno(err)))
		return Errno(err)
	}
	return 0
}
