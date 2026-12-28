package xbps

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/hex"
	"encoding/pem"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The hashes are what "openssl x509 -subject_hash" of OpenSSL 3.5.10
// prints for certificates with these names.
func TestNameHash(t *testing.T) {
	for _, tc := range []struct{ what, der, want string }{
		{"spaces and capitals", "3038310b300906035504061302524f31183016060355040a0c0f202054776f202020576f7264732020310f300d06035504030c06546845204341", "81564ca4"},
		{"a set of three", "3033310b300906035504061302524f3124300806035504030c0178300a060355040b0c035a6564300c060355040a0c05416c706861", "a368c401"},
		{"UTF-8", "30183116301406035504030c0dc898544546414e20c482202042", "71ad6204"},
		{"T61String", "3039310b300906035504061302524f31173015060355040a140ec9202020536f6369e974e92020583111300f06035504031308426d70204e616d65", "8ae5b0a4"},
		{"BMPString", "3047310b300906035504061302524f31253023060355040a1e1c00c90020002000200053006f0063006900e9007400e90020002000583111300f06035504031308426d70204e616d65", "8ae5b0a4"},
		{"IA5String", "302f310c300a06035504030c03612062311f301d06092a864886f70d0109011610524f4f54404578616d706c652e4f5247", "98840557"},
	} {
		der, err := hex.DecodeString(tc.der)
		if err != nil {
			t.Fatal(err)
		}
		if got, ok := nameHash(der); !ok || got != tc.want {
			t.Errorf("%s: %q, %v, want %q", tc.what, got, ok, tc.want)
		}
	}
	for _, der := range []string{"", "30", "3003310130", "0c0161"} {
		b, _ := hex.DecodeString(der)
		if got, ok := nameHash(b); ok {
			t.Errorf("%s: %q", der, got)
		}
	}
}

