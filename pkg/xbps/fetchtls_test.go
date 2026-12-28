package xbps

import (
	"bytes"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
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

// A connection fetch_ssl() cannot make is "Operation not permitted" to
// the library, with the category of an authentication that failed, and
// what went wrong is on the standard error, in the words of libfetch.
func TestFetchTLSFailure(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "data")
	}))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	defer srv.Close()
	_, port, _ := net.SplitHostPort(srv.Listener.Addr().String())
	plain := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	plain.Config.ErrorLog = log.New(io.Discard, "", 0)
	defer plain.Close()
	dir := t.TempDir()
	ca := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o644); err != nil {
		t.Fatal(err)
	}
	empty := filepath.Join(dir, "empty")
	os.WriteFile(empty, nil, 0o644)

	for _, c := range []struct {
		name string
		env  map[string]string
		url  string
		want string
	}{
		{"nobody vouches for it", nil, srv.URL,
			"Certificate verification failed for /O=Acme Co\nSSL_connect returned 1\n"},
		{"another name", map[string]string{"SSL_CA_CERT_FILE": ca}, "https://localhost:" + port,
			"SSL certificate subject doesn't match host localhost\n"},
		{"another name, and nobody vouches for it", nil, "https://localhost:" + port,
			"Certificate verification failed for /O=Acme Co\nSSL_connect returned 1\n"},
		{"no TLS there", map[string]string{"SSL_CA_CERT_FILE": ca}, "https" + strings.TrimPrefix(plain.URL, "http"),
			"SSL_connect returned 1\n"},
		{"no list", map[string]string{"SSL_CA_CERT_FILE": ca, "SSL_CRL_FILE": empty}, srv.URL,
			"Could not load CRL file " + empty + "\n"},
		{"no client certificate", map[string]string{"SSL_CA_CERT_FILE": ca, "SSL_CLIENT_CERT_FILE": dir + "/none"}, srv.URL,
			"Could not load client certificate " + dir + "/none\n"},
		{"no client key", map[string]string{"SSL_CA_CERT_FILE": ca, "SSL_CLIENT_CERT_FILE": ca}, srv.URL,
			"Could not load client key " + ca + "\n"},
		{"good", map[string]string{"SSL_CA_CERT_FILE": ca}, srv.URL, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("SSL_CA_CERT_PATH", dir)
			for k, v := range c.env {
				t.Setenv(k, v)
			}
			// The client is made anew, as a tool makes it when it starts.
			old := httpClient
			httpClient = sync.OnceValue(newHTTPClient)
			defer func() { httpClient = old }()
			var said bytes.Buffer
			fetchStderr = &said
			defer func() { fetchStderr = os.Stderr }()

			_, err := (&Handle{}).FetchFileDest(c.url+"/f", filepath.Join(t.TempDir(), "f"))
			if got := said.String(); got != c.want {
				t.Errorf("said %q, want %q", got, c.want)
			}
			if c.want == "" {
				if err != nil {
					t.Errorf("%v", err)
				}
				return
			}
			if got := FetchErrorString(err); got != "Operation not permitted" {
				t.Errorf("libfetch's text is %q", got)
			}
			if got := libfetchCode(err); got != fetchErrAuth {
				t.Errorf("code %d, want %d", got, fetchErrAuth)
			}
		})
	}
}

// The subject of a certificate as X509_NAME_oneline() writes it.
func TestX509NameOneline(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tmpl := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{
		Country: []string{"RO"}, Province: []string{"Cluj"}, Locality: []string{"Cluj-Napoca"},
		Organization: []string{"Caf\u00e9, Inc."}, OrganizationalUnit: []string{"a/b"}, CommonName: "*.example.org",
		ExtraNames: []pkix.AttributeTypeAndValue{{Type: asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 9, 1}, Value: "a@example.org"},
			{Type: asn1.ObjectIdentifier{1, 2, 3, 4}, Value: "x"}},
	}}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	const want = "/C=RO/ST=Cluj/L=Cluj-Napoca/O=Caf\\xC3\\xA9, Inc./OU=a\\/b/CN=*.example.org/emailAddress=a@example.org/1.2.3.4=x"
	if got := x509NameOneline(cert); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// testCA is a certificate made for a test, with its key.
