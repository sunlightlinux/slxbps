package main

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/des"
	"crypto/pbkdf2"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"errors"
	"hash"
	"os"
	"os/signal"
	"unicode/utf16"

	"golang.org/x/crypto/scrypt"
	"golang.org/x/sys/unix"

	"github.com/sunlightlinux/slxbps/internal/ccrash"
)

// Reading the private key, as OpenSSL's PEM_read_RSAPrivateKey() does
// for upstream: the first private key of a PEM file, in the traditional
// form ("RSA PRIVATE KEY") or as PKCS #8 ("PRIVATE KEY"), plain or
// encrypted, in which case the passphrase is the value of
// XBPS_PASSPHRASE or, without it, asked for on the terminal.
//
// Nothing here says why a key could not be read: upstream has one
// message for all of it, and an error that quotes what it was parsing
// would be quoting a key.

var errPrivkey = errors.New("cannot read the private key")

var (
	oidPBES2       = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 5, 13}
	oidPBKDF2      = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 5, 12}
	oidPBESHA13DES = asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 12, 1, 3}
	oidScrypt      = asn1.ObjectIdentifier{1, 3, 6, 1, 4, 1, 11591, 4, 11}
	oidHMACSHA1    = asn1.ObjectIdentifier{1, 2, 840, 113549, 2, 7}
	oidHMACSHA224  = asn1.ObjectIdentifier{1, 2, 840, 113549, 2, 8}
	oidHMACSHA256  = asn1.ObjectIdentifier{1, 2, 840, 113549, 2, 9}
	oidHMACSHA384  = asn1.ObjectIdentifier{1, 2, 840, 113549, 2, 10}
	oidHMACSHA512  = asn1.ObjectIdentifier{1, 2, 840, 113549, 2, 11}
	oidAES128CBC   = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 1, 2}
	oidAES192CBC   = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 1, 22}
	oidAES256CBC   = asn1.ObjectIdentifier{2, 16, 840, 1, 101, 3, 4, 1, 42}
	oidDESEDE3CBC  = asn1.ObjectIdentifier{1, 2, 840, 113549, 3, 7}
)

type encryptedPrivateKeyInfo struct {
	Algo pkix.AlgorithmIdentifier
	Data []byte
}

type pbes2Params struct {
	KDF    pkix.AlgorithmIdentifier
	Cipher pkix.AlgorithmIdentifier
}

type pbkdf2Params struct {
	Salt       []byte
	Iterations int
	KeyLength  int                      `asn1:"optional"`
	PRF        pkix.AlgorithmIdentifier `asn1:"optional"`
}

type scryptParams struct {
	Salt      []byte
	N, R, P   int
	KeyLength int `asn1:"optional"`
}

// decryptPKCS8 opens an EncryptedPrivateKeyInfo made with PBES2:
// PBKDF2 or scrypt, and AES or triple DES in CBC mode, which is what
// OpenSSL writes.
func decryptPKCS8(der []byte, passphrase string) ([]byte, error) {
	var info encryptedPrivateKeyInfo
	if rest, err := asn1.Unmarshal(der, &info); err != nil || len(rest) != 0 {
		return nil, errPrivkey
	}
	if info.Algo.Algorithm.Equal(oidPBESHA13DES) {
		return decryptPKCS12PBE(info, passphrase)
	}
	if !info.Algo.Algorithm.Equal(oidPBES2) {
		return nil, errPrivkey
	}
	var params pbes2Params
	if _, err := asn1.Unmarshal(info.Algo.Parameters.FullBytes, &params); err != nil {
		return nil, errPrivkey
	}
	var iv []byte
	if _, err := asn1.Unmarshal(params.Cipher.Parameters.FullBytes, &iv); err != nil {
		return nil, errPrivkey
	}
	keylen := 0
	newCipher := aes.NewCipher
	switch {
	case params.Cipher.Algorithm.Equal(oidAES128CBC):
		keylen = 16
	case params.Cipher.Algorithm.Equal(oidAES192CBC):
		keylen = 24
	case params.Cipher.Algorithm.Equal(oidAES256CBC):
		keylen = 32
	case params.Cipher.Algorithm.Equal(oidDESEDE3CBC):
		keylen, newCipher = 24, des.NewTripleDESCipher
	default:
		return nil, errPrivkey
	}
	var key []byte
	switch {
	case params.KDF.Algorithm.Equal(oidPBKDF2):
		var kdf pbkdf2Params
		if _, err := asn1.Unmarshal(params.KDF.Parameters.FullBytes, &kdf); err != nil {
			return nil, errPrivkey
		}
		var prf func() hash.Hash
		switch {
		case len(kdf.PRF.Algorithm) == 0, kdf.PRF.Algorithm.Equal(oidHMACSHA1):
			prf = sha1.New
		case kdf.PRF.Algorithm.Equal(oidHMACSHA224):
			prf = sha256.New224
		case kdf.PRF.Algorithm.Equal(oidHMACSHA256):
			prf = sha256.New
		case kdf.PRF.Algorithm.Equal(oidHMACSHA384):
			prf = sha512.New384
		case kdf.PRF.Algorithm.Equal(oidHMACSHA512):
			prf = sha512.New
		default:
			return nil, errPrivkey
		}
		if kdf.Iterations <= 0 || kdf.Iterations > 100000000 {
			return nil, errPrivkey
		}
		var err error
		if key, err = pbkdf2.Key(prf, passphrase, kdf.Salt, kdf.Iterations, keylen); err != nil {
			return nil, errPrivkey
		}
	case params.KDF.Algorithm.Equal(oidScrypt):
		var kdf scryptParams
		if _, err := asn1.Unmarshal(params.KDF.Parameters.FullBytes, &kdf); err != nil {
			return nil, errPrivkey
		}
		var err error
		if key, err = scrypt.Key([]byte(passphrase), kdf.Salt, kdf.N, kdf.R, kdf.P, keylen); err != nil {
			return nil, errPrivkey
		}
	default:
		return nil, errPrivkey
	}
	return decryptCBC(newCipher, key, iv, info.Data)
}

