package xbps

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/binary"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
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
				return &certError{c, fmt.Errorf("the revocation list of %q does not verify", c.Issuer)}
			}
			if l.hasCriticalExt() {
				return &certError{c, fmt.Errorf("the revocation list of %q has a critical extension, which is not supported", c.Issuer)}
			}
			// One in force goes before one that is not, then the newest.
			if crl == nil || l.inForce(now) && !crl.inForce(now) ||
				l.inForce(now) == crl.inForce(now) && l.TBSCertList.ThisUpdate.After(crl.TBSCertList.ThisUpdate) {
				crl = l
			}
		}
		switch {
		case crl == nil:
			return &certError{c, fmt.Errorf("no revocation list for the certificate of %q", c.Subject)}
		case !crl.inForce(now):
			return &certError{c, fmt.Errorf("the revocation list of %q is not in force: from %s to %s", c.Issuer,
				crl.TBSCertList.ThisUpdate.Format(time.DateTime), crl.TBSCertList.NextUpdate.Format(time.DateTime))}
		}
		for _, r := range crl.TBSCertList.RevokedCertificates {
			if r.SerialNumber.Cmp(c.SerialNumber) == 0 {
				return &certError{c, fmt.Errorf("the certificate of %q is revoked", c.Subject)}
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

// certError is a certificate of the chain that is refused, with the
// reason: libfetch names the certificate and not the reason.
type certError struct {
	cert *x509.Certificate
	err  error
}

func (e *certError) Error() string { return e.err.Error() }
func (e *certError) Unwrap() error { return e.err }

// tlsSetupError is a file of the environment that cannot be used: the
// line fetch_ssl() prints for it, and why.
type tlsSetupError struct {
	line string
	err  error
}

func (e *tlsSetupError) Error() string { return e.err.Error() }
func (e *tlsSetupError) Unwrap() error { return e.err }

// tlsError is a connection that fetch_ssl() could not make. http.c
// sets errno to EAUTH for it, which is EPERM here, and that is all the
// library knows: "Operation not permitted". What went wrong was
// printed by then, by tlsFailureLines().
type tlsError struct{ err error }

func (e *tlsError) Error() string { return e.err.Error() }
func (e *tlsError) Unwrap() error { return syscall.EPERM }

// fetchStderr is where fetch_ssl() writes, in any tool and whether it
// was asked to say more or not.
var fetchStderr io.Writer = os.Stderr

// tlsFailureLines is what fetch_ssl() prints for a handshake with host
// that failed with err: the certificate the verification stopped at,
// by the name of its subject, and the code of SSL_get_error(); or that
// the name of the host is not in the certificate, which is looked at
// after the handshake there; or the file that could not be loaded.
// The authorities are roots, those of the system when nil.
func tlsFailureLines(err error, host string, roots *x509.CertPool) []string {
	var setup *tlsSetupError
	var cve *tls.CertificateVerificationError
	var ce *certError
	var errno syscall.Errno
	const failed = "SSL_connect returned 1"
	switch {
	case errors.As(err, &setup):
		return []string{setup.line}
	case errors.As(err, &ce):
		return []string{"Certificate verification failed for " + x509NameOneline(ce.cert), failed}
	case errors.As(err, &cve):
		if errors.As(cve.Err, new(x509.HostnameError)) && len(cve.UnverifiedCertificates) > 0 {
			// crypto/x509 looks at the name first, and OpenSSL at the
			// chain, during the handshake: a certificate that fails
			// both is refused for its chain.
			others := x509.NewCertPool()
			for _, c := range cve.UnverifiedCertificates[1:] {
				others.AddCert(c)
			}
			_, chain := cve.UnverifiedCertificates[0].Verify(x509.VerifyOptions{Roots: roots, Intermediates: others})
			if chain == nil {
				return []string{"SSL certificate subject doesn't match host " + host}
			}
			cve = &tls.CertificateVerificationError{UnverifiedCertificates: cve.UnverifiedCertificates, Err: chain}
		}
		if c := refusedCert(cve); c != nil {
			return []string{"Certificate verification failed for " + x509NameOneline(c), failed}
		}
		return []string{"Certificate verification failed for no relevant certificate", failed}
	case errors.As(err, &errno):
		// SSL_ERROR_SYSCALL: the connection broke.
		return []string{"SSL_connect returned 5"}
	}
	return []string{failed}
}

// refusedCert is the certificate OpenSSL has at hand when it gives up:
// the one that is no good by itself, or, when no authority is found,
// the last of those the server sent that follow from its own, whether
// that one may sign or not.
func refusedCert(cve *tls.CertificateVerificationError) *x509.Certificate {
	chain := sentChain(cve.UnverifiedCertificates)
	if chain == nil {
		return nil
	}
	var inv x509.CertificateInvalidError
	switch {
	case errors.As(cve.Err, new(x509.UnhandledCriticalExtension)):
		for _, c := range chain {
			if len(c.UnhandledCriticalExtensions) > 0 {
				return c
			}
		}
	case errors.As(cve.Err, &inv) && inv.Reason == x509.IncompatibleUsage:
		// The first that is not for a server, from the top down.
		for _, c := range slices.Backward(chain) {
			if len(c.ExtKeyUsage)+len(c.UnknownExtKeyUsage) > 0 &&
				!slices.Contains(c.ExtKeyUsage, x509.ExtKeyUsageServerAuth) && !slices.Contains(c.ExtKeyUsage, x509.ExtKeyUsageAny) {
				return c
			}
		}
	case errors.As(cve.Err, &inv) && inv.Cert != nil:
		return inv.Cert
	}
	return chain[len(chain)-1]
}

// sentChain is, of the certificates a server sent, its own and those
// that follow from it by their signatures, one after the other.
func sentChain(sent []*x509.Certificate) []*x509.Certificate {
	if len(sent) == 0 {
		return nil
	}
	chain := []*x509.Certificate{sent[0]}
	for range sent {
		top := chain[len(chain)-1]
		var next *x509.Certificate
		for _, c := range sent[1:] {
			if !slices.Contains(chain, c) && bytes.Equal(c.RawSubject, top.RawIssuer) &&
				c.CheckSignature(top.SignatureAlgorithm, top.RawTBSCertificate, top.Signature) == nil {
				next = c
				break
			}
		}
		if next == nil {
			break
		}
		chain = append(chain, next)
	}
	return chain
}

// trustStore is what fetchRootCAs() put in its pool, which cannot be
// asked what it has: the certificates of SSL_CA_CERT_FILE and of the
// directories of SSL_CA_CERT_PATH, and whether those of the system
// count as well.
type trustStore struct {
	named  []*x509.Certificate
	system bool
}

// fetchTrustStore reads what fetchRootCAs() reads, the same way.
func fetchTrustStore(caFile string, hasFile bool, caPath string, hasPath bool) *trustStore {
	if !hasFile && !hasPath {
		return &trustStore{system: true}
	}
	store := &trustStore{system: !hasPath}
	if hasFile {
		b, err := os.ReadFile(caFile)
		if err != nil || !x509.NewCertPool().AppendCertsFromPEM(b) {
			return &trustStore{}
		}
		for {
			var block *pem.Block
			if block, b = pem.Decode(b); block == nil {
				break
			}
			if c, err := x509.ParseCertificate(block.Bytes); err == nil && block.Type == "CERTIFICATE" {
				store.named = append(store.named, c)
			}
		}
	}
	for _, dir := range filepath.SplitList(caPath) {
		store.named = append(store.named, readCADir(dir)...)
	}
	return store
}

// systemCertPool is the trusted certificates of the system; a test
// has its own.
var systemCertPool = x509.SystemCertPool

// fullChains is the chains of the server's certificate as OpenSSL
// has them: each ends at a trusted certificate that is signed by
// itself, and every certificate below that one is looked at, a
// trusted one too. To crypto/x509 every certificate that is trusted
// ends a chain, an intermediate one or the server's own, and nothing
// above it is asked for; libfetch does not set
// X509_V_FLAG_PARTIAL_CHAIN, so OpenSSL goes on to the issuer, which
// has to be trusted, and holds what it finds there to all the rules:
// the size of its key, the length of the path it allows, its name
// constraints, what it is for, whether it may sign, the hash of its
// signature, its critical extensions.
//
// So the certificate is verified once more here, with those that are
// signed by themselves for roots and the other trusted ones as
// intermediates beside those the server sent. The name was looked at
// by the first verification, of crypto/tls, and is of the server's
// certificate alone; what the certificates are for is asked again, as
// it is asked of every certificate of a chain.
func (s *trustStore) fullChains(cs tls.ConnectionState) ([][]*x509.Certificate, error) {
	sent := cs.PeerCertificates
	if len(sent) == 0 {
		return nil, errors.New("no certificate of the server")
	}
	roots, others := x509.NewCertPool(), x509.NewCertPool()
	if s.system {
		if sys, err := systemCertPool(); err == nil {
			roots = sys
		}
	}
	for _, c := range s.named {
		if signedByItself(c) {
			roots.AddCert(c)
		} else {
			others.AddCert(c)
		}
	}
	for _, c := range sent[1:] {
		others.AddCert(c)
	}
	chains, err := sent[0].Verify(x509.VerifyOptions{Roots: roots, Intermediates: others})
	if err == nil {
		// One of the system's that is not signed by itself ends none.
		chains = slices.DeleteFunc(chains, func(c []*x509.Certificate) bool { return !signedByItself(c[len(c)-1]) })
		if len(chains) > 0 {
			return chains, nil
		}
		err = x509.UnknownAuthorityError{Cert: sent[0]}
	}
	if errors.As(err, new(x509.UnknownAuthorityError)) {
		// The certificate OpenSSL has at hand then is the last it
		// found.
		if ok, at := s.walk(sent[0], sent, false, 10); !ok {
			return nil, &certError{at, err}
		}
	}
	// The one that is no good may be a trusted one.
	return nil, &tls.CertificateVerificationError{UnverifiedCertificates: append(slices.Clone(sent), s.named...), Err: err}
}

// signedByItself tells whether a certificate is signed by itself: its
// issuer is its subject, the key it names for its issuer, when it
// names one, is its own, and its signature is one of its own key. A
// name says little: an authority that another one of the same name
// has signed, without key identifiers, would be a root otherwise, and
// what it is trusted for would end there.
//
// A signature made with MD5, which old private roots have, cannot be
// verified here and is passed over; that of a trusted root proves
// nothing anyway. So a certificate that another authority of its name
// has signed with MD5, with no key identifiers to tell the two apart,
// is still taken for a root. OpenSSL goes by the names and the
// identifiers alone, and by more than the key identifier where the
// issuer is named with its serial number; it takes a few certificates
// for roots that are none here, and that one for none
// (doc/divergences.md).
func signedByItself(c *x509.Certificate) bool {
	if !bytes.Equal(c.RawIssuer, c.RawSubject) {
		return false
	}
	if len(c.AuthorityKeyId) != 0 && len(c.SubjectKeyId) != 0 && !bytes.Equal(c.AuthorityKeyId, c.SubjectKeyId) {
		return false
	}
	err := c.CheckSignature(c.SignatureAlgorithm, c.RawTBSCertificate, c.Signature)
	return err == nil || errors.As(err, new(x509.InsecureAlgorithmError))
}

// walk goes up from c, by at most that many issuers, to a trusted
// certificate that is signed by itself, and tells whether there is
// one and where it stopped. An issuer is looked for among the trusted
// ones first and then, unless trustedOnly, among those the server
// sent; above a trusted one only trusted ones count, as OpenSSL has it.
func (s *trustStore) walk(c *x509.Certificate, sent []*x509.Certificate, trustedOnly bool, most int) (bool, *x509.Certificate) {
	signed := func(c, by *x509.Certificate) bool {
		return bytes.Equal(c.RawIssuer, by.RawSubject) && by.CheckSignature(c.SignatureAlgorithm, c.RawTBSCertificate, c.Signature) == nil
	}
	now := time.Now()
	issuer := func(by *x509.Certificate) bool {
		return !by.Equal(c) && by.IsCA && !now.Before(by.NotBefore) && !now.After(by.NotAfter) && signed(c, by)
	}
	if signedByItself(c) {
		trusted := slices.ContainsFunc(s.named, c.Equal)
		if !trusted && s.system {
			_, err := c.Verify(x509.VerifyOptions{KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}})
			trusted = err == nil
		}
		return trusted, c
	}
	if most == 0 {
		return false, c
	}
	for _, by := range s.named {
		if issuer(by) {
			return s.walk(by, sent, true, most-1)
		}
	}
	if s.system {
		// With no Roots these are the system's. A certificate that is
		// one of them itself gets no chain longer than itself.
		chains, _ := c.Verify(x509.VerifyOptions{KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}})
		for _, chain := range chains {
			if end := chain[len(chain)-1]; len(chain) > 1 && signed(end, end) {
				return true, end
			}
		}
	}
	if !trustedOnly {
		for _, by := range sent {
			if issuer(by) {
				return s.walk(by, sent, false, most-1)
			}
		}
	}
	return false, c
}