type testCA struct {
	cert *x509.Certificate
	key  crypto.Signer
}

// testCert makes a certificate of 127.0.0.1 with that common name,
// signed by parent, or by itself when that is nil; change may make it
// another one, and key is its key when not nil.
func testCert(t *testing.T, name string, parent *testCA, key crypto.Signer, change func(*x509.Certificate)) *testCA {
	t.Helper()
	if key == nil {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		key = k
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: name},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		BasicConstraintsValid: true, IPAddresses: []net.IP{net.IPv4(127, 0, 0, 1)},
	}
	if change != nil {
		change(tmpl)
	}
	by := parent
	if by == nil {
		by = &testCA{tmpl, key}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, by.cert, key.Public(), by.key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return &testCA{cert, key}
}

// isCA makes a certificate one of an authority.
func isCA(c *x509.Certificate) {
	c.IsCA, c.KeyUsage = true, x509.KeyUsageCertSign|x509.KeyUsageCRLSign
}

// tlsFailure asks a server that sends those certificates, its own
// first, with those trusted, and returns what is said of the failure;
// "" when there is none.
func tlsFailure(t *testing.T, sent, trusted []*testCA) string {
	t.Helper()
	return tlsFailureWith(t, sent, trusted, false)
}

// tlsFailureWith is tlsFailure, with those certificates for the ones
// of the system when systemOnly, and no SSL_CA_CERT_FILE.
func tlsFailureWith(t *testing.T, sent, trusted []*testCA, systemOnly bool) string {
	t.Helper()
	var chain [][]byte
	for _, c := range sent {
		chain = append(chain, c.cert.Raw)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	srv.Config.ErrorLog = log.New(io.Discard, "", 0)
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{{Certificate: chain, PrivateKey: sent[0].key}}}
	srv.StartTLS()
	defer srv.Close()
	dir := t.TempDir()
	var pems []byte
	for _, c := range trusted {
		pems = append(pems, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: c.cert.Raw})...)
	}
	if err := os.WriteFile(filepath.Join(dir, "ca.pem"), pems, 0o644); err != nil {
		t.Fatal(err)
	}
	if systemOnly {
		// Neither variable: the certificates of the system, which
		// are those given here.
		for _, name := range []string{"SSL_CA_CERT_FILE", "SSL_CA_CERT_PATH"} {
			t.Setenv(name, "")
			os.Unsetenv(name)
		}
		pool := x509.NewCertPool()
		for _, c := range trusted {
			pool.AddCert(c.cert)
		}
		was := systemCertPool
		systemCertPool = func() (*x509.CertPool, error) { return pool.Clone(), nil }
		defer func() { systemCertPool = was }()
	} else {
		t.Setenv("SSL_CA_CERT_FILE", filepath.Join(dir, "ca.pem"))
		t.Setenv("SSL_CA_CERT_PATH", dir)
	}
	old := httpClient
	httpClient = sync.OnceValue(newHTTPClient)
	defer func() { httpClient = old }()
	var said bytes.Buffer
	fetchStderr = &said
	defer func() { fetchStderr = os.Stderr }()
	_, err := (&Handle{}).FetchFileDest(srv.URL+"/f", filepath.Join(dir, "f"))
	if (err != nil) != (said.Len() > 0) {
		t.Errorf("%v, and said %q", err, said.String())
	}
	return said.String()
}