// decryptCBC takes the padding off as well.
func decryptCBC(newCipher func([]byte) (cipher.Block, error), key, iv, data []byte) ([]byte, error) {
	block, err := newCipher(key)
	if err != nil {
		return nil, errPrivkey
	}
	bs := block.BlockSize()
	if len(iv) != bs || len(data) == 0 || len(data)%bs != 0 {
		return nil, errPrivkey
	}
	out := make([]byte, len(data))
	cipher.NewCBCDecrypter(block, iv).CryptBlocks(out, data)
	pad := int(out[len(out)-1])
	if pad == 0 || pad > bs || !bytes.Equal(out[len(out)-pad:], bytes.Repeat([]byte{byte(pad)}, pad)) {
		return nil, errPrivkey
	}
	return out[:len(out)-pad], nil
}

type pkcs12PBEParams struct {
	Salt       []byte
	Iterations int
}

// decryptPKCS12PBE opens what "openssl pkcs8 -v1 PBE-SHA1-3DES" writes:
// triple DES with the key and the vector derived as PKCS #12 does it
// (RFC 7292, appendix B), the one of the old schemes that OpenSSL 3
// still reads without its legacy provider.
func decryptPKCS12PBE(info encryptedPrivateKeyInfo, passphrase string) ([]byte, error) {
	var params pkcs12PBEParams
	if _, err := asn1.Unmarshal(info.Algo.Parameters.FullBytes, &params); err != nil {
		return nil, errPrivkey
	}
	if params.Iterations <= 0 || params.Iterations > 100000000 {
		return nil, errPrivkey
	}
	// The passphrase as a BMPString, with its terminator.
	var pass []byte
	for _, r := range utf16.Encode([]rune(passphrase)) {
		pass = append(pass, byte(r>>8), byte(r))
	}
	pass = append(pass, 0, 0)
	key := pkcs12KDF(pass, params.Salt, 1, params.Iterations, 24)
	iv := pkcs12KDF(pass, params.Salt, 2, params.Iterations, 8)
	return decryptCBC(des.NewTripleDESCipher, key, iv, info.Data)
}

// pkcs12KDF is the key derivation of PKCS #12 with SHA-1.
func pkcs12KDF(pass, salt []byte, id byte, iterations, size int) []byte {
	const v, u = 64, sha1.Size
	fill := func(b []byte) []byte {
		if len(b) == 0 {
			return nil
		}
		out := make([]byte, v*((len(b)+v-1)/v))
		for i := range out {
			out[i] = b[i%len(b)]
		}
		return out
	}
	d := bytes.Repeat([]byte{id}, v)
	i := append(fill(salt), fill(pass)...)
	var out []byte
	for len(out) < size {
		a := sha1.Sum(append(append([]byte{}, d...), i...))
		for n := 1; n < iterations; n++ {
			a = sha1.Sum(a[:])
		}
		out = append(out, a[:]...)
		b := fill(a[:])[:v]
		for j := 0; j < len(i); j += v {
			carry := uint(1)
			for k := v - 1; k >= 0; k-- {
				carry += uint(i[j+k]) + uint(b[k])
				i[j+k] = byte(carry)
				carry >>= 8
			}
		}
	}
	return out[:size]
}

