package xbps

import (
	"bytes"
	"crypto/sha1"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"
	"unicode/utf16"
)

var caHashName = regexp.MustCompile(`^([0-9a-f]{8})\.0$`)

// readCADir has the certificates OpenSSL finds in dir: those of a
// subject whose hash is HASH are looked for in HASH.0, HASH.1 and so
// on, up to the first number that has no file. A file of another name,
// or a certificate of another subject, is of no use to it.
func readCADir(dir string) []*x509.Certificate {
	var certs []*x509.Certificate
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		m := caHashName.FindStringSubmatch(e.Name())
		if m == nil {
			continue
		}
		for n := 0; ; n++ {
			b, err := os.ReadFile(filepath.Join(dir, fmt.Sprintf("%s.%d", m[1], n)))
			if err != nil {
				break
			}
			for {
				var block *pem.Block
				if block, b = pem.Decode(b); block == nil {
					break
				}
				if block.Type != "CERTIFICATE" {
					continue
				}
				c, err := x509.ParseCertificate(block.Bytes)
				if err != nil {
					continue
				}
				if h, ok := nameHash(c.RawSubject); ok && h == m[1] {
					certs = append(certs, c)
				}
			}
		}
	}
	return certs
}

// nameHash is X509_NAME_hash_ex() of OpenSSL, what "openssl x509
// -subject_hash" prints, of the DER of a name: the first four bytes,
// the last one first, of the SHA-1 of its canonical form
// (x509_name_canon() in crypto/x509/x_name.c). That is the sets of the
// name one after the other, without the sequence around them, with
// every text in UTF-8, in small letters, without spaces at its ends and
// with one where there are several.
func nameHash(der []byte) (string, bool) {
	var name asn1.RawValue
	if rest, err := asn1.Unmarshal(der, &name); err != nil || len(rest) != 0 {
		return "", false
	}
	var canon []byte
	for sets := name.Bytes; len(sets) > 0; {
		var set asn1.RawValue
		var err error
		if sets, err = asn1.Unmarshal(sets, &set); err != nil {
			return "", false
		}
		var attrs [][]byte
		for b := set.Bytes; len(b) > 0; {
			var attr struct {
				Type  asn1.ObjectIdentifier
				Value asn1.RawValue
			}
			if b, err = asn1.Unmarshal(b, &attr); err != nil {
				return "", false
			}
			if text, ok := nameText(attr.Value); ok {
				attr.Value = asn1.RawValue{Tag: asn1.TagUTF8String, Bytes: canonText(text)}
			}
			out, err := asn1.Marshal(attr)
			if err != nil {
				return "", false
			}
			attrs = append(attrs, out)
		}
		// The members of a set are in the order of their encoding.
		slices.SortFunc(attrs, bytes.Compare)
		out, err := asn1.Marshal(asn1.RawValue{Tag: asn1.TagSet, IsCompound: true, Bytes: bytes.Join(attrs, nil)})
		if err != nil {
			return "", false
		}
		canon = append(canon, out...)
	}
	sum := sha1.Sum(canon)
	return fmt.Sprintf("%08x", binary.LittleEndian.Uint32(sum[:])), true
}

// nameText is the UTF-8 of a value that is one of ASN1_MASK_CANON.
func nameText(v asn1.RawValue) ([]byte, bool) {
	const tagUniversalString, tagVisibleString = 28, 26
	if v.Class != asn1.ClassUniversal {
		return nil, false
	}
	var runes []rune
	switch b := v.Bytes; v.Tag {
	case asn1.TagUTF8String, asn1.TagPrintableString, asn1.TagIA5String, tagVisibleString:
		return b, true
	case asn1.TagT61String: // taken for ISO 8859-1
		for _, c := range b {
			runes = append(runes, rune(c))
		}
	case asn1.TagBMPString:
		var u []uint16
		for ; len(b) >= 2; b = b[2:] {
			u = append(u, binary.BigEndian.Uint16(b))
		}
		runes = utf16.Decode(u)
	case tagUniversalString:
		for ; len(b) >= 4; b = b[4:] {
			runes = append(runes, rune(binary.BigEndian.Uint32(b)))
		}
	default:
		return nil, false
	}
	return []byte(string(runes)), true
}

// canonText is asn1_string_canon().
func canonText(b []byte) []byte {
	isSpace := func(c rune) bool { return c == ' ' || c >= '\t' && c <= '\r' }
	b = bytes.Join(bytes.FieldsFunc(b, isSpace), []byte(" "))
	for i, c := range b {
		if c >= 'A' && c <= 'Z' {
			b[i] = c + 'a' - 'A'
		}
	}
	return b
}

