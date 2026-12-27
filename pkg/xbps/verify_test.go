package xbps

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"os"
	"path/filepath"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

const voidKey = "60:ae:0c:d6:f0:95:17:80:bc:93:46:7a:89:af:a3:2d.plist"

// A signature the Void build servers made, checked with the key Void
// ships: zlib-1.4_1.x86_64.xbps, whose SHA-256 is below, and its .sig2
// as downloaded by the C xbps. This is what says the scheme here is the
// one OpenSSL's RSA_verify(NID_sha256) implements, not just a scheme
// that agrees with itself.
func TestVerifyRealVoidSignature(t *testing.T) {
	keyd, err := plist.DictFromFile(filepath.Join("..", "..", "data", voidKey))
	if err != nil {
		t.Fatal(err)
	}
	metadir := t.TempDir()
	if err := os.Mkdir(filepath.Join(metadir, "keys"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := plist.WriteFile(filepath.Join(metadir, "keys", voidKey), keyd); err != nil {
		t.Fatal(err)
	}
	meta := plist.NewDict()
	meta.Set("public-key", keyd.Get("public-key"))
	r := &Repo{h: &Handle{Metadir: metadir}, URI: "test", Idxmeta: meta}

	var digest [sha256.Size]byte
	hex.Decode(digest[:], []byte("935573b214b3abf609dfd55832031cbd49d6219f03ee1ce828d97625b898b5d6"))
	sig := filepath.Join("testdata", "zlib-1.4_1.x86_64.xbps.sig2")
	if !r.VerifySignature(sig, &digest) {
		t.Fatal("a genuine Void signature does not verify")
	}
	digest[0] ^= 1
	if r.VerifySignature(sig, &digest) {
		t.Fatal("the signature verifies for a different digest")
	}
}

type signer struct {
	key *rsa.PrivateKey
	pem []byte
}

func newSigner(t *testing.T) signer {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	return signer{key, pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})}
}

func (s signer) sign(t *testing.T, content []byte) []byte {
	t.Helper()
	d := sha256.Sum256(content)
	sig, err := rsa.SignPKCS1v15(rand.Reader, s.key, crypto.SHA256, d[:])
	if err != nil {
		t.Fatal(err)
	}
	return sig
}

// store imports the key into metadir, as accepting a repository's key
// does.
func (s signer) store(t *testing.T, metadir string) {
	t.Helper()
	d := plist.NewDict()
	d.Set("public-key", plist.Data(s.pem))
	path := filepath.Join(metadir, "keys", Pubkey2fp(s.pem)+".plist")
	os.MkdirAll(filepath.Dir(path), 0o755)
	if err := plist.WriteFile(path, d); err != nil {
		t.Fatal(err)
	}
}

func (s signer) repo(metadir string) *Repo {
	meta := plist.NewDict()
	meta.Set("public-key", plist.Data(s.pem))
	return &Repo{h: &Handle{Metadir: metadir}, URI: "test", Idxmeta: meta}
}