// askPassphrase is OpenSSL's default passphrase callback: ask on the
// controlling terminal, without echo, or, when there is none, on the
// standard error and read the standard input. A line has to end: at the
// end of the input there is no passphrase, and the question is put
// twice before that is accepted, as OpenSSL 3 does. A signal, Ctrl-C say,
// counts as such an end: the second one ends the tool with its message.
func askPassphrase() (string, bool) {
	in, out := os.Stdin, os.Stderr
	if tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0); err == nil {
		defer tty.Close()
		in, out = tty, tty
	}
	for range 2 {
		if line, ok := readPassphrase(in, out); ok {
			return line, true
		}
	}
	return "", false
}

// interrupted is closed, for reading, at the first signal that comes
// while the passphrase is asked for, until stop is called. OpenSSL has a
// handler for the signals then: one ends the reading, so that the
// terminal gets its echo back, and the process goes on. Those that are
// not here end or stop the process in C as well, or nobody sends them.
func interrupted() (wake *os.File, stop func()) {
	wake, w, err := os.Pipe()
	if err != nil {
		return nil, func() {}
	}
	c := make(chan os.Signal, 1)
	putBack := ccrash.NotifyDefault(c, unix.SIGQUIT, unix.SIGTSTP)
	signal.Notify(c, unix.SIGHUP, unix.SIGINT, unix.SIGTERM, unix.SIGALRM)
	ended := make(chan struct{})
	go func() {
		<-c
		w.Close()
		close(ended)
	}()
	return wake, func() {
		putBack()
		signal.Stop(c)
		close(c)
		<-ended
		wake.Close()
	}
}

func readPassphrase(in, out *os.File) (string, bool) {
	fd := int(in.Fd())
	wake, stop := interrupted()
	defer stop()
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}, {Fd: -1}}
	if wake != nil {
		fds[1].Fd = int32(wake.Fd())
	}
	out.WriteString("Enter PEM pass phrase:")
	// A job in the background may not change the terminal nor read from
	// it: SIGTTOU ends the reading then.
	if job, err := unix.IoctlGetInt(fd, unix.TIOCGPGRP); err == nil && job != unix.Getpgrp() {
		out.WriteString("\n")
		return "", false
	}
	old, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	if err == nil {
		noecho := *old
		noecho.Lflag &^= unix.ECHO
		unix.IoctlSetTermios(fd, unix.TCSETS, &noecho)
		defer unix.IoctlSetTermios(fd, unix.TCSETS, old)
	}
	var line []byte
	var c [1]byte
	ok := false
	for {
		if _, err := unix.Poll(fds, -1); err == unix.EINTR {
			continue
		}
		if fds[1].Revents != 0 {
			break
		}
		n, err := in.Read(c[:])
		if n == 1 && c[0] == '\n' {
			ok = true
			break
		}
		if n != 1 || err != nil {
			break
		}
		line = append(line, c[0])
	}
	out.WriteString("\n")
	return string(line), ok
}

// loadRSAPrivkey is load_rsa_privkey().
func loadRSAPrivkey(path string) (*rsa.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, errPrivkey
	}
	passphrase, havePass := os.LookupEnv("XBPS_PASSPHRASE")
	getPass := func() (string, bool) {
		if !havePass {
			passphrase, havePass = askPassphrase()
		}
		return passphrase, havePass
	}
	for {
		var block *pem.Block
		block, data = pem.Decode(data)
		if block == nil {
			return nil, errPrivkey
		}
		der := block.Bytes
		switch block.Type {
		case "RSA PRIVATE KEY", "PRIVATE KEY", "ENCRYPTED PRIVATE KEY":
		case "EC PRIVATE KEY", "DSA PRIVATE KEY":
			// A private key, but not one to sign with: the RSA key
			// that may follow it is not looked for.
			return nil, errPrivkey
		default:
			// Something else in front of the key, a certificate say.
			continue
		}
		if x509.IsEncryptedPEMBlock(block) { //nolint:staticcheck // the format OpenSSL reads
			pass, ok := getPass()
			if !ok {
				return nil, errPrivkey
			}
			der, err = x509.DecryptPEMBlock(block, []byte(pass)) //nolint:staticcheck
			if err != nil {
				return nil, errPrivkey
			}
		}
		if block.Type == "ENCRYPTED PRIVATE KEY" {
			pass, ok := getPass()
			if !ok {
				return nil, errPrivkey
			}
			if der, err = decryptPKCS8(der, pass); err != nil {
				return nil, errPrivkey
			}
		}
		if block.Type == "RSA PRIVATE KEY" {
			if key, err := x509.ParsePKCS1PrivateKey(der); err == nil {
				return key, nil
			}
			return nil, errPrivkey
		}
		key, err := x509.ParsePKCS8PrivateKey(der)
		if err != nil {
			return nil, errPrivkey
		}
		if rsaKey, ok := key.(*rsa.PrivateKey); ok {
			return rsaKey, nil
		}
		return nil, errPrivkey
	}
}
