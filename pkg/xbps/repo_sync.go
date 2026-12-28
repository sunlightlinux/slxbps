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
			"[reposync] failed to fetch file `%s': %s", repodata, fetchFailureString(err))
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

// notInSigner is where the name of a signer is cut, in the text that
// signerSearched makes of it: the word "fingerprint"; one of the others
// that a digest goes by, with two or many hexadecimal digits after it; and three
// blanks, of any kind, which move what follows them. More than three
// pairs of digits are pairsIn's. What stands for an i is asked for here
// and not in looksLike: a 1 is a digit of those pairs too.
var notInSigner = regexp.MustCompile(`f[i1l|]nger[^0-9a-z]*pr[i1l|]nt` +
	`|\b(?:key[^0-9a-z]*[i1l|]d|sha[^0-9a-z]*(?:256|1)|md5|d[i1l|]gest|hash)[^0-9a-z]+(?:[0-9a-f]{2}|[0-9a-f]{8,})\b` +
	`|[\s\pZ\x{2800}\x{3164}\x{ffa0}\x{115f}\x{1160}]{3}`)

var (
	signerWord = regexp.MustCompile(`[0-9a-z]+`)
	signerDate = regexp.MustCompile(`\b[0-9]{4}[-/.](?:0[1-9]|1[0-2])[-/.](?:0[1-9]|[12][0-9]|3[01])\b`)
)

// looksLike are letters that are read as the one of ASCII before them.
var looksLike = func() map[rune]rune {
	m := map[rune]rune{}
	for _, l := range []string{
		"aáàâäãåāăąа", "cçćčс", "dďđԁ", "eéèêëēĕėęěе", "fƒ", "gĝğġģɡ", "hĥħһ",
		"iıíìîïĩīĭįǐіɪ", "kķк", "nñńņňո", "pр", "rŕŗř", "sśŝşšѕ", "tţťŧт", "yýÿу",
	} {
		r := []rune(l)
		for _, x := range r[1:] {
			m[x] = r[0]
		}
	}
	return m
}()

// signerSearched is a name as notInSigner and pairsIn look at it: in
// lower case, without what does not show and the marks over and under
// letters, the wide forms and looksLike as the letters and digits they
// are read as. at has, for each byte of it, where in name it is from.
func signerSearched(name string) (text string, at []int) {
	var b strings.Builder
	for i, r := range name {
		blank := strings.ContainsRune("\u115f\u1160\u3164\uffa0", r)
		if !blank && unicode.In(r, unicode.Mn, unicode.Me, unicode.Cf, unicode.Other_Default_Ignorable_Code_Point) {
			continue
		}
		if r >= 0xff01 && r <= 0xff5e {
			r -= 0xff01 - '!'
		}
		r = unicode.ToLower(r)
		if l, ok := looksLike[r]; ok {
			r = l
		}
		for range utf8.RuneLen(r) {
			at = append(at, i)
		}
		b.WriteRune(r)
	}
	return b.String(), at
}

// pairsIn is where four or more pairs of hexadecimal digits begin that
// have no other letter or digit between them, whatever else is there: a
// colon, one of the signs that look like it, a hyphen, a blank. A time
// has three; the year, month and day of a date are not counted.
func pairsIn(text string) int {
	text = signerDate.ReplaceAllStringFunc(text, func(d string) string { return strings.Repeat("x", len(d)) })
	first, n := -1, 0
	for _, w := range signerWord.FindAllStringIndex(text, -1) {
		if w[1]-w[0] != 2 || strings.Trim(text[w[0]:w[1]], "0123456789abcdef") != "" {
			n = 0
			continue
		}
		if n++; n == 1 {
			first = w[0]
		}
		if n == 4 {
			return first
		}
	}
	return -1
}

// SignerShown is a signer's name as it is shown to somebody who decides
// about a key, or looks at those accepted: whole, or cut, with "..." at
// its end. The name is the repository's to choose, and a terminal breaks
// a long line: where the text before the name fills its lines, or blanks
// in the name do, what comes next stands at the beginning of a line, as
// the fingerprint of the key does. So the name is cut where one of
// notInSigner or pairsIn begins; at a character that turns the direction
// of the text; and when it is longer than maxSignerShown.
//
// This is a filter and no guarantee: there is more that looks like a
// fingerprint than is known here. See doc/divergences.md.
//
// The name may be as long as an index may be, and it is asked about before
// anything vouches for it: only its beginning is looked at, as far as it
// can be shown and signerAhead beyond, for what begins there.
func SignerShown(name string) string {
	name, whole := signerStart(name)
	end := len(name)
	if i := strings.IndexFunc(name, func(r rune) bool { return unicode.Is(unicode.Bidi_Control, r) }); i >= 0 {
		end = i
	}
	text, at := signerSearched(name[:end])
	if m := notInSigner.FindStringIndex(text); m != nil {
		end = at[m[0]]
	}
	if i := pairsIn(text); i >= 0 {
		end = min(end, at[i])
	}
	cut := name[:end]
	if utf8.RuneCountInString(cut) > maxSignerShown {
		cut = string([]rune(cut)[:maxSignerShown-len("...")])
	} else if whole && end == len(name) {
		return name
	}
	return cut + "..."
}

// signerAhead is how many bytes of a name are searched after the last
// character of it that can be shown.
const signerAhead = 256

// signerStart is what SignerShown looks at of a name, and whether that is
// all of it. When it is not, it has more characters than are shown.
func signerStart(name string) (start string, whole bool) {
	n := 0
	for i := range name {
		if n++; n <= maxSignerShown+1 {
			continue
		}
		end := i + signerAhead
		if end >= len(name) {
			break
		}
		// Not in the middle of a character, unless it is none.
		for k := 0; k < utf8.UTFMax-1 && !utf8.RuneStart(name[end]); k++ {
			end--
		}
		return name[:end], false
	}
	return name, true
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
