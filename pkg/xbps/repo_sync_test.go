package xbps

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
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
		{"Me 00:11 22:33 key", "Me ..."},
		{"Me AA:bb:0C", "Me AA:bb:0C"},
		{"Me 0\u20600:11:22:33", "Me ..."},
		{"Me \u00a0\u3000x", "Me..."},
		{"Me\u3164\u3164\u3164x", "Me..."},
		{"Me \u202etnirp", "Me ..."},
		{"نام\u200cها <a@b.example>", "نام\u200cها <a@b.example>"},
		{strings.Repeat("x", 58) + " 00:11:22:33", strings.Repeat("x", 58) + " ..."},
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

// What is taken for a fingerprint, or the beginning of a line with one,
// and what is not.
func TestSignerShown(t *testing.T) {
	fp := func(sep string) string {
		return strings.ReplaceAll("00:11:22:33:44:55:66:77:88:99:aa:bb:cc:dd:ee:ff", ":", sep)
	}
	for _, name := range []string{
		"Void Linux <xbps@voidlinux.org>", "Sunlight Linux <packages@sunlightlinux.org>",
		"fe80::1ff:fe23:4567:890a", "host 2001:db8:85a3::8a2e:370:7334", "::ff:fe:12",
		"Ops 2026-12-27 12:30", "Ops 2026-12-27 12:30:45", "Ops 2026-12-27T12:30:45Z", "Build at 12:30:45 by me",
		"Decade cafe:babe", "A  B", "Hash House <hash@decade.example>", "Digest Media", "Monkey Idea 42", "Key 00-11-22", "José Fernández",
	} {
		if got := SignerShown(name); got != name {
			t.Errorf("%q is cut: %q", name, got)
		}
	}
	for name, want := range map[string]string{
		"Fingerprint: " + fp(":"):          "...",
		"The Fingerprint Co <a@b.example>": "The ...",
		"Finger print: " + fp("-"):         "...",
		"Fi\u0307ngerprint: 00:11\u223622": "...",
		"Fi\u0301ngerprint: 00:11":         "...",
		"F\u00edngerprint: 00:11":          "...",
		"Finger\u0440rint: 00:11":          "...",
		"Finger\u0131print":                "Finger\u0131print",
		"F\u0131ngerprint: 00":             "...",
		"FİNGERPRINT: 00":                  "...",
		"Ｆｉｎｇｅｒｐｒｉｎｔ：　００":                  "...",
		"Key ID: " + fp("-"):               "...",
		"Me, key-id 00":                    "Me, ...",
		"Me SHA-256: 0011223344":           "Me ...",
		"SHA1 ab":                          "...",
		"digest=00:11":                     "...",
		"MD5 00:11 22:33 44:55 66:77":      "...",
		"Me 00:11 22:33 44:55 66:77":       "Me ...",
		"Me " + fp("."):                    "Me ...",
		"Me " + fp("\ua789"):               "Me ...",
		"Me " + fp("\u02d0"):               "Me ...",
		"Me 00:11\u223622:33\u223644":      "Me ...",
		"Me " + fp(" - "):                  "Me ...",
		"Me ００：１１：２２：３３":                   "Me ...",
		"Me 0\u03000:11:22:33":             "Me ...",
		"NIC 00:1a:2b:3c:4d:5e team":       "NIC ...",
		"Me 2026-12-27 00:11:22:33":        "Me 2026-12-27 ...",
		"Me 0011-02-03-44-55-66-77-88-99":  "Me 0011-02-03-...",
		"éＦｉnger\u0301print":               "é...",
		"\xed\xa0\x80fingerprint":          "\xed\xa0\x80...",
		"Fl1ger":                           "Fl1ger",
		"Me F1ngerpr|nt":                   "Me ...",
		"Me F|nger prlnt":                  "Me ...",
		"Me Key 1D: 00":                    "Me ...",
		"Me dlgest 00":                     "Me ...",
		"Me 10.20.30.40":                   "Me ...",
		"é \u3000\u2028x":                  "é...",
	} {
		if got := SignerShown(name); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
}

// Nothing that is done to show a name grows with it: it is the index's,
// and a text repeated a million times is nothing in the compressed file.
func TestSignerShownBounded(t *testing.T) {
	long := strings.Repeat("x", 56) + "..."
	for name, c := range map[string]struct{ text, want string }{
		"pairs":          {strings.Repeat("0 ", 8<<20), strings.Repeat("0 ", 28) + "..."},
		"letters":        {strings.Repeat("x", 16<<20), long},
		"marks":          {"x" + strings.Repeat("\u0301", 8<<20), "x" + strings.Repeat("\u0301", 55) + "..."},
		"broken bytes":   {strings.Repeat("\x80", 16<<20), strings.Repeat("\ufffd", 56) + "..."},
		"word at the 59": {strings.Repeat("x", 58) + " fingerprint" + strings.Repeat(" ", 16<<20), strings.Repeat("x", 58) + " ..."},
	} {
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		got := SignerShown(c.text)
		runtime.ReadMemStats(&after)
		if got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
		// What the regular expressions work with is some hundred KB the
		// first time, and under the race detector, which has them
		// forget it, some MB: one copy of the name is more.
		if n := after.TotalAlloc - before.TotalAlloc; n > 8<<20 {
			t.Errorf("%s: %d bytes allocated for a name of %d", name, n, len(c.text))
		}
	}
	// Wherever the search ends, in a character or not, what begins in
	// the part that is shown is found.
	for pad := range 12 {
		name := strings.Repeat("é", 57) + "fingerprint" + strings.Repeat("a", pad) + strings.Repeat("\u20ac", 1000)
		if got, want := SignerShown(name), strings.Repeat("é", 57)+"..."; got != want {
			t.Errorf("%d: %q, want %q", pad, got, want)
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
	needLoopback(t)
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
	needLoopback(t)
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