// loadCRLs is X509_load_crl_file(): the lists of a PEM file, which has
// to have one, and none that cannot be read.
func loadCRLs(file string) ([]*crlFile, error) {
	b, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("could not load CRL file %s: %w", file, err)
	}
	var crls []*crlFile
	for {
		var block *pem.Block
		if block, b = pem.Decode(b); block == nil {
			break
		}
		if block.Type != "X509 CRL" {
			continue
		}
		crl, err := parseCRL(block.Bytes)
		if err != nil {
			return nil, fmt.Errorf("could not load CRL file %s: %w", file, err)
		}
		crls = append(crls, crl)
	}
	if crls == nil {
		return nil, fmt.Errorf("could not load CRL file %s: no list in it", file)
	}
	return crls, nil
}

// crlFile is a revocation list. x509.RevocationList is of version 2
// only, and "openssl ca -gencrl" makes one of version 1 unless its
// configuration says otherwise.
type crlFile struct {
	*pkix.CertificateList
	rawIssuer []byte
}

func parseCRL(der []byte) (*crlFile, error) {
	list, err := x509.ParseDERCRL(der) //nolint:staticcheck // takes version 1
	if err != nil {
		return nil, err
	}
	var tbs struct {
		Version   int `asn1:"optional,default:0"`
		Signature asn1.RawValue
		Issuer    asn1.RawValue
	}
	if _, err := asn1.Unmarshal(list.TBSCertList.Raw, &tbs); err != nil {
		return nil, err
	}
	return &crlFile{list, tbs.Issuer.FullBytes}, nil
}

// signedBy says that issuer, an authority that may, signed the list.
func (l *crlFile) signedBy(issuer *x509.Certificate) bool {
	if !issuer.BasicConstraintsValid || !issuer.IsCA ||
		issuer.KeyUsage != 0 && issuer.KeyUsage&x509.KeyUsageCRLSign == 0 {
		return false
	}
	return issuer.CheckCRLSignature(l.CertificateList) == nil //nolint:staticcheck // takes version 1
}

func (l *crlFile) inForce(now time.Time) bool {
	t := l.TBSCertList
	return !now.Before(t.ThisUpdate) && (t.NextUpdate.IsZero() || !now.After(t.NextUpdate))
}

// checkRevocation is X509_V_FLAG_CRL_CHECK with
// X509_V_FLAG_CRL_CHECK_ALL: every certificate of the chain, the
// authority at its end too, has a list of its issuer that is in force
// and does not name it. One chain of those that were verified has to
// pass.
func checkRevocation(chains [][]*x509.Certificate, crls []*crlFile, now time.Time) error {
	err := errors.New("no verified chain to check for revocation")
	for _, chain := range chains {
		if err = checkChainRevocation(chain, crls, now); err == nil {
			return nil
		}
	}
	return err
}

func checkChainRevocation(chain []*x509.Certificate, crls []*crlFile, now time.Time) error {
	for i, c := range chain {
		issuer := chain[min(i+1, len(chain)-1)]
		var crl *crlFile
		for _, l := range crls {
			if !bytes.Equal(l.rawIssuer, c.RawIssuer) {
				continue
			}
			// Neither is one to go past: it may be the newest, and revoke.
			if !l.signedBy(issuer) {
				return fmt.Errorf("the revocation list of %q does not verify", c.Issuer)
			}
			if l.hasCriticalExt() {
				return fmt.Errorf("the revocation list of %q has a critical extension, which is not supported", c.Issuer)
			}
			// One in force goes before one that is not, then the newest.
			if crl == nil || l.inForce(now) && !crl.inForce(now) ||
				l.inForce(now) == crl.inForce(now) && l.TBSCertList.ThisUpdate.After(crl.TBSCertList.ThisUpdate) {
				crl = l
			}
		}
		switch {
		case crl == nil:
			return fmt.Errorf("no revocation list for the certificate of %q", c.Subject)
		case !crl.inForce(now):
			return fmt.Errorf("the revocation list of %q is not in force: from %s to %s", c.Issuer,
				crl.TBSCertList.ThisUpdate.Format(time.DateTime), crl.TBSCertList.NextUpdate.Format(time.DateTime))
		}
		for _, r := range crl.TBSCertList.RevokedCertificates {
			if r.SerialNumber.Cmp(c.SerialNumber) == 0 {
				return fmt.Errorf("the certificate of %q is revoked", c.Subject)
			}
		}
	}
	return nil
}

// hasCriticalExt says of a list that it means something other than
// what it seems to: that it is of some certificates only, or of the
// changes since another one.
func (l *crlFile) hasCriticalExt() bool {
	critical := func(e pkix.Extension) bool { return e.Critical }
	return slices.ContainsFunc(l.TBSCertList.Extensions, critical) ||
		slices.ContainsFunc(l.TBSCertList.RevokedCertificates, func(r pkix.RevokedCertificate) bool {
			return slices.ContainsFunc(r.Extensions, critical)
		})
}