// The certificate that is named is the one OpenSSL stops at: the one
// that may not sign, the one with an extension nobody knows, the one
// that is not for a server.
func TestFetchTLSRefusedCert(t *testing.T) {
	root := testCert(t, "root", nil, nil, isCA)
	inter := testCert(t, "inter", root, nil, isCA)
	leaf := testCert(t, "leaf", inter, nil, nil)
	noCA := testCert(t, "no authority", root, nil, nil)
	underNoCA := testCert(t, "under", noCA, nil, nil)
	odd := testCert(t, "odd", inter, nil, func(c *x509.Certificate) {
		c.ExtraExtensions = []pkix.Extension{{Id: asn1.ObjectIdentifier{1, 2, 3, 4, 5}, Critical: true, Value: []byte{5, 0}}}
	})
	forClients := testCert(t, "for clients", root, nil, func(c *x509.Certificate) {
		isCA(c)
		c.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	})
	underForClients := testCert(t, "under", forClients, nil, nil)
	const failed = "\nSSL_connect returned 1\n"
	for _, c := range []struct {
		name          string
		sent, trusted []*testCA
		want          string
	}{
		{"good", []*testCA{leaf, inter}, []*testCA{root}, ""},
		{"no authority for it", []*testCA{leaf, inter}, []*testCA{noCA}, "Certificate verification failed for /CN=inter" + failed},
		{"signed by one that may not", []*testCA{underNoCA, noCA}, []*testCA{root}, "Certificate verification failed for /CN=no authority" + failed},
		{"an extension nobody knows", []*testCA{odd, inter}, []*testCA{root}, "Certificate verification failed for /CN=odd" + failed},
		{"an authority for clients", []*testCA{underForClients, forClients}, []*testCA{root}, "Certificate verification failed for /CN=for clients" + failed},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := tlsFailure(t, c.sent, c.trusted); got != c.want {
				t.Errorf("said %q, want %q", got, c.want)
			}
		})
	}
}

// A certificate that is trusted and not signed by itself ends no
// chain: OpenSSL looks for its issuer, as libfetch sets it up.
func TestFetchTLSChainEnd(t *testing.T) {
	root := testCert(t, "root", nil, nil, isCA)
	inter := testCert(t, "inter", root, nil, isCA)
	leaf := testCert(t, "leaf", inter, nil, nil)
	alone := testCert(t, "alone", nil, nil, nil)
	const failed = "\nSSL_connect returned 1\n"
	for _, c := range []struct {
		name          string
		sent, trusted []*testCA
		want          string
	}{
		{"the root", []*testCA{leaf, inter}, []*testCA{root}, ""},
		{"the root, sent too", []*testCA{leaf, inter, root}, []*testCA{root}, ""},
		{"the root and more", []*testCA{leaf}, []*testCA{inter, root}, ""},
		{"its own, signed by itself", []*testCA{alone}, []*testCA{alone}, ""},
		{"the intermediate only", []*testCA{leaf, inter}, []*testCA{inter}, "Certificate verification failed for /CN=inter" + failed},
		{"its own, and the root of those it sent", []*testCA{leaf, inter}, []*testCA{leaf, root}, ""},
		{"the intermediate only, not sent", []*testCA{leaf}, []*testCA{inter}, "Certificate verification failed for /CN=inter" + failed},
		{"the intermediate only, the root sent", []*testCA{leaf, inter, root}, []*testCA{inter}, "Certificate verification failed for /CN=inter" + failed},
		{"its own only", []*testCA{leaf, inter}, []*testCA{leaf}, "Certificate verification failed for /CN=inter" + failed},
		{"its own only, and nothing sent", []*testCA{leaf}, []*testCA{leaf}, "Certificate verification failed for /CN=leaf" + failed},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := tlsFailure(t, c.sent, c.trusted); got != c.want {
				t.Errorf("said %q, want %q", got, c.want)
			}
		})
	}
}

// A key OpenSSL takes for too small is refused, the server's or an
// authority's.
func TestFetchTLSKeyLevel(t *testing.T) {
	small, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Skip(err)
	}
	big, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	root := testCert(t, "root", nil, nil, isCA)
	weakLeaf := testCert(t, "small key", root, small, nil)
	goodLeaf := testCert(t, "key of 2048 bits", root, big, nil)
	weakRoot := testCert(t, "small root", nil, small, isCA)
	underWeak := testCert(t, "under", weakRoot, nil, nil)
	const failed = "\nSSL_connect returned 1\n"
	for _, c := range []struct {
		name          string
		sent, trusted []*testCA
		want          string
	}{
		{"2048 bits", []*testCA{goodLeaf}, []*testCA{root}, ""},
		{"1024 bits", []*testCA{weakLeaf}, []*testCA{root}, "Certificate verification failed for /CN=small key" + failed},
		{"an authority of 1024 bits", []*testCA{underWeak}, []*testCA{weakRoot}, "Certificate verification failed for /CN=small root" + failed},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := tlsFailure(t, c.sent, c.trusted); got != c.want {
				t.Errorf("said %q, want %q", got, c.want)
			}
		})
	}
}

