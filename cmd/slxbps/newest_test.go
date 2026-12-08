package main

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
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
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for _, m := range []struct {
		name string
		data []byte
	}{{"index.plist", plist.Externalize(index)}, {"index-meta.plist", meta}, {"stage.plist", plist.Externalize(plist.NewDict())}} {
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
// nothing in a dry run or when the index is up to date.
func TestIndex(t *testing.T) {
	r := root(t, "a-1.0_1")
	dir := filepath.Join(t.TempDir(), "repo")
	writeRepo(t, dir, "a-1.0_1", "gone-1_1", "kept-2_1")
	touch := func(names ...string) {
		for _, n := range names {
			os.WriteFile(filepath.Join(dir, n), nil, 0o644)
		}
	}
	// a has an older file, the one indexed and two newer ones; gone
	// has none; kept has its own; new is not in the index; and there
	// are files that are no packages of this architecture.
	touch("a-0.9_1.noarch.xbps", "a-1.0_1.noarch.xbps", "a-1.2_1.noarch.xbps", "a-1.10_1.noarch.xbps",
		"kept-2_1.noarch.xbps", "kept-2_1.noarch.xbps.sig2", "new-1_1.noarch.xbps", "other-1_1.nosucharch.xbps", "README", "x.xbps")
	add := dir + "/a-1.10_1.noarch.xbps " + dir + "/new-1_1.noarch.xbps"
	want := "to add:    a-1.10_1.noarch.xbps\nto add:    new-1_1.noarch.xbps\ngone:      gone-1_1\n"
	obsolete := "obsolete:  a-0.9_1.noarch.xbps\nobsolete:  a-1.0_1.noarch.xbps\nobsolete:  a-1.2_1.noarch.xbps\n"

	f := &fake{}
	out, _, rv := slx(t, f, "-r", r, "-n", "index", "--remove-obsolete", dir)
	if rv != 0 || len(f.calls) != 0 || out != want+obsolete+"Nothing was changed: this was a dry run.\n" {
		t.Fatalf("dry: status %d, ran %q\n%s", rv, f.calls, out)
	}
	// The tools here do nothing, so the directory is as it was after
	// them: said, with status 1.
	f = &fake{}
	out, stderr, rv := slx(t, f, "-r", r, "index", dir)
	calls := []string{"xbps-rindex -c " + dir, "xbps-rindex -a -- " + add}
	if rv != exitFailure || !reflect.DeepEqual(f.calls, calls) || !strings.HasPrefix(out, want+dir+": 3 packages in the index of ") ||
		!strings.Contains(stderr, "2 files still not in the index, 1 package still named and gone") {
		t.Fatalf("status %d, ran %q\n%s%s", rv, f.calls, out, stderr)
	}
	// Obsolete files go after a yes only; signing comes last, the
	// repository and the packages that have no signature and stay.
	key := filepath.Join(t.TempDir(), "key.pem")
	os.WriteFile(key, []byte("k"), 0o600)
	f = &fake{}
	slx(t, f, "-r", r, "index", "--remove-obsolete", "--sign-key", key, "--signed-by", "Me <m@e>", dir)
	if len(f.calls) != 4 || f.calls[2] != "xbps-rindex --privkey "+key+" --signedby Me <m@e> -s "+dir ||
		f.calls[3] != "xbps-rindex --privkey "+key+" --signedby Me <m@e> -S -- "+add {
		t.Fatalf("no answer: ran %q", f.calls)
	}
	f = &fake{}
	slx(t, f, "-r", r, "-y", "index", "--remove-obsolete", dir)
	if len(f.calls) != 3 || f.calls[2] != "xbps-rindex -r "+dir {
		t.Fatalf("yes: ran %q", f.calls)
	}
	// A failing step ends it with its status.
	f = &fake{answers: map[string]struct {
		out string
		rv  int
	}{calls[0]: {rv: 7}}}
	if _, _, rv := slx(t, f, "-r", r, "index", dir); rv != 7 || len(f.calls) != 1 {
		t.Fatalf("failing: status %d, ran %q", rv, f.calls)
	}
	// Up to date: nothing is run.
	up := filepath.Join(t.TempDir(), "up")
	writeRepo(t, up, "a-1.0_1")
	os.WriteFile(filepath.Join(up, "a-1.0_1.noarch.xbps"), nil, 0o644)
	f = &fake{}
	if out, _, rv := slx(t, f, "-r", r, "index", up); rv != 0 || len(f.calls) != 0 || !strings.HasPrefix(out, up+": 1 package in the index of ") {
		t.Fatalf("up to date: status %d, ran %q\n%s", rv, f.calls, out)
	}
	// Versions are compared as versions, 1.10 after 1.9; and when
	// the file the index names is gone, the newest that is left is
	// the one to name, an older one too.
	odd := filepath.Join(t.TempDir(), "odd")
	writeRepo(t, odd, "v-1.9_1", "back-2_1")
	for _, n := range []string{"v-1.9_1", "v-1.10_1", "back-1_1", "back-0.5_1"} {
		os.WriteFile(filepath.Join(odd, n+".noarch.xbps"), nil, 0o644)
	}
	out, _, rv = slx(t, &fake{}, "-r", r, "-n", "index", "--remove-obsolete", odd)
	if rv != 0 || out != "to add:    back-1_1.noarch.xbps\nto add:    v-1.10_1.noarch.xbps\ngone:      back-2_1\n"+
		"obsolete:  back-0.5_1.noarch.xbps\nobsolete:  v-1.9_1.noarch.xbps\nNothing was changed: this was a dry run.\n" {
		t.Errorf("versions: status %d\n%s", rv, out)
	}
	// Usage, and what is not there.
	for _, args := range [][]string{{"--sign-key", key, dir}, {"--signed-by", "x", dir}} {
		if _, _, rv := slx(t, &fake{}, append([]string{"-r", r, "index"}, args...)...); rv != exitUsage {
			t.Errorf("%q: status %d", args, rv)
		}
	}
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "index", "--sign-key", key+".no", "--signed-by", "x", dir); rv != exitFailure || !strings.Contains(stderr, "not a file that can be read") {
		t.Errorf("no key: status %d, %q", rv, stderr)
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
	// No cache at all is an empty one.
	if out, _, rv := slx(t, &fake{}, "-r", root(t, "a-1.0_1"), "check", "--cache"); rv != 0 || !strings.HasPrefix(out, "0 package files in ") {
		t.Errorf("no cache: status %d\n%s", rv, out)
	}
}
