package xbps

import (
	"crypto/md5"
	"crypto/rsa"
	"crypto/x509"
	"encoding/binary"
	"encoding/pem"
	"math/big"
	"strings"
)

// Pubkey2fp is xbps_pubkey2fp(): the OpenSSH-style MD5 fingerprint
// ("aa:bb:...") of a PEM-encoded RSA public key. The fingerprint names
// the key file under <metadir>/keys, so the legacy MD5 form is part of
// the on-disk format. It returns "" for anything but an RSA key.
func Pubkey2fp(pemKey []byte) string {
	block, _ := pem.Decode(pemKey)
	if block == nil {
		Dbgf("unable to decode public key from the given file\n")
		return ""
	}
	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		Dbgf("unable to decode public key from the given file: %s\n", err)
		return ""
	}
	key, ok := pub.(*rsa.PublicKey)
	if !ok {
		Dbgf("only RSA public keys are currently supported\n")
		return ""
	}
	// ssh-rsa wire format: string "ssh-rsa", mpint e, mpint n.
	blob := []byte{0, 0, 0, 7, 's', 's', 'h', '-', 'r', 's', 'a'}
	mpint := func(b []byte) {
		if len(b) > 0 && b[0]&0x80 != 0 {
			b = append([]byte{0}, b...)
		}
		blob = binary.BigEndian.AppendUint32(blob, uint32(len(b)))
		blob = append(blob, b...)
	}
	mpint(big.NewInt(int64(key.E)).Bytes())
	mpint(key.N.Bytes())

	sum := md5.Sum(blob)
	const hexdigits = "0123456789abcdef"
	var sb strings.Builder
	for i, c := range sum {
		if i > 0 {
			sb.WriteByte(':')
		}
		sb.WriteByte(hexdigits[c>>4])
		sb.WriteByte(hexdigits[c&0xf])
	}
	return sb.String()
}