// A certificate whose key is for signing certificates only is none of
// a server.
func TestFetchTLSServerUsage(t *testing.T) {
	root := testCert(t, "root", nil, nil, isCA)
	usage := func(u x509.KeyUsage) func(*x509.Certificate) {
		return func(c *x509.Certificate) { c.KeyUsage = u }
	}
	const failed = "\nSSL_connect returned 1\n"
	for _, c := range []struct {
		name string
		leaf *testCA
		want string
	}{
		{"no keyUsage", testCert(t, "any", root, nil, nil), ""},
		{"digitalSignature", testCert(t, "signs", root, nil, usage(x509.KeyUsageDigitalSignature)), ""},
		{"keyAgreement", testCert(t, "agrees", root, nil, usage(x509.KeyUsageKeyAgreement)), ""},
		{"keyCertSign only", testCert(t, "signs certificates", root, nil, usage(x509.KeyUsageCertSign)),
			"Certificate verification failed for /CN=signs certificates" + failed},
		{"cRLSign and dataEncipherment", testCert(t, "signs lists", root, nil, usage(x509.KeyUsageCRLSign|x509.KeyUsageDataEncipherment)),
			"Certificate verification failed for /CN=signs lists" + failed},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := tlsFailure(t, []*testCA{c.leaf}, []*testCA{root}); got != c.want {
				t.Errorf("said %q, want %q", got, c.want)
			}
		})
	}
}

// What stands above a trusted certificate that is not signed by itself
// is held to the rules too, up to the root: an intermediate authority
// or the server's own certificate in SSL_CA_CERT_FILE makes nothing
// above it good.
func TestFetchTLSAboveTrusted(t *testing.T) {
	small, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Skip(err)
	}
	root := testCert(t, "root", nil, nil, isCA)
	smallRoot := testCert(t, "small root", nil, small, isCA)
	_, ten, _ := net.ParseCIDR("10.0.0.0/8")
	for _, c := range []struct {
		name  string
		root  *testCA
		above func(*x509.Certificate) // what the authority under the root is
		good  bool
	}{
		{"an authority as any other", root, isCA, true},
		{"a root with a key of 1024 bits", smallRoot, isCA, false},
		{"a path of no further authority", root, func(c *x509.Certificate) { isCA(c); c.MaxPathLen, c.MaxPathLenZero = 0, true }, false},
		{"names that are not the server's", root, func(c *x509.Certificate) {
			isCA(c)
			c.PermittedIPRanges, c.PermittedDNSDomainsCritical = []*net.IPNet{ten}, true
		}, false},
		{"an authority for clients", root, func(c *x509.Certificate) { isCA(c); c.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth} }, false},
		{"a key that may not sign certificates", root, func(c *x509.Certificate) { c.IsCA, c.KeyUsage = true, x509.KeyUsageDigitalSignature }, false},
		{"an extension nobody knows", root, func(c *x509.Certificate) {
			isCA(c)
			c.ExtraExtensions = []pkix.Extension{{Id: asn1.ObjectIdentifier{1, 2, 3, 4, 5}, Critical: true, Value: []byte{5, 0}}}
		}, false},
		{"a signature made with SHA-1", root, func(c *x509.Certificate) { isCA(c); c.SignatureAlgorithm = x509.ECDSAWithSHA1 }, false},
		{"no authority at all", root, nil, false},
	} {
		above := testCert(t, "above", c.root, nil, c.above)
		trusted := testCert(t, "trusted authority", above, nil, isCA)
		leaf := testCert(t, "leaf", trusted, nil, nil)
		sent := []*testCA{leaf, trusted, above}
		for _, with := range []struct {
			name    string
			trusted []*testCA
		}{
			{"the root alone", []*testCA{c.root}},
			{"and the authority below", []*testCA{c.root, trusted}},
			{"and the certificate of the server", []*testCA{c.root, leaf}},
			{"and both", []*testCA{leaf, trusted, c.root}},
		} {
			t.Run(c.name+"/"+with.name, func(t *testing.T) {
				got := tlsFailure(t, sent, with.trusted)
				if c.good && got != "" {
					t.Errorf("said %q, want nothing", got)
				}
				if !c.good && !strings.HasPrefix(got, "Certificate verification failed for /CN=") {
					t.Errorf("said %q, want a certificate refused", got)
				}
			})
		}
	}
}

