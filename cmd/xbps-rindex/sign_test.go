package main

import (
	"bytes"
	"os"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// The keys are those of the container suite: test keys, used for
// nothing else, "secret" the passphrase of the encrypted ones.
const keys = "../../tests/container/fixtures/keys/"

// testdata/message.<key>.sig2 is what the C xbps-rindex 0.60.7
// (OpenSSL 3.5) wrote for "xbps-rindex -S --privkey <key>.pem message".
// RSASSA-PKCS1-v1_5 has no randomness in it: the same bytes are due.
func TestRsaSignFileMatchesUpstream(t *testing.T) {
	for _, k := range []string{"rsa", "rsa2", "rsa512"} {
		key, err := loadRSAPrivkey(keys + k + ".pem")
		if err != nil {
			t.Fatalf("%s: %v", k, err)
		}
		want, err := os.ReadFile("testdata/message." + k + ".sig2")
		if err != nil {
			t.Fatal(err)
		}
		got, err := rsaSignFile(key, "testdata/message")
		if err != nil {
			t.Fatalf("%s: %v", k, err)
		}
		if !bytes.Equal(got, want) {
			t.Errorf("%s: signature differs from the C tool's", k)
		}
	}
	key, _ := loadRSAPrivkey(keys + "rsa.pem")
	if _, err := rsaSignFile(key, "testdata/nosuch"); xbps.Errno(err) == 0 {
		t.Error("signed a file that is not there")
	}
}

// pub.pem is "openssl rsa -pubout" of rsa.pem, which is what
// PEM_write_bio_RSA_PUBKEY() writes, and what goes in index-meta.
func TestPubkeyFromPrivkey(t *testing.T) {
	key, err := loadRSAPrivkey(keys + "rsa.pem")
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(keys + "pub.pem")
	if err != nil {
		t.Fatal(err)
	}
	if got := pubkeyFromPrivkey(key); !bytes.Equal(got, want) {
		t.Errorf("public key:\n%s\nwant:\n%s", got, want)
	}
}

// Every form the one key comes in is the same key, with the right
// passphrase and only with it.
func TestLoadRSAPrivkey(t *testing.T) {
	plain, err := loadRSAPrivkey(keys + "rsa.pem")
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"pkcs8", "cert-then-key"} {
		t.Setenv("XBPS_PASSPHRASE", "not needed")
		key, err := loadRSAPrivkey(keys + k + ".pem")
		if err != nil || !key.Equal(plain) {
			t.Errorf("%s: %v", k, err)
		}
	}
	for _, k := range []string{"pkcs8-enc", "pkcs8-enc-des3-sha1", "pkcs8-enc-scrypt", "pkcs8-enc-v1", "trad-enc-aes128", "trad-enc-des3"} {
		t.Setenv("XBPS_PASSPHRASE", "secret")
		key, err := loadRSAPrivkey(keys + k + ".pem")
		if err != nil || !key.Equal(plain) {
			t.Errorf("%s: %v", k, err)
		}
		for _, bad := range []string{"", "Secret", "secret "} {
			t.Setenv("XBPS_PASSPHRASE", bad)
			if key, err := loadRSAPrivkey(keys + k + ".pem"); err == nil || key != nil {
				t.Errorf("%s: read with passphrase %q", k, bad)
			}
		}
	}
	t.Setenv("XBPS_PASSPHRASE", "")
	if key, err := loadRSAPrivkey(keys + "pkcs8-enc-empty.pem"); err != nil || !key.Equal(plain) {
		t.Errorf("empty passphrase: %v", err)
	}
	for _, k := range []string{"ec", "pub", "nosuch"} {
		if key, err := loadRSAPrivkey(keys + k + ".pem"); err == nil || key != nil {
			t.Errorf("%s: read as an RSA private key", k)
		}
	}
}

// Whatever went wrong, the error says nothing of what was in the file.
func TestPrivkeyErrorsCarryNoKeyMaterial(t *testing.T) {
	t.Setenv("XBPS_PASSPHRASE", "wrong")
	for _, k := range []string{"pkcs8-enc", "trad-enc-aes128", "ec", "pub"} {
		_, err := loadRSAPrivkey(keys + k + ".pem")
		if err == nil || err.Error() != errPrivkey.Error() {
			t.Errorf("%s: %v", k, err)
		}
	}
}
