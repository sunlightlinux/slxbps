package xbps

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/pem"
	"testing"
)

// FuzzPubkey: the public key of a repository comes with its index, the
// signature from beside the package. Neither a key nor a signature
// that is not the right one verifies.
func FuzzPubkey(f *testing.F) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		f.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		f.Fatal(err)
	}
	good := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	f.Add(good, []byte("signature"))
	f.Add(der, []byte{})
	f.Add([]byte("-----BEGIN PUBLIC KEY-----\n-----END PUBLIC KEY-----\n"), make([]byte, 256))
	f.Fuzz(func(t *testing.T, pubkey, sig []byte) {
		fp := Pubkey2fp(pubkey)
		if fp != "" && len(fp) != 47 {
			t.Fatalf("fingerprint %q", fp)
		}
		var digest [sha256.Size]byte
		if rsaVerifyHash("/r", pubkey, sig, &digest) {
			t.Fatalf("a signature of nothing verifies with %q", pubkey)
		}
	})
}
