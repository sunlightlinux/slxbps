package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/pem"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// acceptKey writes a key file as xbps-install does when the question
// is answered yes, under the fingerprint given or the key's own, and
// returns that fingerprint.
func acceptKey(t *testing.T, r, as, by string, bits int) string {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		t.Fatal(err)
	}
	pemKey := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	if as == "" {
		as = xbps.Pubkey2fp(pemKey)
	}
	d := plist.NewDict()
	d.Set("public-key", plist.Data(pemKey))
	d.Set("public-key-size", plist.Uint(uint64(bits)))
	d.SetString("signature-by", by)
	dir := filepath.Join(r, "var/db/xbps/keys")
	os.MkdirAll(dir, 0o755)
	if err := plist.WriteFile(filepath.Join(dir, as+".plist"), d); err != nil {
		t.Fatal(err)
	}
	return as
}

// A signature that XBPS says is not valid because the key of the
// repository was never accepted is said to be that, and no copy in the
// cache; where a key is there, or that is not certain, it is not.
func TestBadSignatureWithoutTheKey(t *testing.T) {
	other := t.TempDir()
	var metas [2][]byte
	var fps [2]string
	for i := range metas {
		fps[i] = acceptKey(t, other, "", "Me", 2048)
		d, err := plist.DictFromFile(filepath.Join(other, "var/db/xbps/keys", fps[i]+".plist"))
		if err != nil {
			t.Fatal(err)
		}
		metas[i] = plist.Externalize(d)
	}
	uris := []string{"https://u:secret@one.example.org/r", "https://two.example.org/r"}
	const key, copies = "was not accepted on this system", "delete-cache"
	for _, c := range []struct {
		name           string
		accepted       []int
		bad            []string
		says, saysNot  string
		oneSaid, twoIs bool
	}{
		{"neither key", nil, []string{"a-1.0_1"}, key, copies, true, false},
		{"the other key", []int{1}, []string{"a-1.0_1"}, key, copies, true, false},
		{"its key", []int{0}, []string{"a-1.0_1"}, copies, key, false, false},
		{"in both, one key", []int{1}, []string{"both-1.0_1"}, copies, key, false, false},
		{"in both, no key", nil, []string{"both-1.0_1", "a-1.0_1"}, key, copies, true, true},
		{"in neither at that version", nil, []string{"a-9.0_1"}, copies, key, false, false},
	} {
		r := root(t)
		h := &xbps.Handle{Rootdir: r}
		if rv := h.Init(); rv != 0 {
			t.Fatal(rv)
		}
		writeRepoMeta(t, filepath.Dir(repodataPath(h, uris[0])), metas[0], "a-1.0_1", "both-1.0_1")
		writeRepoMeta(t, filepath.Dir(repodataPath(h, uris[1])), metas[1], "both-1.0_1")
		for _, i := range c.accepted {
			dir := filepath.Join(r, "var/db/xbps/keys")
			os.MkdirAll(dir, 0o755)
			os.WriteFile(filepath.Join(dir, fps[i]+".plist"), metas[i], 0o644)
		}
		var errb strings.Builder
		e := &env{stdin: strings.NewReader(""), stdout: io.Discard, stderr: &errb, run: func(tool string, args []string, w io.Writer) int {
			if tool != "xbps-install" || slices.Contains(args, "-n") {
				return 0
			}
			for _, p := range c.bad {
				io.WriteString(w, "ERROR: "+p+": the RSA signature is not valid!\n")
			}
			return 1
		}}
		rv := dispatch(e, []string{"-r", r, "-R", uris[0], "-R", uris[1], "--no-history", "-y", "install", "a"})
		got := errb.String()
		if rv != 1 || !strings.Contains(got, c.says) || strings.Contains(got, c.saysNot) || strings.Contains(got, "secret") ||
			strings.Contains(got, "one.example.org") != c.oneSaid || strings.Contains(got, "two.example.org") != c.twoIs ||
			strings.Count(got, "one.example.org") > 1 {
			t.Errorf("%s: status %d\n%s", c.name, rv, got)
		}
	}
}

