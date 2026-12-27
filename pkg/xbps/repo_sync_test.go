package xbps

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// voidRepo is a repository whose index-meta is the one the Void
// repositories serve (testdata/void-index-meta.plist, out of a real
// x86_64-repodata).
func voidRepo(t *testing.T, h *Handle) *Repo {
	t.Helper()
	meta, err := plist.DictFromFile(filepath.Join("testdata", "void-index-meta.plist"))
	if err != nil {
		t.Fatal(err)
	}
	return &Repo{h: h, URI: "https://repo.example/current", Idxmeta: meta}
}

// Importing Void's key from Void's index must write the file the C xbps
// wrote when it imported the same key: data/<fingerprint>.plist is that
// file, as upstream ships it.
func TestKeyImportWritesWhatTheCToolWrites(t *testing.T) {
	var asked []StateCbData
	h := &Handle{Metadir: t.TempDir(), StateCb: func(d StateCbData) int {
		asked = append(asked, d)
		return 1
	}}
	r := voidRepo(t, h)
	if rv := r.KeyImport(); rv != 0 {
		t.Fatalf("KeyImport: %v", rv)
	}
	if len(asked) != 1 || asked[0].State != CbStateRepoKeyImport ||
		asked[0].Arg != strings.TrimSuffix(voidKey, ".plist") ||
		asked[0].Desc != "`https://repo.example/current' repository has been RSA signed by \"Void Linux\"" {
		t.Fatalf("the question put to the user: %+v", asked)
	}
	got, err := os.ReadFile(filepath.Join(h.Metadir, "keys", voidKey))
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile(filepath.Join("..", "..", "data", voidKey))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("key file differs from the one the C xbps wrote:\n%s", got)
	}

	// Stored: not asked again, and a package signed by Void verifies
	// through the imported key.
	asked = nil
	if rv := r.KeyImport(); rv != 0 || len(asked) != 0 {
		t.Fatalf("second import: rv %v, asked %d times", rv, len(asked))
	}
}

// A name that has room for a line of its own with a fingerprint is cut
// where the user is asked, and stored as it is.
func TestKeyImportLongSigner(t *testing.T) {
	const fake = "Fingerprint: 00:11:22:33:44:55:66:77:88:99:aa:bb:cc:dd:ee:ff"
	for _, c := range []struct{ name, shown string }{
		{fake, "..."},
		{"Void" + strings.Repeat(" ", 100) + fake, "Void..."},
		{"Void Linux  <a@b.example>", "Void Linux  <a@b.example>"},
		{"Me fInGeRpRiNt", "Me ..."},
		{"Me Finger\u200bprint: x", "Me ..."},
		{"Me 00:11 22:33 key", "Me 00:11 22:33 key"},
		{"Me AA:bb:0C", "Me ..."},
		{"Me 0\u20600:11:22", "Me ..."},
		{"Me \u00a0\u3000x", "Me..."},
		{"Me\u3164\u3164\u3164x", "Me..."},
		{"Me \u202etnirp", "Me ..."},
		{"نام\u200cها <a@b.example>", "نام\u200cها <a@b.example>"},
		{strings.Repeat("x", 58) + "00:11:22", strings.Repeat("x", 58) + "..."},
		{strings.Repeat("x", 60) + "00:11:22", strings.Repeat("x", 56) + "..."},
		{strings.Repeat("é", 59), strings.Repeat("é", 59)},
		{strings.Repeat("é", 60), strings.Repeat("é", 56) + "..."},
	} {
		var desc string
		h := &Handle{Metadir: t.TempDir(), StateCb: func(d StateCbData) int { desc = d.Desc; return 1 }}
		r := voidRepo(t, h)
		r.Idxmeta.SetString("signature-by", c.name)
		if rv := r.KeyImport(); rv != 0 {
			t.Fatalf("%q: %v", c.name, rv)
		}
		if !strings.HasSuffix(desc, "signed by \""+c.shown+"\"") {
			t.Errorf("%q: asked with %q", c.name, desc)
		}
		d, err := plist.DictFromFile(filepath.Join(h.Metadir, "keys", voidKey))
		if err != nil || d.Str("signature-by") != c.name {
			t.Errorf("%q: stored %q, %v", c.name, d.Str("signature-by"), err)
		}
	}
}