// checkServerUsage refuses a certificate of a server whose keyUsage
// leaves it nothing to do in TLS: neither digitalSignature nor
// keyEncipherment nor keyAgreement, which is what X509_check_purpose()
// asks of one. crypto/x509 looks at the extended usage only.
func checkServerUsage(cs tls.ConnectionState) error {
	if len(cs.PeerCertificates) == 0 {
		return nil
	}
	const tlsUsages = x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment | x509.KeyUsageKeyAgreement
	if own := cs.PeerCertificates[0]; own.KeyUsage != 0 && own.KeyUsage&tlsUsages == 0 {
		return &certError{own, errors.New("the key is not for a server")}
	}
	return nil
}

// checkAnyUsage refuses a chain with a certificate whose extended key
// usage is anyExtendedKeyUsage and not serverAuth. To crypto/x509
// that one stands for every usage; X509_check_purpose() asks for
// serverAuth by its name, of the server's certificate and of every
// authority above it that has the extension.
func checkAnyUsage(cs tls.ConnectionState) error {
	var refused *x509.Certificate
	for _, chain := range cs.VerifiedChains {
		i := slices.IndexFunc(chain, func(c *x509.Certificate) bool {
			return slices.Contains(c.ExtKeyUsage, x509.ExtKeyUsageAny) && !slices.Contains(c.ExtKeyUsage, x509.ExtKeyUsageServerAuth)
		})
		if i < 0 {
			return nil
		}
		if refused == nil {
			refused = chain[i]
		}
	}
	if refused == nil {
		return nil
	}
	return &certError{refused, errors.New("any usage is not that of a server")}
}