// list-keys: the accepted keys by fingerprint; one whose file holds
// another key, or nothing that is a key, is said and is a failure.
func TestListKeys(t *testing.T) {
	r := root(t, "a-1.0_1")
	out, _, rv := slx(t, &fake{}, "-r", r, "list-keys")
	if rv != 0 || out != "No key was accepted.\n" {
		t.Fatalf("none: status %d, %q", rv, out)
	}
	if got := compact(jsonOf(t, &fake{}, 0, "-r", r, "list-keys")); got != "[]" {
		t.Fatalf("none: %s", got)
	}
	fp := acceptKey(t, r, "", "Void Linux", 2048)
	out, _, rv = slx(t, &fake{}, "-r", r, "lk")
	want := "FINGERPRINT                                      BITS  STATE  SIGNED BY   REPOSITORIES\n" +
		fp + "  2048  ok     Void Linux  0\n"
	if rv != 0 || out != want {
		t.Fatalf("one: status %d\n%s\n%s", rv, out, want)
	}
	out, _, _ = slx(t, &fake{}, "-r", r, "-v", "list-keys")
	if f := strings.Fields(strings.Split(out, "\n")[1]); len(f) != 7 || len(f[6]) != 64 || !strings.HasSuffix(strings.Split(out, "\n")[0], "SHA256") {
		t.Fatalf("--verbose:\n%s", out)
	}
	// Another key under a name that is not its own (a link to one
	// is read as the tools read it), a file that is no key, and
	// files that are not keys' at all.
	wrong := "00:11:22:33:44:55:66:77:88:99:aa:bb:cc:dd:ee:ff"
	acceptKey(t, r, wrong, "someone", 1024)
	bad := "ff:11:22:33:44:55:66:77:88:99:aa:bb:cc:dd:ee:ff"
	dir := filepath.Join(r, "var/db/xbps/keys")
	os.WriteFile(filepath.Join(dir, bad+".plist"), []byte("not a plist"), 0o644)
	os.WriteFile(filepath.Join(dir, "README"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(dir, "notes.plist"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(dir, "../x.plist"), []byte("x"), 0o644)
	os.Symlink(filepath.Join(dir, fp+".plist"), filepath.Join(dir, "ee:11:22:33:44:55:66:77:88:99:aa:bb:cc:dd:ee:ff.plist"))
	out, _, rv = slx(t, &fake{}, "-r", r, "list-keys")
	link := "ee:11:22:33:44:55:66:77:88:99:aa:bb:cc:dd:ee:ff"
	// The key generated has any fingerprint: lines are found by it.
	row := func(fp string) string {
		for _, l := range strings.Split(out, "\n") {
			if strings.HasPrefix(l, fp+" ") {
				return strings.Join(strings.Fields(l)[1:], " ")
			}
		}
		return ""
	}
	if rv != exitFailure || strings.Count(out, "\n") != 5 || row(fp) != "2048 ok Void Linux 0" ||
		row(wrong) != "1024 mismatch someone 0" || row(link) != "2048 mismatch Void Linux 0" || row(bad) != "- unreadable - 0" {
		t.Fatalf("status %d\n%s", rv, out)
	}
	states := map[string]string{}
	var order []string
	for _, k := range jsonOf(t, &fake{}, exitFailure, "-r", r, "list-keys").([]any) {
		m := k.(map[string]any)
		states[m["fingerprint"].(string)] = m["state"].(string) + ":" + compact(m["bits"]) + ":" + compact(m["repositories"]) + ":" + m["signed_by"].(string)
		order = append(order, m["fingerprint"].(string))
	}
	if len(states) != 4 || states[fp] != "ok:2048:[]:Void Linux" || states[wrong] != "mismatch:1024:[]:someone" ||
		states[link] != "mismatch:2048:[]:Void Linux" || states[bad] != "unreadable:0:[]:" || !sort.StringsAreSorted(order) {
		t.Fatalf("states %q, order %q", states, order)
	}
}

// A key whose signer has a name of any length is one the tools use: it is
// no fault, and the name is cut where it is shown.
func TestListKeysLongSigner(t *testing.T) {
	r := root(t, "a-1.0_1")
	name := strings.Repeat("Long name ", 10000)
	fp := acceptKey(t, r, "", name, 2048)
	out, stderr, rv := slx(t, &fake{}, "-r", r, "list-keys")
	want := fp + "  2048  ok     " + name[:56] + "...  0\n"
	if rv != exitOK || !strings.HasSuffix(out, want) {
		t.Errorf("status %d, %.300q%s\nwant %q", rv, out, stderr, want)
	}
	keys := jsonOf(t, &fake{}, 0, "-r", r, "status").(map[string]any)["keys"].(map[string]any)
	if got := compact(keys); got != `{"accepted":1,"faulty":0}` {
		t.Errorf("status: %s", got)
	}
}

// list-keys: a key of less than 1024 bits is not ok, for nothing is
// verified with it; status says so of a repository signed with it, and
// not that update-repo asks for the key, which it has.
func TestListKeysTooShort(t *testing.T) {
	t.Setenv("GODEBUG", "rsa1024min=0")
	r := root(t, "a-1.0_1")
	fp := acceptKey(t, r, "", "Small", 512)
	out, _, rv := slx(t, &fake{}, "-r", r, "list-keys")
	if rv != exitFailure || !strings.Contains(out, fp+"  512   too-short  Small ") {
		t.Errorf("status %d\n%s", rv, out)
	}
	k := jsonOf(t, &fake{}, exitFailure, "-r", r, "list-keys").([]any)[0].(map[string]any)
	if k["state"] != "too-short" || compact(k["bits"]) != "512" {
		t.Errorf("%v", k)
	}
	if out, _, _ := slx(t, &fake{}, "-r", r, "status"); !strings.Contains(out, "1 of the 1 repository key accepted is not the key its file is named for, too short, or cannot be read") {
		t.Errorf("status:\n%s", out)
	}
	stored, err := os.ReadFile(filepath.Join(r, "var/db/xbps/keys", fp+".plist"))
	if err != nil {
		t.Fatal(err)
	}
	writeRepoMeta(t, filepath.Join(r, "var/db/xbps/https___repo_example_x"), stored, "a-1.0_1")
	out, _, _ = slx(t, &fake{}, "-r", r, "--ignore-conf-repos", "-R", "https://repo.example/x", "status")
	if !strings.Contains(out, "https://repo.example/x: 1 package, signed with a key that is TOO SHORT") {
		t.Errorf("status of the repository:\n%s", out)
	}
	if got := compact(jsonOf(t, &fake{}, 0, "-r", r, "--ignore-conf-repos", "-R", "https://repo.example/x", "status")); !strings.Contains(got, `"key_accepted":false,"key_state":"too-short"`) {
		t.Errorf("status --json of the repository: %s", got)
	}
	// Of a key that was not accepted there is no state.
	if err := os.Remove(filepath.Join(r, "var/db/xbps/keys", fp+".plist")); err != nil {
		t.Fatal(err)
	}
	if got := compact(jsonOf(t, &fake{}, 0, "-r", r, "--ignore-conf-repos", "-R", "https://repo.example/x", "status")); !strings.Contains(got, `"key_accepted":false,"packages"`) {
		t.Errorf("status --json without the key: %s", got)
	}
}

// remove-key: by fingerprint, asked first; what is not one is not
// looked for among the files.
func TestRemoveKey(t *testing.T) {
	r := root(t, "a-1.0_1")
	fp := acceptKey(t, r, "", "Void Linux", 1024)
	file := filepath.Join(r, "var/db/xbps/keys", fp+".plist")
	for _, c := range []struct {
		args  []string
		stdin string
		rv    int
		msg   string
		gone  bool
	}{
		{[]string{"remove-key", "../../../etc/passwd"}, "", exitUsage, "is not a fingerprint", false},
		{[]string{"remove-key", strings.TrimSuffix(fp, fp[len(fp)-3:])}, "", exitUsage, "is not a fingerprint", false},
		{[]string{"remove-key", "00:11:22:33:44:55:66:77:88:99:aa:bb:cc:dd:ee:ff"}, "", 2, "no accepted key 00:11", false},
		{[]string{"-n", "remove-key", fp}, "", 0, "would be removed", false},
		{[]string{"-n", "-y", "remove-key", fp}, "y\n", 0, "would be removed", false},
		{[]string{"remove-key", fp}, "n\n", 0, "Nothing was changed.", false},
		{[]string{"remove-key", fp}, "", 0, "Nothing was changed.", false},
		{[]string{"rk", strings.ToUpper(fp)}, "y\n", 0, "Removed the key " + fp, true},
	} {
		var o, eb strings.Builder
		rv := dispatch(&env{stdin: strings.NewReader(c.stdin), stdout: &o, stderr: &eb, run: (&fake{}).run}, append([]string{"-r", r}, c.args...))
		_, err := os.Stat(file)
		if rv != c.rv || !strings.Contains(o.String()+eb.String(), c.msg) || (err != nil) != c.gone {
			t.Errorf("%q: status %d, gone %v\n%s%s", c.args, rv, err != nil, o.String(), eb.String())
		}
	}
	if _, _, rv := slx(t, &fake{}, "-r", r, "-y", "remove-key", fp); rv != 2 {
		t.Errorf("again: status %d", rv)
	}
	// A directory of that name is no key and is not removed.
	os.Mkdir(file, 0o755)
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "-y", "remove-key", fp); rv != exitFailure || !strings.Contains(stderr, "is a directory, not a key") {
		t.Errorf("a directory: status %d, %q", rv, stderr)
	}
	if _, err := os.Stat(file); err != nil {
		t.Errorf("the directory is gone")
	}
}

// status counts the accepted keys, and says when one is faulty.
func TestStatusKeys(t *testing.T) {
	r := root(t, "a-1.0_1")
	acceptKey(t, r, "", "Void Linux", 1024)
	out, _, _ := slx(t, &fake{}, "-r", r, "status")
	if got := compact(jsonOf(t, &fake{}, 0, "-r", r, "status")); !strings.Contains(got, `"keys":{"accepted":1,"faulty":0}`) || strings.Contains(out, "Keys:") {
		t.Fatalf("one good key:\n%s\n%s", got, out)
	}
	acceptKey(t, r, "00:11:22:33:44:55:66:77:88:99:aa:bb:cc:dd:ee:ff", "someone", 1024)
	out, _, rv := slx(t, &fake{}, "-r", r, "status")
	if rv != 0 || !strings.Contains(out, "Keys:          1 of the 2 repository keys accepted is not the key its file is named for, too short, or cannot be read (\"slxbps list-keys\")\n") {
		t.Fatalf("status %d\n%s", rv, out)
	}
	if got := compact(jsonOf(t, &fake{}, 0, "-r", r, "status")); !strings.Contains(got, `"keys":{"accepted":2,"faulty":1}`) {
		t.Fatalf("a faulty key:\n%s", got)
	}
}

// Who a key says it is was written by whoever made the repository: it
// moves no cursor and makes no line of the table.
func TestListKeysSignerPrinted(t *testing.T) {
	r := root(t)
	acceptKey(t, r, "", "Void\x1b[2K\rFake\n3d:b9\t4096  ok\u009b1m é", 1024)
	out, _, rv := slx(t, &fake{}, "-r", r, "list-keys")
	if rv != 0 || strings.ContainsAny(out, "\x1b\r\u009b") || strings.Count(out, "\n") != 2 || !strings.Contains(out, "Void?[2K?Fake?3d:b9 4096  ok?1m é") {
		t.Errorf("status %d, %q", rv, out)
	}
	// Nor is it long enough to make a row that looks like another key's
	// where a terminal breaks the line; --json has it whole.
	name := "Void" + strings.Repeat(" ", 100) + "3d:b9:c0:50:41:a7:68:4c:2e:2c:a9:a2:5a:04:b7:3f  4096  ok  Void"
	r = root(t)
	acceptKey(t, r, "", name, 1024)
	if out, _, _ := slx(t, &fake{}, "-r", r, "list-keys"); strings.Contains(out, "3d:b9:c0") || !strings.Contains(out, "  Void...  ") {
		t.Errorf("a long name: %q", out)
	}
	if k := jsonOf(t, &fake{}, 0, "-r", r, "list-keys").([]any)[0].(map[string]any); k["signed_by"] != name {
		t.Errorf("--json: %q", k["signed_by"])
	}
}