// With SSL_CRL_FILE every certificate of the server's chain, the
// authority's own too, has to have a list of its issuer that is in
// force and does not name it.
func TestFetchCRL(t *testing.T) {
	needLoopback(t)
	type ca struct {
		cert *x509.Certificate
		key  *ecdsa.PrivateKey
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	issue := func(name string, serial int64, isCA bool, by *ca) *ca {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		must(err)
		tmpl := &x509.Certificate{
			SerialNumber: big.NewInt(serial), Subject: pkix.Name{CommonName: name},
			NotBefore: now.Add(-time.Hour), NotAfter: now.Add(time.Hour),
			KeyUsage: x509.KeyUsageCertSign | x509.KeyUsageCRLSign | x509.KeyUsageDigitalSignature,
			IsCA:     isCA, BasicConstraintsValid: true, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
		}
		c := &ca{key: key}
		if by == nil {
			by = &ca{tmpl, key}
		}
		der, err := x509.CreateCertificate(rand.Reader, tmpl, by.cert, key.Public(), by.key)
		must(err)
		c.cert, err = x509.ParseCertificate(der)
		must(err)
		return c
	}
	root := issue("root", 1, true, nil)
	inter := issue("inter", 2, true, root)
	leaf := issue("leaf", 3, false, inter)
	impostor := issue("inter", 2, true, root) // the name, another key

	list := func(by *ca, from, to time.Duration, ext []pkix.Extension, revoked ...int64) string {
		tmpl := &x509.RevocationList{Number: big.NewInt(1), ThisUpdate: now.Add(from), NextUpdate: now.Add(to), ExtraExtensions: ext}
		for _, n := range revoked {
			tmpl.RevokedCertificateEntries = append(tmpl.RevokedCertificateEntries,
				x509.RevocationListEntry{SerialNumber: big.NewInt(n), RevocationTime: now.Add(from)})
		}
		der, err := x509.CreateRevocationList(rand.Reader, tmpl, by.cert, by.key)
		must(err)
		return string(pem.EncodeToMemory(&pem.Block{Type: "X509 CRL", Bytes: der}))
	}
	const h = time.Hour
	rootOK, interOK := list(root, -h, h, nil), list(inter, -h, h, nil)
	// As "openssl ca -gencrl" makes one: of version 1, no extensions.
	v1 := func(by *ca) string {
		alg := pkix.AlgorithmIdentifier{Algorithm: asn1.ObjectIdentifier{1, 2, 840, 10045, 4, 3, 2}}
		tbs, err := asn1.Marshal(struct {
			Signature  pkix.AlgorithmIdentifier
			Issuer     asn1.RawValue
			This, Next time.Time
		}{alg, asn1.RawValue{FullBytes: by.cert.RawSubject}, now.Add(-h).UTC(), now.Add(h).UTC()})
		must(err)
		sum := sha256.Sum256(tbs)
		sig, err := ecdsa.SignASN1(rand.Reader, by.key, sum[:])
		must(err)
		der, err := asn1.Marshal(struct {
			TBS asn1.RawValue
			Alg pkix.AlgorithmIdentifier
			Sig asn1.BitString
		}{asn1.RawValue{FullBytes: tbs}, alg, asn1.BitString{Bytes: sig, BitLength: 8 * len(sig)}})
		must(err)
		return string(pem.EncodeToMemory(&pem.Block{Type: "X509 CRL", Bytes: der}))
	}
	partial := []pkix.Extension{{Id: asn1.ObjectIdentifier{2, 5, 29, 28}, Critical: true, Value: []byte{0x30, 3, 0x81, 1, 0xff}}}

	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{
		Certificate: [][]byte{leaf.cert.Raw, inter.cert.Raw}, PrivateKey: leaf.key,
	}}}
	srv.StartTLS()
	defer srv.Close()
	dir := t.TempDir()
	caFile, crlFile := filepath.Join(dir, "ca"), filepath.Join(dir, "crl")
	must(os.WriteFile(caFile, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: root.cert.Raw}), 0o644))
	t.Setenv("SSL_CA_CERT_FILE", caFile)
	t.Setenv("SSL_CRL_FILE", crlFile)

	for _, tc := range []struct{ what, lists, want string }{
		{"both lists", rootOK + interOK, ""},
		{"lists of version 1", v1(root) + v1(inter), ""},
		{"one of another key", v1(root) + v1(impostor), "the revocation list of \"CN=inter\" does not verify"},
		{"no list of the intermediate", rootOK, "no revocation list for the certificate of \"CN=leaf\""},
		{"no list of the root", interOK, "no revocation list for the certificate of \"CN=inter\""},
		{"the server revoked", rootOK + list(inter, -h, h, nil, 7, 3), "\"CN=leaf\" is revoked"},
		{"the intermediate revoked", list(root, -h, h, nil, 2) + interOK, "\"CN=inter\" is revoked"},
		{"the root revoked by itself", list(root, -h, h, nil, 1) + interOK, "\"CN=root\" is revoked"},
		{"a list that has expired", rootOK + list(inter, -2*h, -h, nil), "not in force"},
		{"a list of tomorrow", rootOK + list(inter, h, 2*h, nil), "not in force"},
		{"an expired one beside one in force", rootOK + list(inter, -2*h, -h, nil) + interOK, ""},
		{"a newer one that revokes", rootOK + list(inter, -h/2, h, nil, 3) + interOK, "is revoked"},
		{"a list signed by another key", rootOK + list(impostor, -h, h, nil), "does not verify"},
		{"one signed by another key that revokes, beside a good one", rootOK + interOK + list(impostor, -h/2, h, nil, 3), "does not verify"},
		{"an old one signed by another key", rootOK + interOK + list(impostor, -2*h, h, nil), "does not verify"},
		{"a list of some certificates only", rootOK + list(inter, -h, h, partial), "critical extension"},
		{"a newer one of some that revokes, beside a full one", rootOK + interOK + list(inter, -h/2, h, partial, 3), "critical extension"},
		{"no list at all", "nothing", "could not load CRL file"},
		{"a damaged list", rootOK + interOK + "-----BEGIN X509 CRL-----\nMAA=\n-----END X509 CRL-----\n", "could not load CRL file"},
	} {
		must(os.WriteFile(crlFile, []byte(tc.lists), 0o644))
		resp, err := newHTTPClient().Get(srv.URL)
		if err == nil {
			resp.Body.Close()
		}
		if (err == nil) != (tc.want == "") || err != nil && !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v, want %q", tc.what, err, tc.want)
		}
	}
	t.Setenv("SSL_CRL_FILE", dir+"/none")
	if _, err := newHTTPClient().Get(srv.URL); err == nil {
		t.Error("a CRL file that is not there: accepted")
	}
}
