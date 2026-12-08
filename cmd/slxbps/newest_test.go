package main

import (
	"archive/tar"
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sunlightlinux/slxbps/internal/reponews"
	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// writeRepo makes dir a local repository with these packages in its
// index, unsigned, as xbps-rindex lays one out.
func writeRepo(t *testing.T, dir string, pkgvers ...string) {
	t.Helper()
	writeRepoMeta(t, dir, []byte("DEADBEEF"), pkgvers...)
}

// fixtureStage are the packages writeRepo puts in the stage.
var fixtureStage []string

// fixtureSums are the filename-sha256 writeRepoSums gives packages.
var fixtureSums map[string]string

// writeRepoSums is writeRepo of these packages, pkgver to the SHA-256
// the index has for their file.
func writeRepoSums(t *testing.T, dir string, sums map[string]string) {
	t.Helper()
	var pkgvers []string
	for p := range sums {
		pkgvers = append(pkgvers, p)
	}
	fixtureSums = sums
	defer func() { fixtureSums = nil }()
	writeRepo(t, dir, pkgvers...)
}

// writeRepoMeta is writeRepo with the index-meta.plist given: what
// says whether the repository is signed.
func writeRepoMeta(t *testing.T, dir string, meta []byte, pkgvers ...string) {
	t.Helper()
	h := &xbps.Handle{Rootdir: t.TempDir()}
	if rv := h.Init(); rv != 0 {
		t.Fatal(rv)
	}
	index := plist.NewDict()
	for _, p := range pkgvers {
		d := plist.NewDict()
		d.SetString("pkgver", p)
		d.SetString("architecture", "noarch")
		d.SetString("short_desc", "a package")
		if sum := fixtureSums[p]; sum != "" {
			d.SetString("filename-sha256", sum)
		}
		index.Set(p[:strings.LastIndexByte(p, '-')], d)
	}
	stage := plist.NewDict()
	for _, p := range fixtureStage {
		d := plist.NewDict()
		d.SetString("pkgver", p)
		d.SetString("architecture", "noarch")
		stage.Set(p[:strings.LastIndexByte(p, '-')], d)
	}
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for _, m := range []struct {
		name string
		data []byte
	}{{"index.plist", plist.Externalize(index)}, {"index-meta.plist", meta}, {"stage.plist", plist.Externalize(stage)}} {
		w.WriteHeader(&tar.Header{Name: m.name, Mode: 0o644, Size: int64(len(m.data))})
		w.Write(m.data)
	}
	w.Close()
	os.MkdirAll(dir, 0o755)
	path := filepath.Join(dir, h.Arch()+"-repodata")
	// Written anew, as a fetch does: its time is not the old one's.
	old, _ := os.Stat(path)
	if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	if old != nil {
		os.Chtimes(path, time.Time{}, old.ModTime().Add(time.Second))
	}
}

// list-newest: what the repositories did not have before, by the
// times it was noticed.
func TestListNewest(t *testing.T) {
	r := root(t, "a-1.0_1")
	repo := filepath.Join(t.TempDir(), "repo")
	writeRepo(t, repo, "a-1.0_1", "b-1.0_1")
	run := func(args ...string) (string, string, int) {
		return slx(t, &fake{}, append([]string{"-r", r, "-R", repo}, args...)...)
	}
	// Seen first: nothing new, and it is where the list starts.
	out, stderr, rv := run("list-newest")
	if rv != 0 || !strings.HasPrefix(out, "Nothing new was noticed in the repositories yet") {
		t.Fatalf("first: status %d, %q, %q", rv, out, stderr)
	}
	if got := compact(jsonOf(t, &fake{}, 0, "-r", r, "-R", repo, "list-newest")); got != "[]" {
		t.Fatalf("first: %s", got)
	}
	// A new version and a new package; a dry run shows and does not
	// write down, so the next shows the same.
	writeRepo(t, repo, "a-1.1_1", "b-1.0_1", "c-0.1_1")
	for _, how := range []string{"-n", ""} {
		args := []string{"list-newest"}
		if how != "" {
			args = append([]string{how}, args...)
		}
		out, _, rv = run(args...)
		lines := strings.Split(out, "\n")
		if rv != 0 || len(lines) != 6 || strings.Join(strings.Fields(lines[0]), " ") != "PACKAGE VERSION WAS NOTICED REPOSITORY" ||
			!strings.HasPrefix(lines[1], "a        1.1_1    1.0_1  20") || !strings.HasSuffix(lines[1], "  "+repo) ||
			!strings.HasPrefix(lines[2], "c        0.1_1    -      20") || lines[4] != "2 packages: 1 new, 1 with a new version" {
			t.Fatalf("%q: status %d\n%s", how, rv, out)
		}
		news, _ := reponews.News(r)
		if (how == "-n") != (news == nil) {
			t.Fatalf("%q: %d written down", how, len(news))
		}
	}
	out, _, _ = run("list-newest", "--new")
	if !strings.Contains(out, "\nc        0.1_1") || strings.Contains(out, "\na ") || !strings.Contains(out, "1 package: 1 new, 0 with a new version") {
		t.Fatalf("--new:\n%s", out)
	}
	// Another time: the last one alone, or with --last the two, the
	// latest first.
	news, _ := reponews.News(r)
	for i := range news {
		news[i].Time = news[i].Time.Add(-time.Hour)
	}
	rewriteNews(t, r, news)
	writeRepo(t, repo, "a-1.1_1", "b-2.0_1", "c-0.1_1")
	out, _, _ = run("list-newest")
	if !strings.Contains(out, "\nb        2.0_1    1.0_1") || strings.Contains(out, "\na ") || !strings.Contains(out, "1 package: 0 new, 1 with a new version") {
		t.Fatalf("the last time:\n%s", out)
	}
	if out, _, _ = run("list-newest", "--new"); out != "No new package among what was noticed; without --new, the new versions.\n" {
		t.Fatalf("--new, none: %q", out)
	}
	out, _, _ = run("ln", "-l", "2")
	if b, a := strings.Index(out, "\nb "), strings.Index(out, "\na "); b < 0 || a < b || !strings.Contains(out, "3 packages: 1 new, 2 with a new version") {
		t.Fatalf("--last 2:\n%s", out)
	}
	got := compact(jsonOf(t, &fake{}, 0, "-r", r, "-R", repo, "list-newest", "--last", "9"))
	if strings.Count(got, `"name"`) != 3 || !strings.Contains(got, `"name":"c","noticed":"20`) || !strings.Contains(got, `"pkgver":"c-0.1_1","repository":"`+repo+`","version":"0.1_1","was":""`) ||
		!strings.Contains(got, `"version":"2.0_1","was":"1.0_1"`) {
		t.Fatalf("json: %s", got)
	}
	if _, stderr, rv := run("--memory-sync", "list-newest"); rv != exitUsage || !strings.Contains(stderr, "not with --memory-sync") {
		t.Errorf("--memory-sync: status %d, %q", rv, stderr)
	}
	// News that cannot be read: said, with the way out.
	saved, _ := os.ReadFile(filepath.Join(r, reponews.NewsPath))
	os.WriteFile(filepath.Join(r, reponews.NewsPath), []byte("damaged\n"), 0o644)
	if _, stderr, rv := run("list-newest"); rv != exitFailure || !strings.Contains(stderr, "line 1") || !strings.Contains(stderr, "repo-news starts the list anew.") {
		t.Errorf("damaged: status %d, %q", rv, stderr)
	}
	os.WriteFile(filepath.Join(r, reponews.NewsPath), saved, 0o644)
	for _, bad := range []string{"0", "x", "-1"} {
		if _, stderr, rv := run("list-newest", "--last="+bad); rv != exitUsage || !strings.Contains(stderr, "not a number of times") {
			t.Errorf("--last %s: status %d, %q", bad, rv, stderr)
		}
	}
}

func rewriteNews(t *testing.T, r string, news []reponews.Change) {
	t.Helper()
	var b bytes.Buffer
	for _, c := range news {
		b.WriteString(`{"time":"` + c.Time.UTC().Format(time.RFC3339) + `","repository":"` + c.Repository + `","name":"` + c.Name + `","pkgver":"` + c.Pkgver + `","old":"` + c.Old + `"}` + "\n")
	}
	if err := os.WriteFile(filepath.Join(r, reponews.NewsPath), b.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// What came new is written down after a command that fetched the
// indexes, and not after one that did not.
func TestNewsAfterSync(t *testing.T) {
	r := root(t, "a-1.0_1")
	repo := filepath.Join(t.TempDir(), "repo")
	writeRepo(t, repo, "a-1.0_1")
	slx(t, &fake{}, "-r", r, "-R", repo, "update-repo")
	for i, c := range []struct {
		line  string
		notes bool
	}{
		{"-y upgrade --no-sync", false},
		{"-y install foo", false},
		{"-n upgrade", false},
		{"--memory-sync -y upgrade", false},
		{"list-upgrades", false},
		{"-y upgrade", true},
		{"-y install -S foo", true},
		{"list-upgrades --sync", true},
		{"update-repo", true},
	} {
		before, _ := reponews.News(r)
		writeRepo(t, repo, "a-1.0_1", "n"+string(rune('a'+i))+"-1_1")
		slx(t, &fake{}, append([]string{"--no-history", "-r", r, "-R", repo}, strings.Fields(c.line)...)...)
		after, _ := reponews.News(r)
		if (len(after) > len(before)) != c.notes {
			t.Errorf("%s: %d written down before, %d after", c.line, len(before), len(after))
		}
	}
}

// status and a signed local repository: XBPS asks no signature of a
// local one, so a key that was not accepted is not in the way.
func TestStatusLocalSigned(t *testing.T) {
	r := root(t, "a-1.0_1")
	repo := filepath.Join(t.TempDir(), "repo")
	writeRepo(t, repo, "a-1.0_1")
	// The same index, with the metadata of a signed one.
	meta := plist.NewDict()
	meta.Set("public-key", plist.Data("-----BEGIN PUBLIC KEY-----\nAAAA\n-----END PUBLIC KEY-----\n"))
	meta.SetString("signature-by", "Someone")
	writeRepoMeta(t, repo, plist.Externalize(meta), "a-1.0_1")
	out, _, rv := slx(t, &fake{}, "-r", r, "-R", repo, "status")
	if rv != 0 || !strings.Contains(out, repo+": 1 package, signed\n") || strings.Contains(out, "NOT ACCEPTED") {
		t.Fatalf("status %d\n%s", rv, out)
	}
}

// An index that cannot be read: list-newest says so once, in its own
// words, the library's line is not shown, and nothing is said after
// a command that fetched (the tool that fetched has said it).
func TestListNewestBrokenIndex(t *testing.T) {
	r := root(t, "a-1.0_1")
	repo := filepath.Join(t.TempDir(), "repo")
	writeRepo(t, repo, "a-1.0_1")
	if _, _, rv := slx(t, &fake{}, "-r", r, "-R", repo, "list-newest"); rv != 0 {
		t.Fatalf("first: status %d", rv)
	}
	h := &xbps.Handle{Rootdir: r}
	h.Init()
	os.WriteFile(filepath.Join(repo, h.Arch()+"-repodata"), []byte("not an archive, and longer than it was before"), 0o644)
	var seen bytes.Buffer
	defer func(w io.Writer) { xbps.Stderr = w }(xbps.Stderr)
	xbps.Stderr = &seen
	_, stderr, rv := slx(t, &fake{}, "-r", r, "-R", repo, "list-newest")
	if rv != 0 || strings.Count(stderr, "list-newest: ") != 1 || !strings.Contains(stderr, repo+": ") || seen.Len() != 0 {
		t.Errorf("list-newest: status %d, %q, library said %q", rv, stderr, seen.String())
	}
	seen.Reset()
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "-R", repo, "update-repo"); rv != 0 || stderr != "" || seen.Len() != 0 {
		t.Errorf("update-repo: status %d, %q, library said %q", rv, stderr, seen.String())
	}
}

// The index of another architecture is another index: looking at it
// does not make news of the difference between the two.
func TestListNewestArch(t *testing.T) {
	r := root(t, "a-1.0_1")
	repo := filepath.Join(t.TempDir(), "repo")
	writeRepo(t, repo, "a-1.0_1", "native-1_1")
	run := func() string {
		out, stderr, rv := slx(t, &fake{}, "-r", r, "-R", repo, "list-newest")
		if rv != 0 || stderr != "" {
			t.Fatalf("status %d, %q", rv, stderr)
		}
		return out
	}
	run()
	other := "aarch64"
	if h := (&xbps.Handle{Rootdir: r}); h.Init() == 0 && h.Arch() == other {
		other = "x86_64"
	}
	t.Setenv("XBPS_TARGET_ARCH", other)
	writeRepo(t, repo, "a-1.1_1", "foreign-1_1")
	if _, err := os.Stat(filepath.Join(repo, other+"-repodata")); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if out := run(); !strings.HasPrefix(out, "Nothing new was noticed") {
			t.Fatalf("the other architecture, look %d:\n%s", i, out)
		}
	}
	os.Unsetenv("XBPS_TARGET_ARCH")
	if out := run(); !strings.HasPrefix(out, "Nothing new was noticed") {
		t.Fatalf("back:\n%s", out)
	}
}

// index: what is run, in which order, for what the directory has;
// nothing in a dry run or when the index is up to date. The rules
// are those of xbps-rindex.
func TestIndex(t *testing.T) {
	t.Setenv("XBPS_ARCH", "x86_64")
	r := root(t, "a-1.0_1")
	dir := filepath.Join(t.TempDir(), "repo")
	writeRepo(t, dir, "a-1.0_1", "gone-1_1", "kept-2_1")
	pkg := func(d string, pkgvers ...string) {
		for _, p := range pkgvers {
			binpkg(t, filepath.Join(d, p+".noarch.xbps"), p, "noarch")
		}
	}
	// a has an older file, the one indexed and two newer ones; gone
	// has none; kept has its own; new is not in the index; and there
	// are files that are no packages, or not of this architecture, or
	// not named as what they hold.
	pkg(dir, "a-0.9_1", "a-1.0_1", "a-1.2_1", "a-1.10_1", "kept-2_1", "new-1_1")
	os.WriteFile(filepath.Join(dir, "kept-2_1.noarch.xbps.sig2"), nil, 0o644)
	os.WriteFile(filepath.Join(dir, "junk-1_1.noarch.xbps"), []byte("junk"), 0o644)
	os.WriteFile(filepath.Join(dir, "README"), nil, 0o644)
	binpkg(t, filepath.Join(dir, "arm-1_1.noarch.xbps"), "arm-1_1", "aarch64")
	binpkg(t, filepath.Join(dir, "other-1_1.aarch64.xbps"), "other-1_1", "aarch64")
	binpkg(t, filepath.Join(dir, "wrong-1_1.noarch.xbps"), "right-2_1", "noarch")
	add := dir + "/a-1.10_1.noarch.xbps " + dir + "/new-1_1.noarch.xbps"
	want := "to add:    a-1.10_1.noarch.xbps\nto add:    new-1_1.noarch.xbps\ngone:      gone-1_1\n"
	// Obsolete is what xbps-rindex -r would remove: by its name, every
	// file of the architecture the index would not name, those it
	// refused among them.
	obsolete := "obsolete:  a-0.9_1.noarch.xbps\nobsolete:  a-1.0_1.noarch.xbps\nobsolete:  a-1.2_1.noarch.xbps\n" +
		"obsolete:  arm-1_1.noarch.xbps\nobsolete:  junk-1_1.noarch.xbps\nobsolete:  wrong-1_1.noarch.xbps\n"
	faults := []string{"arm-1_1.noarch.xbps is not a package of this architecture", "junk-1_1.noarch.xbps is not a package",
		"wrong-1_1.noarch.xbps holds right-2_1 (noarch): xbps-rindex looks for"}

	f := &fake{}
	out, stderr, rv := slx(t, f, "-r", r, "-n", "index", "--remove-obsolete", dir)
	if rv != 0 || len(f.calls) != 0 || out != want+obsolete+"Nothing was changed: this was a dry run.\n" {
		t.Fatalf("dry: status %d, ran %q\n%s", rv, f.calls, out)
	}
	for _, fault := range faults {
		if !strings.Contains(stderr, fault) {
			t.Errorf("dry: no %q in %q", fault, stderr)
		}
	}
	// The tools here do nothing, so the directory is as it was after
	// them: said, with status 1, and nothing counted as done.
	f = &fake{}
	out, stderr, rv = slx(t, f, "-r", r, "index", dir)
	calls := []string{"xbps-rindex -c " + dir, "xbps-rindex -a -- " + add}
	if rv != exitFailure || !reflect.DeepEqual(f.calls, calls) || out != want+dir+": 2 packages in the index of x86_64\n" ||
		!strings.Contains(stderr, "xbps-rindex left 2 files to add and 1 package to drop") {
		t.Fatalf("status %d, ran %q\n%s%s", rv, f.calls, out, stderr)
	}
	// Nothing is removed from a directory whose index did not become
	// what it was to be; and signing is of what the index names.
	key := filepath.Join(t.TempDir(), "key.pem")
	rsaKey, _ := rsa.GenerateKey(rand.Reader, 1024)
	os.WriteFile(key, pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(rsaKey)}), 0o600)
	f = &fake{}
	_, stderr, _ = slx(t, f, "-r", r, "-y", "index", "--remove-obsolete", "--sign-key", key, "--signed-by", "Me <m@e>", dir)
	// (kept has a signature that is none of this key: made again.)
	if len(f.calls) != 5 || f.calls[2] != "xbps-rindex --privkey "+key+" --signedby Me <m@e> -s "+dir ||
		f.calls[3] != "xbps-rindex --privkey "+key+" --signedby Me <m@e> -S -- "+dir+"/a-1.0_1.noarch.xbps" ||
		f.calls[4] != "xbps-rindex --privkey "+key+" --signedby Me <m@e> -f -S -- "+dir+"/kept-2_1.noarch.xbps" ||
		!strings.Contains(stderr, "nothing is removed") {
		t.Fatalf("not as it was to be: ran %q, %q", f.calls, stderr)
	}
	// A failing step ends it with its status.
	f = &fake{answers: map[string]struct {
		out string
		rv  int
	}{calls[0]: {rv: 7}}}
	if _, _, rv := slx(t, f, "-r", r, "index", dir); rv != 7 || len(f.calls) != 1 {
		t.Fatalf("failing: status %d, ran %q", rv, f.calls)
	}

	// Up to date: nothing is run. Obsolete files go after a yes only.
	up := filepath.Join(t.TempDir(), "up")
	writeRepo(t, up, "a-1.0_1")
	pkg(up, "a-1.0_1", "a-0.5_1")
	f = &fake{}
	if out, _, rv := slx(t, f, "-r", r, "index", up); rv != 0 || len(f.calls) != 0 || out != up+": 1 package in the index of x86_64\n" {
		t.Fatalf("up to date: status %d, ran %q\n%s", rv, f.calls, out)
	}
	f = &fake{}
	if out, _, _ := slx(t, f, "-r", r, "index", "--remove-obsolete", up); len(f.calls) != 0 || !strings.Contains(out, "obsolete:  a-0.5_1.noarch.xbps\nRemove 1 package file the index does not name? [y/N]") {
		t.Fatalf("no answer: ran %q\n%s", f.calls, out)
	}
	f = &fake{}
	if slx(t, f, "-r", r, "-y", "index", "--remove-obsolete", up); !reflect.DeepEqual(f.calls, []string{"xbps-rindex -r " + up}) {
		t.Fatalf("yes: ran %q", f.calls)
	}

	// Versions are compared as versions, 1.10 after 1.9; when the
	// file the index names is gone, the newest that is left is the
	// one to name, an older one too; and a version that reverts a
	// later one is the newer of the two, in the index or in a file.
	odd := filepath.Join(t.TempDir(), "odd")
	writeRepo(t, odd, "v-1.9_1", "back-2_1", "rev-2.0_1", "fixed-1.0_2")
	pkg(odd, "v-1.9_1", "v-1.10_1", "back-1_1", "back-0.5_1", "rev-2.0_1", "fixed-1.0_2", "fixed-2.0_1")
	binpkgWith(t, filepath.Join(odd, "rev-1.0_2.noarch.xbps"), "rev-1.0_2", "noarch", "<key>reverts</key><array><string>2.0_1</string></array>")
	out, _, rv = slx(t, &fake{}, "-r", r, "-n", "index", "--remove-obsolete", odd)
	if rv != 0 || out != "to add:    back-1_1.noarch.xbps\nto add:    fixed-2.0_1.noarch.xbps\nto add:    rev-1.0_2.noarch.xbps\nto add:    v-1.10_1.noarch.xbps\ngone:      back-2_1\n"+
		"obsolete:  back-0.5_1.noarch.xbps\nobsolete:  fixed-1.0_2.noarch.xbps\nobsolete:  rev-2.0_1.noarch.xbps\nobsolete:  v-1.9_1.noarch.xbps\nNothing was changed: this was a dry run.\n" {
		t.Errorf("versions: status %d\n%s", rv, out)
	}

	// A package in the stage is known as one in the index is: its
	// file is not to add, the older one the index names is not
	// obsolete, and it is said to wait there.
	staged := filepath.Join(t.TempDir(), "staged")
	fixtureStage = []string{"lib-2.0_1"}
	writeRepo(t, staged, "lib-1.0_1")
	fixtureStage = nil
	pkg(staged, "lib-1.0_1", "lib-2.0_1", "lib-0.5_1")
	f = &fake{}
	out, stderr, rv = slx(t, f, "-r", r, "-n", "index", "--remove-obsolete", staged)
	if rv != 0 || out != "obsolete:  lib-0.5_1.noarch.xbps\nNothing was changed: this was a dry run.\n" {
		t.Errorf("staged, dry: status %d\n%s%s", rv, out, stderr)
	}
	if out, _, rv := slx(t, f, "-r", r, "index", staged); rv != 0 || len(f.calls) != 0 ||
		!strings.HasPrefix(out, staged+": 1 package in the index of x86_64\n1 package in the stage, not in the index yet: ") {
		t.Errorf("staged: status %d, ran %q\n%s", rv, f.calls, out)
	}

	// Usage, and what is not there; a key that is none is said before
	// anything is run.
	for _, args := range [][]string{{"--sign-key", key, dir}, {"--signed-by", "x", dir}} {
		if _, _, rv := slx(t, &fake{}, append([]string{"-r", r, "index"}, args...)...); rv != exitUsage {
			t.Errorf("%q: status %d", args, rv)
		}
	}
	notKey := filepath.Join(t.TempDir(), "not.pem")
	os.WriteFile(notKey, []byte("-----BEGIN PUBLIC KEY-----\nAAAA\n-----END PUBLIC KEY-----\n"), 0o600)
	for bad, why := range map[string]string{key + ".no": "cannot be read", filepath.Join(dir, "README"): "is not a key in PEM", notKey: "is not a private RSA key"} {
		f = &fake{}
		if _, stderr, rv := slx(t, f, "-r", r, "index", "--sign-key", bad, "--signed-by", "x", dir); rv != exitFailure || len(f.calls) != 0 || !strings.Contains(stderr, why) {
			t.Errorf("key %s: status %d, ran %q, %q", bad, rv, f.calls, stderr)
		}
	}
	if _, _, rv := slx(t, &fake{}, "-r", r, "index", dir+".no"); rv != exitFailure {
		t.Errorf("no directory: status %d", rv)
	}
}

