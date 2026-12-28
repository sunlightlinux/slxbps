package xbps

import (
	"archive/tar"
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/klauspost/compress/zstd"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// repodata builds an <arch>-repodata archive as xbps-rindex does: a
// zstd-compressed tar of index.plist, index-meta.plist and stage.plist.
func repodata(t *testing.T, s signer, signedBy string) []byte {
	t.Helper()
	index := plist.NewDict()
	pkg := plist.NewDict()
	pkg.SetString("pkgver", "foo-1.0_1")
	pkg.SetString("architecture", "x86_64")
	index.Set("foo", pkg)
	meta := plist.NewDict()
	meta.Set("public-key", plist.Data(s.pem))
	meta.Set("public-key-size", plist.Uint(2048))
	meta.SetString("signature-by", signedBy)
	meta.SetString("signature-type", "rsa")

	var buf bytes.Buffer
	zw, err := zstd.NewWriter(&buf)
	if err != nil {
		t.Fatal(err)
	}
	tw := tar.NewWriter(zw)
	for _, m := range []struct {
		name string
		body []byte
	}{
		{"index.plist", plist.Externalize(index)},
		{"index-meta.plist", plist.Externalize(meta)},
		{"stage.plist", nil},
	} {
		tw.WriteHeader(&tar.Header{Name: m.name, Mode: 0o644, Size: int64(len(m.body))})
		tw.Write(m.body)
	}
	tw.Close()
	zw.Close()
	return buf.Bytes()
}

// The whole chain a signed installation goes through, over HTTP: sync
// the index, open the repository, import its key with the user's
// consent, download a package and its signature, verify.
//
// Then the repository changes hands. The new owner serves an index
// naming their own key and packages signed with it, all of it
// internally consistent. Nothing they serve verifies unless the user is
// asked about the new fingerprint and says yes.
func TestTrustChainOverHTTP(t *testing.T) {
	needLoopback(t)
	owner, attacker := newSigner(t), newSigner(t)
	pkgBody := []byte("the package")

	var mu sync.Mutex
	current := owner
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		s := current
		mu.Unlock()
		switch r.URL.Path {
		case "/repo/x86_64-repodata":
			w.Write(repodata(t, s, "the signer"))
		case "/repo/foo-1.0_1.x86_64.xbps":
			w.Write(pkgBody)
		case "/repo/foo-1.0_1.x86_64.xbps.sig2":
			w.Write(s.sign(t, pkgBody))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	uri := srv.URL + "/repo"
	keepCwd(t)

	answer, asked := 1, []string{}
	h := &Handle{Metadir: t.TempDir(), NativeArch: "x86_64",
		Repositories: []string{uri},
		StateCb: func(d StateCbData) int {
			if d.State == CbStateRepoKeyImport {
				asked = append(asked, d.Arg)
				return answer
			}
			return 0
		}}
	cache := t.TempDir()
	fetchPkg := func() string {
		t.Helper()
		pkg := filepath.Join(cache, "foo-1.0_1.x86_64.xbps")
		os.Remove(pkg)
		os.Remove(pkg + ".sig2")
		for _, suffix := range []string{"", ".sig2"} {
			if rv, err := h.FetchFileDest(uri+"/foo-1.0_1.x86_64.xbps"+suffix, pkg+suffix); rv != FetchDone {
				t.Fatal(rv, err)
			}
		}
		return pkg
	}
	open := func() *Repo {
		t.Helper()
		if rv := h.RepoSync(uri); rv != 0 {
			t.Fatalf("RepoSync = %d", rv)
		}
		r, rv := h.RepoOpen(uri)
		if r == nil {
			t.Fatalf("RepoOpen: %v", rv)
		}
		if !r.IsSigned {
			t.Fatal("repository not seen as signed")
		}
		return r
	}

	// Before the key is accepted nothing verifies.
	r := open()
	pkg := fetchPkg()
	if r.VerifyFileSignature(pkg) {
		t.Fatal("verified with a key nobody accepted")
	}
	if rv := r.KeyImport(); rv != 0 {
		t.Fatalf("KeyImport: %v", rv)
	}
	if len(asked) != 1 || asked[0] != Pubkey2fp(owner.pem) {
		t.Fatalf("asked about %v, want the owner's fingerprint", asked)
	}
	if !r.VerifyFileSignature(pkg) {
		t.Fatal("a package signed by the accepted key does not verify")
	}

	// The repository changes hands.
	mu.Lock()
	current = attacker
	mu.Unlock()
	r = open()
	pkg = fetchPkg()
	if r.VerifyFileSignature(pkg) {
		t.Fatal("a package signed by the new, unaccepted key verified")
	}
	answer = 0
	if rv := r.KeyImport(); rv == 0 {
		t.Fatal("the new key was imported against the user's answer")
	}
	if len(asked) != 2 || asked[1] != Pubkey2fp(attacker.pem) {
		t.Fatalf("the user was not shown the new fingerprint: %v", asked)
	}
	if r.VerifyFileSignature(pkg) {
		t.Fatal("verified after a refused import")
	}
	if ents, _ := os.ReadDir(filepath.Join(h.Metadir, "keys")); len(ents) != 1 {
		t.Fatalf("key store holds %d keys, want only the owner's", len(ents))
	}
}