// checkKeyLevel refuses a chain with a key that OpenSSL takes for too
// small at its security level 2, the one it has had by default since
// 3.2: an RSA key of less than 2048 bits, or one on a curve of less
// than 224. crypto/tls takes an RSA key of 1024 bits. The certificate
// named is the first with such a key, from the server's own up.
func checkKeyLevel(cs tls.ConnectionState) error {
	var weak *x509.Certificate
	for _, chain := range cs.VerifiedChains {
		i := slices.IndexFunc(chain, func(c *x509.Certificate) bool {
			switch key := c.PublicKey.(type) {
			case *rsa.PublicKey:
				return key.N.BitLen() < 2048
			case *ecdsa.PublicKey:
				return key.Curve.Params().BitSize < 224
			}
			return false
		})
		if i < 0 {
			return nil
		}
		if weak == nil {
			weak = chain[i]
		}
	}
	if weak == nil {
		return nil
	}
	return &certError{weak, errors.New("the key is too small")}
}

// x509NameOneline is X509_NAME_oneline() for the subject of c: "/" and
// NAME=value for each attribute in the order of the certificate, the
// short name of OpenSSL where the attribute has one and its numbers
// where not, \xXX for a byte that is not a printable ASCII one, and a
// "\" before a "/" or a "+" of a value.
func x509NameOneline(c *x509.Certificate) string {
	var rdns pkix.RDNSequence
	if _, err := asn1.Unmarshal(c.RawSubject, &rdns); err != nil {
		return ""
	}
	var b strings.Builder
	for _, rdn := range rdns {
		for _, atv := range rdn {
			name, ok := x509ShortNames[atv.Type.String()]
			if !ok {
				name = atv.Type.String()
			}
			b.WriteString("/" + name + "=")
			v, _ := atv.Value.(string)
			for _, ch := range []byte(v) {
				switch {
				case ch < ' ' || ch > '~':
					fmt.Fprintf(&b, "\\x%02X", ch)
				case ch == '/' || ch == '+':
					b.WriteString("\\" + string(ch))
				default:
					b.WriteByte(ch)
				}
			}
		}
	}
	return b.String()
}