// check --cache without signatures: a file is the one an index names
// by its SHA-256, or nothing vouches for it; that is no failure. A
// file with a signature that no key made of it fails.
func TestCheckCache(t *testing.T) {
	r := root(t, "a-1.0_1")
	cache := filepath.Join(r, "var/cache/xbps")
	os.MkdirAll(cache, 0o755)
	os.WriteFile(filepath.Join(cache, "a-1.0_1.noarch.xbps"), []byte("the package"), 0o644)
	os.WriteFile(filepath.Join(cache, "a-0.9_1.noarch.xbps"), []byte("an older one"), 0o644)
	os.WriteFile(filepath.Join(cache, "b-1_1.noarch.xbps"), []byte("another build"), 0o644)
	os.WriteFile(filepath.Join(cache, "notes.txt"), nil, 0o644)
	os.Symlink("a-1.0_1.noarch.xbps", filepath.Join(cache, "l-1_1.noarch.xbps"))
	// The same bytes under another version are not that version.
	os.WriteFile(filepath.Join(cache, "a-0.8_1.noarch.xbps"), []byte("the package"), 0o644)
	repo := filepath.Join(t.TempDir(), "repo")
	sum := sha256.Sum256([]byte("the package"))
	writeRepoSums(t, repo, map[string]string{"a-1.0_1": hex.EncodeToString(sum[:]), "b-1_1": strings.Repeat("0", 64)})
	args := []string{"-r", r, "-R", repo, "check", "--cache"}
	out, _, rv := slx(t, &fake{}, args...)
	want := "FILE                 STATE    VOUCHED FOR BY\n" +
		"a-0.8_1.noarch.xbps  unknown  -\n" +
		"a-0.9_1.noarch.xbps  unknown  -\n" +
		"b-1_1.noarch.xbps    unknown  -\n" +
		"\n4 package files in " + cache + ": 0 verified by signature, 1 as an index names them, 3 that nothing vouches for, 0 failed\n"
	if rv != 0 || out != want {
		t.Fatalf("status %d\n%s\n%s", rv, out, want)
	}
	if out, _, _ := slx(t, &fake{}, append([]string{"-v"}, args...)...); !strings.Contains(out, "a-1.0_1.noarch.xbps  matches  "+repo+"\n") {
		t.Errorf("verbose:\n%s", out)
	}
	// A signature that does not stand is not made up for by an index
	// that names those bytes: XBPS would refuse the file.
	os.WriteFile(filepath.Join(cache, "a-1.0_1.noarch.xbps.sig2"), []byte("no signature"), 0o644)
	if out, _, rv := slx(t, &fake{}, args...); rv != exitFailure || !strings.Contains(out, "a-1.0_1.noarch.xbps  failed   -\n") || !strings.Contains(out, "0 as an index names them") {
		t.Errorf("a signature and an index: status %d\n%s", rv, out)
	}
	os.Remove(filepath.Join(cache, "a-1.0_1.noarch.xbps.sig2"))
	os.WriteFile(filepath.Join(cache, "b-1_1.noarch.xbps.sig2"), []byte("no signature"), 0o644)
	out, _, rv = slx(t, &fake{}, args...)
	if rv != exitFailure || !strings.Contains(out, "b-1_1.noarch.xbps    failed   -\n") || !strings.Contains(out, ", 1 failed\nA file that failed") {
		t.Errorf("failed: status %d\n%s", rv, out)
	}
	got := compact(jsonOf(t, &fake{}, exitFailure, args...))
	if !strings.Contains(got, `{"file":"`+cache+`/b-1_1.noarch.xbps","pkgver":"b-1_1","repository":"","size":13,"state":"failed"}`) ||
		!strings.Contains(got, `"pkgver":"a-1.0_1","repository":"`+repo+`","size":11,"state":"matches"}`) || strings.Count(got, `"file"`) != 4 {
		t.Errorf("json: %s", got)
	}
	for _, with := range [][]string{{"a"}, {"--conf-files"}, {"--reinstall"}} {
		if _, _, rv := slx(t, &fake{}, append(append([]string{}, args...), with...)...); rv != exitUsage {
			t.Errorf("%q: status %d", with, rv)
		}
	}
	// A file that cannot be read is said so, and fails the check.
	if os.Getuid() != 0 {
		os.Remove(filepath.Join(cache, "b-1_1.noarch.xbps.sig2"))
		os.Chmod(filepath.Join(cache, "a-0.9_1.noarch.xbps"), 0)
		out, stderr, rv := slx(t, &fake{}, args...)
		if rv != exitFailure || !strings.Contains(out, "a-0.9_1.noarch.xbps  unreadable  -\n") || !strings.Contains(stderr, "permission denied") {
			t.Errorf("unreadable: status %d\n%s%s", rv, out, stderr)
		}
		os.Chmod(filepath.Join(cache, "a-0.9_1.noarch.xbps"), 0o644)
	}
	// No cache at all is an empty one.
	if out, _, rv := slx(t, &fake{}, "-r", root(t, "a-1.0_1"), "check", "--cache"); rv != 0 || !strings.HasPrefix(out, "0 package files in ") {
		t.Errorf("no cache: status %d\n%s", rv, out)
	}
}