// anyExtendedKeyUsage is not the usage of a server, of its certificate
// or of an authority above it.
func TestFetchTLSAnyUsage(t *testing.T) {
	root := testCert(t, "root", nil, nil, isCA)
	eku := func(u ...x509.ExtKeyUsage) func(*x509.Certificate) {
		return func(c *x509.Certificate) { c.ExtKeyUsage = u }
	}
	anyCA := testCert(t, "authority for any", root, nil, func(c *x509.Certificate) { isCA(c); c.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageAny} })
	const failed = "\nSSL_connect returned 1\n"
	for _, c := range []struct {
		name string
		sent []*testCA
		want string
	}{
		{"serverAuth", []*testCA{testCert(t, "server", root, nil, eku(x509.ExtKeyUsageServerAuth))}, ""},
		{"any and serverAuth", []*testCA{testCert(t, "both", root, nil, eku(x509.ExtKeyUsageAny, x509.ExtKeyUsageServerAuth))}, ""},
		{"any", []*testCA{testCert(t, "any", root, nil, eku(x509.ExtKeyUsageAny))}, "Certificate verification failed for /CN=any" + failed},
		{"under an authority for any", []*testCA{testCert(t, "under", anyCA, nil, nil), anyCA}, "Certificate verification failed for /CN=authority for any" + failed},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := tlsFailure(t, c.sent, []*testCA{root}); got != c.want {
				t.Errorf("said %q, want %q", got, c.want)
			}
		})
	}
}

// md5Signed is a certificate with the signature of that key made over
// again with MD5, which crypto/x509 neither makes nor verifies.
func md5Signed(t *testing.T, c *x509.Certificate, key *rsa.PrivateKey) *x509.Certificate {
	t.Helper()
	sha256WithRSA := []byte{0x2a, 0x86, 0x48, 0x86, 0xf7, 0x0d, 0x01, 0x01, 0x0b}
	md5WithRSA := []byte{0x2a, 0x86, 0x48, 0x86, 0xf7, 0x0d, 0x01, 0x01, 0x04}
	tbs := bytes.Replace(c.RawTBSCertificate, sha256WithRSA, md5WithRSA, 1)
	sum := md5.Sum(tbs)
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.MD5, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	der, err := asn1.Marshal(struct {
		TBS asn1.RawValue
		Alg pkix.AlgorithmIdentifier
		Sig asn1.BitString
	}{asn1.RawValue{FullBytes: tbs}, pkix.AlgorithmIdentifier{Algorithm: asn1.ObjectIdentifier{1, 2, 840, 113549, 1, 1, 4}, Parameters: asn1.NullRawValue}, asn1.BitString{Bytes: sig, BitLength: len(sig) * 8}})
	if err != nil {
		t.Fatal(err)
	}
	out, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	if out.SignatureAlgorithm != x509.MD5WithRSA {
		t.Fatalf("the signature is of %v", out.SignatureAlgorithm)
	}
	return out
}

