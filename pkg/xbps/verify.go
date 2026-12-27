package xbps

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"io"
	"os"
	"path/filepath"
	"syscall"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// Signatures in XBPS: a repository's index-meta names an RSA public
// key; the key the user accepted for that repository is stored in
// <metadir>/keys/<fingerprint>.plist; every binary package has a
// detached signature "<file>.sig2", RSASSA-PKCS1-v1_5 over the SHA-256
// of the file.
//
// Everything here fails closed. There is one answer, a bool, and it is
// true only when a signature was checked and matched: an unsigned
// repository, a key the user never imported, an unreadable or malformed
// key or signature all give false, as they do upstream.

// MinRSABits is the smallest key a signature is checked with. OpenSSL,
// and so upstream, takes any; a modulus of 512 bits was first factored
// in 1999, and a signature made with such a key says nothing about who
// made it. crypto/rsa has the same limit, but as a default that the
// GODEBUG variable takes away (rsa1024min=0): what is trusted is not
// left to the environment.
const MinRSABits = 1024

// maxSigSize is how much of a signature file is read. A signature is
// as long as the modulus of its key, and the size of a key is kept in
// 16 bits (public-key-size): 8 KiB at most. A longer file is not a
// signature, and what a repository serves under that name is not read
// into memory whole.
const maxSigSize = 64 << 10

// readSignature reads a signature file, or says that it is none.
func readSignature(sigfile string) ([]byte, error) {
	// A FIFO that nobody writes to is not waited on.
	f, err := os.OpenFile(sigfile, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil {
		return nil, err
	} else if !fi.Mode().IsRegular() {
		return nil, syscall.EINVAL
	}
	sig, err := io.ReadAll(io.LimitReader(f, maxSigSize+1))
	if err != nil {
		return nil, err
	}
	if len(sig) > maxSigSize {
		return nil, syscall.EFBIG
	}
	return sig, nil
}

// rsaVerifyHash is rsa_verify_hash(): the key is a PEM
// SubjectPublicKeyInfo ("PUBLIC KEY"), as PEM_read_bio_RSA_PUBKEY reads.
func rsaVerifyHash(uri string, pubkey, sig []byte, digest *[sha256.Size]byte) bool {
	block, _ := pem.Decode(pubkey)
	if block == nil {
		Dbgf("`%s' error reading public key: no PEM data\n", uri)
		return false
	}
	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		Dbgf("`%s' error reading public key: %s\n", uri, err)
		return false
	}
	key, ok := pub.(*rsa.PublicKey)
	if !ok {
		Dbgf("`%s' error reading public key: not an RSA key\n", uri)
		return false
	}
	if key.N.BitLen() < MinRSABits {
		Dbgf("`%s' public key of %d bits: nothing is verified with less than %d\n", uri, key.N.BitLen(), MinRSABits)
		return false
	}
	return rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], sig) == nil
}

// VerifySignature is xbps_verify_signature(): whether sigfile holds a
// signature of digest made with the key the repository declares, that
// key being taken from the user's key store and never from the
// repository itself.
func (r *Repo) VerifySignature(sigfile string, digest *[sha256.Size]byte) bool {
	if r.Idxmeta.Len() == 0 {
		Dbgf("%s: unsigned repository\n", r.URI)
		return false
	}
	declared, _ := r.Idxmeta.Get("public-key").(plist.Data)
	hexfp := Pubkey2fp(declared)
	if hexfp == "" {
		Dbgf("%s: incomplete signed repo, missing hexfp obj\n", r.URI)
		return false
	}
	// The fingerprint is hex and colons, so it cannot leave keys/.
	rkeyfile := filepath.Join(r.h.Metadir, "keys", hexfp+".plist")
	repokeyd, err := plist.DictFromFile(rkeyfile)
	if err != nil {
		Dbgf("cannot read rkey data at %s: %s\n", rkeyfile, err)
		return false
	}
	pubkey, ok := repokeyd.Get("public-key").(plist.Data)
	if !ok {
		return false
	}
	return verifyWith(r.URI, pubkey, sigfile, digest)
}

// verifyWith is the end of xbps_verify_signature(): sigfile against
// digest with the key given.
func verifyWith(uri string, pubkey []byte, sigfile string, digest *[sha256.Size]byte) bool {
	sig, err := readSignature(sigfile)
	if err != nil {
		Dbgf("can't open signature file %s: %s\n", sigfile, err)
		return false
	}
	return rsaVerifyHash(uri, pubkey, sig, digest)
}

// SignatureStands says whether sigfile holds a signature of digest made
// with pubkey, which whoever asks has from somewhere: by the rules of
// VerifySignature, but for the one that matters most, that the user
// accepted the key. It is for the owner of a repository, who wants to
// know what others will find; nothing is to be installed for it.
func SignatureStands(pubkey []byte, sigfile string, digest *[sha256.Size]byte) bool {
	return verifyWith(sigfile, pubkey, sigfile, digest)
}

// VerifyFileSignature is xbps_verify_file_signature(): fname against
// its detached signature fname.sig2.
func (r *Repo) VerifyFileSignature(fname string) bool {
	f, err := os.Open(fname)
	if err != nil {
		Dbgf("can't open file %s: %s\n", fname, err)
		return false
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		Dbgf("can't open file %s: %s\n", fname, err)
		return false
	}
	var digest [sha256.Size]byte
	h.Sum(digest[:0])
	return r.VerifySignature(fname+".sig2", &digest)
}