// x509ShortNames are OBJ_nid2sn() for the attributes a name has.
var x509ShortNames = map[string]string{
	"2.5.4.3":                    "CN",
	"2.5.4.4":                    "SN",
	"2.5.4.5":                    "serialNumber",
	"2.5.4.6":                    "C",
	"2.5.4.7":                    "L",
	"2.5.4.8":                    "ST",
	"2.5.4.9":                    "street",
	"2.5.4.10":                   "O",
	"2.5.4.11":                   "OU",
	"2.5.4.12":                   "title",
	"2.5.4.13":                   "description",
	"2.5.4.15":                   "businessCategory",
	"2.5.4.17":                   "postalCode",
	"2.5.4.41":                   "name",
	"2.5.4.42":                   "GN",
	"2.5.4.43":                   "initials",
	"2.5.4.46":                   "dnQualifier",
	"2.5.4.65":                   "pseudonym",
	"2.5.4.97":                   "organizationIdentifier",
	"1.2.840.113549.1.9.1":       "emailAddress",
	"0.9.2342.19200300.100.1.1":  "UID",
	"0.9.2342.19200300.100.1.25": "DC",
	"1.3.6.1.4.1.311.60.2.1.1":   "jurisdictionL",
	"1.3.6.1.4.1.311.60.2.1.2":   "jurisdictionST",
	"1.3.6.1.4.1.311.60.2.1.3":   "jurisdictionC",
}