// Every way of not having a valid signature gives false. The cases are
// the attacks and accidents a package manager meets: a modified
// package, a signature by somebody else, a repository that names a key
// the user never accepted, and a repository that brings its own key.
func TestVerifyFileSignatureFailsClosed(t *testing.T) {
	trusted, other := newSigner(t), newSigner(t)
	content := []byte("a binary package")

	setup := func(t *testing.T) (metadir, pkg string) {
		metadir = t.TempDir()
		pkg = filepath.Join(t.TempDir(), "foo-1.0_1.x86_64.xbps")
		os.WriteFile(pkg, content, 0o644)
		os.WriteFile(pkg+".sig2", trusted.sign(t, content), 0o644)
		trusted.store(t, metadir)
		return
	}

	t.Run("valid", func(t *testing.T) {
		metadir, pkg := setup(t)
		if !trusted.repo(metadir).VerifyFileSignature(pkg) {
			t.Fatal("valid signature refused")
		}
	})
	for name, breakIt := range map[string]func(t *testing.T, metadir, pkg string) *Repo{
		"package modified": func(t *testing.T, metadir, pkg string) *Repo {
			os.WriteFile(pkg, append([]byte("x"), content...), 0o644)
			return trusted.repo(metadir)
		},
		"package truncated to nothing": func(t *testing.T, metadir, pkg string) *Repo {
			os.WriteFile(pkg, nil, 0o644)
			return trusted.repo(metadir)
		},
		"signed by another key": func(t *testing.T, metadir, pkg string) *Repo {
			os.WriteFile(pkg+".sig2", other.sign(t, content), 0o644)
			return trusted.repo(metadir)
		},
		// The repository declares the attacker's key and the package is
		// signed with it, but the user never imported that key.
		"repository names a key that was not imported": func(t *testing.T, metadir, pkg string) *Repo {
			os.WriteFile(pkg+".sig2", other.sign(t, content), 0o644)
			return other.repo(metadir)
		},
		"signature missing": func(t *testing.T, metadir, pkg string) *Repo {
			os.Remove(pkg + ".sig2")
			return trusted.repo(metadir)
		},
		"signature empty": func(t *testing.T, metadir, pkg string) *Repo {
			os.WriteFile(pkg+".sig2", nil, 0o644)
			return trusted.repo(metadir)
		},
		"signature with a trailing byte": func(t *testing.T, metadir, pkg string) *Repo {
			os.WriteFile(pkg+".sig2", append(trusted.sign(t, content), 0), 0o644)
			return trusted.repo(metadir)
		},
		"package missing": func(t *testing.T, metadir, pkg string) *Repo {
			os.Remove(pkg)
			return trusted.repo(metadir)
		},
		"unsigned repository": func(t *testing.T, metadir, pkg string) *Repo {
			r := trusted.repo(metadir)
			r.Idxmeta = nil
			return r
		},
		"index-meta without a key": func(t *testing.T, metadir, pkg string) *Repo {
			r := trusted.repo(metadir)
			r.Idxmeta = plist.NewDict()
			r.Idxmeta.SetString("signature-by", "somebody")
			return r
		},
		"index-meta key is not PEM": func(t *testing.T, metadir, pkg string) *Repo {
			r := trusted.repo(metadir)
			r.Idxmeta.Set("public-key", plist.Data("garbage"))
			return r
		},
		"stored key file is garbage": func(t *testing.T, metadir, pkg string) *Repo {
			os.WriteFile(filepath.Join(metadir, "keys", Pubkey2fp(trusted.pem)+".plist"), []byte("garbage"), 0o644)
			return trusted.repo(metadir)
		},
		"stored key is a string, not data": func(t *testing.T, metadir, pkg string) *Repo {
			d := plist.NewDict()
			d.SetString("public-key", string(trusted.pem))
			plist.WriteFile(filepath.Join(metadir, "keys", Pubkey2fp(trusted.pem)+".plist"), d)
			return trusted.repo(metadir)
		},
		// The file is named after the trusted key but holds another one.
		"stored key file holds a different key": func(t *testing.T, metadir, pkg string) *Repo {
			d := plist.NewDict()
			d.Set("public-key", plist.Data(other.pem))
			plist.WriteFile(filepath.Join(metadir, "keys", Pubkey2fp(trusted.pem)+".plist"), d)
			return trusted.repo(metadir)
		},
	} {
		t.Run(name, func(t *testing.T) {
			metadir, pkg := setup(t)
			if breakIt(t, metadir, pkg).VerifyFileSignature(pkg) {
				t.Fatal("verified")
			}
		})
	}
}

// keyPEM is a public key as a repository declares it.
func keyPEM(t *testing.T, pub any, typ string) []byte {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	return pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der})
}

// A key of less than 1024 bits verifies nothing, and that does not
// depend on the environment: crypto/rsa refuses such keys by default
// but takes them with GODEBUG=rsa1024min=0.
func TestVerifySignatureSmallKey(t *testing.T) {
	t.Setenv("GODEBUG", "rsa1024min=0")
	content := []byte("a binary package")
	digest := sha256.Sum256(content)
	for _, bits := range []int{512, 768, 1023} {
		key, err := rsa.GenerateKey(rand.Reader, bits)
		if err != nil {
			t.Fatal(err)
		}
		s := signer{key, keyPEM(t, &key.PublicKey, "PUBLIC KEY")}
		sig := s.sign(t, content)
		if err := rsa.VerifyPKCS1v15(&key.PublicKey, crypto.SHA256, digest[:], sig); err != nil {
			t.Fatalf("%d bits: the signature this test made is not one: %v", bits, err)
		}
		if rsaVerifyHash("test", s.pem, sig, &digest) {
			t.Errorf("a signature made with a key of %d bits was accepted", bits)
		}
	}
	key, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	s := signer{key, keyPEM(t, &key.PublicKey, "PUBLIC KEY")}
	if !rsaVerifyHash("test", s.pem, s.sign(t, content), &digest) {
		t.Errorf("a signature made with a key of 1024 bits was refused")
	}
}
