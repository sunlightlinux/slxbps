package main

import (
	"bytes"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"io"
	"os"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/sunlightlinux/slxbps/internal/cstdio"
	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// pubkeyFromPrivkey is pubkey_from_privkey(): the public key as
// PEM_write_bio_RSA_PUBKEY() writes it, a SubjectPublicKeyInfo.
func pubkeyFromPrivkey(key *rsa.PrivateKey) []byte {
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return nil
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
}

// rsaSignFile is rsa_sign_file(): RSASSA-PKCS1-v1_5 over the SHA-256 of
// the file. The signature of a file under a key is always the same.
func rsaSignFile(key *rsa.PrivateKey, file string) ([]byte, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return nil, err
	}
	sig, err := rsa.SignPKCS1v15(nil, key, crypto.SHA256, h.Sum(nil))
	if err != nil {
		return nil, syscall.EINVAL
	}
	return sig, nil
}

// loadRSAKey is load_rsa_key(): the key given, or ~/.ssh/id_rsa. A key
// that cannot be read ends the program.
func loadRSAKey(privkey *string) *rsa.PrivateKey {
	var path string
	if privkey != nil {
		path = *privkey
	} else {
		home, ok := os.LookupEnv("HOME")
		if !ok {
			home = "(null)"
		}
		path = home + "/.ssh/id_rsa"
	}
	key, err := loadRSAPrivkey(path)
	if err != nil {
		xbps.Errorf("%s: failed to read the RSA privkey\n", progname)
		cstdio.Exit(1)
	}
	return key
}

// signRepo is sign_repo(): put the public key and the signer's name in
// the repository's index-meta, unless they are there already. The
// result is 0, a negative errno or -1.
func signRepo(h *xbps.Handle, repodir string, privkey, signedby *string, compression string) int {
	repoarch := h.Arch()
	if signedby == nil {
		xbps.Errorf("--signedby unset! cannot initialize signed repository\n")
		return -1
	}
	repo, e := h.RepoOpen(repodir)
	if repo == nil {
		xbps.Errorf("%s: cannot read repository data: %s\n", progname, xbps.Strerror(e))
		return -int(e)
	}
	if repo.Idx.Len() == 0 {
		xbps.Errorf("%s: invalid repository, exiting!\n", progname)
		return -int(syscall.EINVAL)
	}

	key := loadRSAKey(privkey)
	buf := pubkeyFromPrivkey(key)
	if buf == nil {
		return -int(syscall.EINVAL)
	}
	data := plist.Data(buf)
	pubkeysize := uint64(uint16(key.Size() * 8))

	flush := false
	if repo.Idxmeta == nil {
		flush = true
	} else {
		if rpubkey, ok := repo.Idxmeta.Get("public-key").(plist.Data); !ok || !bytes.Equal(rpubkey, data) {
			flush = true
		}
		if n, ok := repo.Idxmeta.GetNumber("public-key-size"); !ok || n.Uint64() != pubkeysize {
			flush = true
		}
		if rsignedby, ok := repo.Idxmeta.GetString("signature-by"); !ok || rsignedby != *signedby {
			flush = true
		}
	}
	if !flush {
		return 0
	}

	meta := plist.NewDict()
	meta.Set("public-key", data)
	meta.Set("public-key-size", plist.Uint(pubkeysize))
	meta.SetString("signature-by", *signedby)
	meta.SetString("signature-type", "rsa")

	lock, e := xbps.RepoLock(repodir, repoarch)
	if e != 0 {
		xbps.Errorf("cannot lock repository: %s\n", xbps.Strerror(e))
		return int(e)
	}
	// What is written back is the index as it is now that nobody else
	// writes it. Upstream writes the one it read before it had the lock,
	// and the packages another xbps-rindex added while it waited, or
	// while it asked for the passphrase, are gone from the repository.
	if repo, e = h.RepoOpen(repodir); repo == nil {
		xbps.Errorf("%s: cannot read repository data: %s\n", progname, xbps.Strerror(e))
		xbps.RepoUnlock(repodir, repoarch, lock)
		return -int(e)
	}
	r := repodataFlush(repodir, repoarch, repo.Index, repo.Stage, meta, compression)
	xbps.RepoUnlock(repodir, repoarch, lock)
	if r < 0 {
		xbps.Errorf("failed to write repodata: %s\n", xbps.Strerror(syscall.Errno(-r)))
		return r
	}
	s := "s"
	if repo.Idx.Len() == 1 {
		s = ""
	}
	cstdio.Printf("Initialized signed repository (%d package%s)\n", repo.Idx.Len(), s)
	return 0
}

// signPkg is sign_pkg(): write the signature of a package beside it, as
// "<file>.sig2".
func signPkg(binpkg string, privkey *string, force bool) int {
	sigfile := binpkg + ".sig2"
	if !force && unix.Access(sigfile, unix.R_OK) == nil {
		xbps.Verbosef("skipping %s, file signature found.\n", binpkg)
		return 0
	}
	key := loadRSAKey(privkey)
	sig, err := rsaSignFile(key, binpkg)
	if err != nil {
		xbps.Errorf("failed to sign %s: %s\n", binpkg, xbps.Strerror(xbps.Errno(err)))
		return int(syscall.EINVAL)
	}
	// With force the signature is opened, not created: there has to
	// be one already. As upstream.
	flags := unix.O_WRONLY | unix.O_TRUNC
	if !force {
		flags |= unix.O_CREAT
	}
	fd, err := unix.Open(sigfile, flags, 0644)
	if err != nil {
		xbps.Errorf("failed to create %s: %s\n", sigfile, xbps.Strerror(xbps.Errno(err)))
		return int(syscall.EINVAL)
	}
	defer unix.Close(fd)
	if n, err := unix.Write(fd, sig); n != len(sig) {
		xbps.Errorf("failed to write %s: %s\n", sigfile, xbps.Strerror(xbps.Errno(err)))
		return int(syscall.EINVAL)
	}
	cstdio.Printf("signed successfully %s\n", binpkg)
	return 0
}

// signPkgs is sign_pkgs(): stop at the first package that fails.
func signPkgs(h *xbps.Handle, args []string, privkey *string, force bool) int {
	for _, binpkg := range args {
		if rv := signPkg(binpkg, privkey, force); rv != 0 {
			return rv
		}
	}
	return 0
}