// Where the text before the name fills the lines of the terminal, a name
// needs no blanks to begin one: no width and no URL makes a line of it
// that reads as the one with the fingerprint.
func TestSignerMakesNoFingerprintLine(t *testing.T) {
	const fake = "Fingerprint: 00:11:22:33:44:55:66:77:88:99:aa:bb:cc:dd:ee:ff"
	for _, name := range []string{fake[:59], fake, "x" + fake[:58], "Me " + fake[:55]} {
		var desc string
		h := &Handle{Metadir: t.TempDir(), StateCb: func(d StateCbData) int { desc = d.Desc; return 0 }}
		r := voidRepo(t, h)
		r.URI = "https://repo.example.org/current/aarch64/x" // 42, and 80 with what follows
		r.Idxmeta.SetString("signature-by", name)
		r.KeyImport()
		if !strings.HasPrefix(desc, "`"+r.URI+"'") || strings.Index(desc, "\"")+1 != 80 {
			t.Fatalf("not aligned: %q", desc)
		}
		for width := 1; width <= 200; width++ {
			for s := desc; s != ""; s = s[min(width, len(s)):] {
				if l := s[:min(width, len(s))]; strings.HasPrefix(l, "Fingerprint") || strings.Contains(l, "00:11:22") {
					t.Errorf("%q on %d columns has the line %q", name, width, l)
				}
			}
		}
	}
}

func TestKeyImportNeedsConsent(t *testing.T) {
	for name, cb := range map[string]func(StateCbData) int{
		"no callback":     nil,
		"answer 0":        func(StateCbData) int { return 0 },
		"negative answer": func(StateCbData) int { return -1 },
	} {
		t.Run(name, func(t *testing.T) {
			h := &Handle{Metadir: t.TempDir(), StateCb: cb}
			if rv := voidRepo(t, h).KeyImport(); rv != syscall.EAGAIN {
				t.Fatalf("rv = %v, want EAGAIN", rv)
			}
			if ents, _ := os.ReadDir(h.Metadir); len(ents) != 0 {
				t.Fatalf("something was written without consent: %v", ents)
			}
		})
	}
}

func TestKeyImportRefusesIncompleteMeta(t *testing.T) {
	yes := func(StateCbData) int { return 1 }
	for name, edit := range map[string]func(*plist.Dict){
		"no signer":          func(d *plist.Dict) { d.Remove("signature-by") },
		"no key":             func(d *plist.Dict) { d.Remove("public-key") },
		"key is a string":    func(d *plist.Dict) { d.SetString("public-key", "x") },
		"key is not a key":   func(d *plist.Dict) { d.Set("public-key", plist.Data("garbage")) },
		"no size":            func(d *plist.Dict) { d.Remove("public-key-size") },
		"size 0":             func(d *plist.Dict) { d.Set("public-key-size", plist.Int(0)) },
		"size beyond uint16": func(d *plist.Dict) { d.Set("public-key-size", plist.Int(70000)) },
	} {
		t.Run(name, func(t *testing.T) {
			asked := 0
			h := &Handle{Metadir: t.TempDir(), StateCb: func(d StateCbData) int { asked++; return yes(d) }}
			r := voidRepo(t, h)
			edit(r.Idxmeta)
			if rv := r.KeyImport(); rv != syscall.EINVAL {
				t.Fatalf("rv = %v, want EINVAL", rv)
			}
			if asked != 0 {
				t.Error("the user was asked about a key that cannot be used")
			}
			if ents, _ := os.ReadDir(h.Metadir); len(ents) != 0 {
				t.Fatalf("written: %v", ents)
			}
		})
	}
	// Unsigned: nothing to do, and not an error.
	h := &Handle{Metadir: t.TempDir(), StateCb: yes}
	if rv := (&Repo{h: h, URI: "u"}).KeyImport(); rv != 0 {
		t.Errorf("unsigned repository: %v", rv)
	}
}

func TestRepoSync(t *testing.T) {
	keepCwd(t)
	served := []byte("not really repodata, sync does not look inside")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/current/x86_64-repodata" {
			http.NotFound(w, r)
			return
		}
		http.ServeContent(w, r, "", fetchMtime, bytes.NewReader(served))
	}))
	defer srv.Close()

	var states []StateCbData
	h := &Handle{Metadir: t.TempDir(), NativeArch: "x86_64",
		StateCb: func(d StateCbData) int { states = append(states, d); return 0 }}
	uri := srv.URL + "/current"
	fixed, _ := RemoteRepoString(uri)
	cached := filepath.Join(h.Metadir, fixed, "x86_64-repodata")

	// A private umask must not make the index private.
	old := syscall.Umask(0o077)
	rv := h.RepoSync(uri)
	if now := syscall.Umask(old); now != 0o077 {
		t.Errorf("umask left at %o", now)
	}
	if rv != 0 {
		t.Fatalf("RepoSync = %d, states %+v", rv, states)
	}
	if b, _ := os.ReadFile(cached); !bytes.Equal(b, served) {
		t.Fatalf("cached index: %q", b)
	}
	if st, _ := os.Stat(cached); st.Mode().Perm() != 0o644 {
		t.Errorf("index mode %o, want 644", st.Mode().Perm())
	}
	if st, _ := os.Stat(filepath.Dir(cached)); st.Mode().Perm() != 0o755 {
		t.Errorf("repodir mode %o, want 755", st.Mode().Perm())
	}
	if len(states) != 1 || states[0].State != CbStateReposync || states[0].Arg != uri+"/x86_64-repodata" {
		t.Errorf("states: %+v", states)
	}

	// Current already: still 0, as upstream folds "unchanged" into it.
	if rv := h.RepoSync(uri); rv != 0 {
		t.Errorf("second sync = %d", rv)
	}
	// The target architecture selects the index.
	states = nil
	h.TargetArch = "aarch64"
	if rv := h.RepoSync(uri); rv != -1 {
		t.Errorf("sync of a missing index = %d", rv)
	}
	if len(states) != 2 || states[1].State != CbStateReposyncFail || states[1].Err != 404 ||
		states[1].Desc != "[reposync] failed to fetch file `"+uri+"/aarch64-repodata': Not Found" {
		t.Errorf("failure states: %+v", states)
	}
	// A local repository has no cache.
	if rv := h.RepoSync("/some/dir"); rv != 0 {
		t.Errorf("local repository = %d", rv)
	}
}

