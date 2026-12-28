package xbps

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"math/big"
	"slices"
	"testing"
	"time"
)

// FuzzTrustChains: certificates that sign one another as they like,
// some sent by a server and some trusted: every chain found ends at a
// trusted certificate that is signed with its own key, however the
// sent ones name themselves. Each certificate is four bytes: its name
// and key, the one that signs it, and what it says of itself.
func FuzzTrustChains(f *testing.F) {
	// A root, an intermediate one and a server; a server alone that
	// signs itself; two that sign each other.
	f.Add([]byte{0, 0, 1, 0, 5, 0, 1, 0, 10, 1, 0, 0}, uint8(6), uint8(1))
	f.Add([]byte{0, 0, 1, 0, 5, 1, 1, 0}, uint8(3), uint8(0))
	f.Add([]byte{0, 1, 1, 0, 5, 0, 1, 0, 0, 1, 1, 6}, uint8(7), uint8(2))
	var keys [3]*ecdsa.PrivateKey
	for i := range keys {
		k, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			f.Fatal(err)
		}
		keys[i] = k
	}
	f.Fuzz(func(t *testing.T, spec []byte, sentSet, trustedSet uint8) {
		n := min(len(spec)/4, 6)
		if n < 2 {
			return
		}
		key := func(i int) *ecdsa.PrivateKey { return keys[int(spec[4*i])/3%3] }
		name := func(i int) pkix.Name {
			return pkix.Name{CommonName: []string{"a", "b", "c"}[spec[4*i]%3]}
		}
		now := time.Now()
		certs := make([]*x509.Certificate, n)
		for i := range certs {
			by, flags := int(spec[4*i+1])%n, spec[4*i+2]
			says := spec[4*i+3]
			tpl := &x509.Certificate{
				SerialNumber:          big.NewInt(int64(i + 1)),
				Subject:               name(i),
				NotBefore:             now.Add(-time.Hour),
				NotAfter:              now.Add(time.Hour),
				BasicConstraintsValid: true,
				IsCA:                  flags&1 != 0,
				DNSNames:              []string{"h"},
			}
			if flags&2 != 0 {
				tpl.NotAfter = now.Add(-time.Minute)
			}
			if says&1 != 0 {
				tpl.SubjectKeyId = []byte{1 + spec[4*i]/3%3}
			}
			parent := &x509.Certificate{Subject: name(by)}
			if says&2 != 0 {
				parent.SubjectKeyId = []byte{1 + spec[4*by]/3%3}
			}
			if says&4 != 0 {
				// The issuer by another name than the signer's.
				parent.Subject = name(i)
			}
			der, err := x509.CreateCertificate(rand.Reader, tpl, parent, &key(i).PublicKey, key(by))
			if err != nil {
				return
			}
			if certs[i], err = x509.ParseCertificate(der); err != nil {
				return
			}
		}
		// The last one is the server's; the others follow it.
		sent := []*x509.Certificate{certs[n-1]}
		store := &trustStore{}
		for i, c := range certs {
			if i < n-1 && sentSet&(1<<i) != 0 {
				sent = append(sent, c)
			}
			if trustedSet&(1<<i) != 0 {
				store.named = append(store.named, c)
			}
		}
		own := func(c *x509.Certificate) bool {
			return c.CheckSignature(c.SignatureAlgorithm, c.RawTBSCertificate, c.Signature) == nil
		}
		for _, c := range certs {
			if signedByItself(c) && (!own(c) || string(c.RawIssuer) != string(c.RawSubject)) {
				t.Fatalf("%x: taken for signed by itself", spec)
			}
			ok, end := store.walk(c, sent, false, 10)
			if end == nil || ok && (!own(end) || !slices.ContainsFunc(store.named, end.Equal)) {
				t.Fatalf("%x %d %d: walk ends trusted at one that is not", spec, sentSet, trustedSet)
			}
		}
		chains, err := store.fullChains(tls.ConnectionState{PeerCertificates: sent})
		if err != nil {
			return
		}
		if len(chains) == 0 {
			t.Fatal("no chain and no error")
		}
		for _, chain := range chains {
			end := chain[len(chain)-1]
			if !chain[0].Equal(sent[0]) || !own(end) || !slices.ContainsFunc(store.named, end.Equal) {
				t.Fatalf("%x %d %d: a chain ends at one that is not trusted", spec, sentSet, trustedSet)
			}
			for i := range chain[:len(chain)-1] {
				if err := chain[i+1].CheckSignature(chain[i].SignatureAlgorithm, chain[i].RawTBSCertificate, chain[i].Signature); err != nil {
					t.Fatalf("%x: a link that was not signed: %v", spec, err)
				}
			}
		}
	})
}