// A root is a certificate that its own key has signed. One whose
// signature is of MD5, as old private roots have it, cannot be
// verified and is a root all the same; one that another key has
// signed under the same name is none, with key identifiers or
// without.
func TestFetchTLSRootSignature(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	root := testCert(t, "root", nil, key, isCA)
	leaf := testCert(t, "leaf", root, nil, nil)
	old := md5Signed(t, root.cert, key)
	if got := tlsFailure(t, []*testCA{leaf}, []*testCA{{old, key}}); got != "" {
		t.Errorf("a root signed with MD5: said %q, want nothing", got)
	}
	const refused = "Certificate verification failed for /CN=root\n"
	// A signature of MD5 is passed over, the key identifiers are not:
	// an authority that names the key of another for its issuer is
	// no root, whatever its signature is made with.
	otherKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	other := testCert(t, "root", nil, otherKey, isCA)
	named := testCert(t, "root", other, key, func(c *x509.Certificate) {
		isCA(c)
		c.SubjectKeyId, c.AuthorityKeyId = []byte{1, 2, 3}, other.cert.SubjectKeyId
	})
	namedOld := md5Signed(t, named.cert, otherKey)
	if bytes.Equal(namedOld.AuthorityKeyId, namedOld.SubjectKeyId) || len(namedOld.AuthorityKeyId) == 0 {
		t.Fatalf("the identifiers are %x and %x", namedOld.AuthorityKeyId, namedOld.SubjectKeyId)
	}
	leafOfNamed := testCert(t, "leaf", named, nil, nil)
	if got := tlsFailure(t, []*testCA{leafOfNamed}, []*testCA{{namedOld, key}}); !strings.HasPrefix(got, refused) {
		t.Errorf("signed with MD5 by the key it names: said %q, want the certificate refused", got)
	}
	// The same root with a signature that is none of its key.
	raw := bytes.Clone(root.cert.Raw)
	raw[len(raw)-1] ^= 1
	broken, err := x509.ParseCertificate(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got := tlsFailure(t, []*testCA{leaf}, []*testCA{{broken, key}}); !strings.HasPrefix(got, refused) {
		t.Errorf("a signature that is not its own: said %q, want the certificate refused", got)
	}
	stranger := testCert(t, "root", nil, nil, isCA)
	for _, c := range []struct {
		name  string
		key   crypto.Signer
		under func(*x509.Certificate)
	}{
		{"the key of another named for its issuer", nil, func(c *x509.Certificate) {
			isCA(c)
			c.SubjectKeyId, c.AuthorityKeyId = []byte{1, 2, 3}, stranger.cert.SubjectKeyId
		}},
		// crypto/x509 names no key of the issuer when the names are
		// the same: nothing but the signature tells.
		{"no key named for its issuer", nil, isCA},
		{"a key of another kind than the signature", key, isCA},
	} {
		under := testCert(t, "root", stranger, c.key, c.under)
		if c.name != "the key of another named for its issuer" && len(under.cert.AuthorityKeyId) != 0 {
			t.Fatalf("%s: the certificate names %x", c.name, under.cert.AuthorityKeyId)
		}
		leaf := testCert(t, "leaf", under, nil, nil)
		for _, trusted := range [][]*testCA{{under}, {stranger, under}} {
			t.Run(fmt.Sprintf("%s/%d trusted", c.name, len(trusted)), func(t *testing.T) {
				got := tlsFailure(t, []*testCA{leaf, under}, trusted)
				if len(trusted) == 1 && !strings.HasPrefix(got, refused) {
					t.Errorf("said %q, want the certificate refused", got)
				}
				if len(trusted) == 2 && got != "" {
					t.Errorf("with its issuer trusted: said %q, want nothing", got)
				}
			})
		}
	}
}

// Among the certificates of the system too, one that is not signed by
// itself ends no chain.
func TestFetchTLSSystemChainEnd(t *testing.T) {
	root := testCert(t, "root", nil, nil, isCA)
	inter := testCert(t, "inter", root, nil, isCA)
	leaf := testCert(t, "leaf", inter, nil, nil)
	sent := []*testCA{leaf, inter}
	if got := tlsFailureWith(t, sent, []*testCA{root}, true); got != "" {
		t.Errorf("the root: said %q, want nothing", got)
	}
	if got := tlsFailureWith(t, sent, []*testCA{inter, root}, true); got != "" {
		t.Errorf("the root and the intermediate: said %q, want nothing", got)
	}
	want := "Certificate verification failed for /CN=inter\nSSL_connect returned 1\n"
	if got := tlsFailureWith(t, sent, []*testCA{inter}, true); got != want {
		t.Errorf("the intermediate alone: said %q, want %q", got, want)
	}
}