func TestRpoolSync(t *testing.T) {
	keepCwd(t)
	var hits []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits = append(hits, r.URL.Path)
		if strings.HasPrefix(r.URL.Path, "/bad/") {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte("x"))
	}))
	defer srv.Close()
	h := &Handle{Metadir: t.TempDir(), NativeArch: "x86_64",
		Repositories: []string{srv.URL + "/bad", "/local", srv.URL + "/good"}}
	// A failing repository does not stop the next one.
	if rv := h.RpoolSync(""); rv != 0 {
		t.Fatal(rv)
	}
	if strings.Join(hits, " ") != "/bad/x86_64-repodata /good/x86_64-repodata" {
		t.Errorf("requests: %v", hits)
	}
	hits = nil
	h.RpoolSync(srv.URL + "/good")
	if strings.Join(hits, " ") != "/good/x86_64-repodata" {
		t.Errorf("requests for one repository: %v", hits)
	}
}

// keepCwd brings the test back to its directory: synchronising a
// repository changes it, as upstream does.
func keepCwd(t *testing.T) {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chdir(wd) })
}

// The signer's name is the index's to choose and is shown above the
// fingerprint: with control characters in it the user is not asked and
// nothing is stored.
func TestKeyImportRefusesControlCharactersInTheName(t *testing.T) {
	for _, name := range []string{
		"Void\x1b[8m",
		"Void\"\nFingerprint: 00:11\nDo you want to import this public key? [Y/n] \x1b[30;40m",
		"Void\r",
		"Void\b\b\b\bEvil",
		"Void\x7f",
		"Void\u009b8m",  // CSI of the C1 set, in UTF-8
		"Void\x9b8m",    // and as a byte
		"Void\x00Linux", // cut short by C
		"\t",
	} {
		asked := 0
		h := &Handle{Metadir: t.TempDir(), StateCb: func(StateCbData) int { asked++; return 1 }}
		r := voidRepo(t, h)
		r.Idxmeta.SetString("signature-by", name)
		if rv := r.KeyImport(); rv != syscall.EINVAL {
			t.Errorf("%q: rv = %v, want EINVAL", name, rv)
		}
		if asked != 0 {
			t.Errorf("%q: the user was asked", name)
		}
		if ents, _ := os.ReadDir(h.Metadir); len(ents) != 0 {
			t.Errorf("%q: written: %v", name, ents)
		}
	}
	// A key that was accepted before is not asked about, whatever
	// the index calls its signer now: nothing is shown.
	h := &Handle{Metadir: t.TempDir(), StateCb: func(StateCbData) int { return 1 }}
	r := voidRepo(t, h)
	if rv := r.KeyImport(); rv != 0 {
		t.Fatalf("KeyImport: %v", rv)
	}
	r.Idxmeta.SetString("signature-by", "Void\x1b[8m")
	h.StateCb = func(StateCbData) int { t.Error("asked about a stored key"); return 0 }
	if rv := r.KeyImport(); rv != 0 {
		t.Errorf("a stored key, signer renamed: rv = %v", rv)
	}
	for _, name := range []string{"Void Linux", "Ionuț Șerban <i@example.org>", "Jos\xe9 (Latin-1)", "名前", ""} {
		asked := 0
		h := &Handle{Metadir: t.TempDir(), StateCb: func(StateCbData) int { asked++; return 1 }}
		r := voidRepo(t, h)
		r.Idxmeta.SetString("signature-by", name)
		if rv := r.KeyImport(); rv != 0 || asked != 1 {
			t.Errorf("%q: rv = %v, asked %d times", name, rv, asked)
		}
	}
}
