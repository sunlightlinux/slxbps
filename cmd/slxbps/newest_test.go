package main

import (
	"archive/tar"
	"bytes"
	"crypto"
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

// wordDir is a temporary directory for a repository that is named on a
// command line of a test or given to add-repo, which refuses a space in
// a URL: in /tmp when TMPDIR has one.
func wordDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if !strings.ContainsAny(dir, " \t") {
		return dir
	}
	dir, err := os.MkdirTemp("/tmp", "slxbps-test-")
	if err != nil {
		t.Skipf("TMPDIR has a space, and no other place: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

// writeRepo makes dir a local repository with these packages in its
// index, unsigned, as xbps-rindex lays one out.
func writeRepo(t *testing.T, dir string, pkgvers ...string) {
	t.Helper()
	writeRepoMeta(t, dir, []byte("DEADBEEF"), pkgvers...)
}

// indexDir is writeRepo of these packages with the SHA-256 of their
// files in dir, as xbps-rindex records it; a package with no file has
// a sum that is no file's.
func indexDir(t *testing.T, dir string, pkgvers ...string) {
	t.Helper()
	sums := map[string]string{}
	for _, p := range pkgvers {
		sums[p] = strings.Repeat("0", 64)
		if digest, err := fileDigest(filepath.Join(dir, p+".noarch.xbps")); err == nil {
			sums[p] = hex.EncodeToString(digest[:])
		}
	}
	fixtureSums = sums
	defer func() { fixtureSums = nil }()
	writeRepo(t, dir, pkgvers...)
}

// fixtureStage are the packages writeRepo puts in the stage.
var fixtureStage []string

// fixtureSums are the filename-sha256 writeRepoSums gives packages.
var fixtureSums map[string]string

// fixtureProvides are the virtual packages writeRepo gives packages,
// fixtureDepends their run_depends.
var fixtureProvides, fixtureDepends map[string][]string

// fixtureHomepages are the homepages writeRepo gives packages.
var fixtureHomepages map[string]string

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

// fixtureAlternatives are, by pkgver and group, the links of the
// packages that writeRepo writes.
var fixtureAlternatives map[string]map[string][]string

// writeRepoMeta is writeRepo with the index-meta.plist given: what
// says whether the repository is signed.
func writeRepoMeta(t *testing.T, dir string, meta []byte, pkgvers ...string) {
	t.Helper()
	h := &xbps.Handle{Rootdir: t.TempDir()}
	if rv := h.Init(); rv != 0 {
		t.Fatal(rv)
	}
	index := plist.NewDict()
	staged := map[string]bool{}
	for _, p := range fixtureStage {
		staged[p] = true
	}
	for _, p := range pkgvers {
		if staged[p] {
			continue
		}
		d := plist.NewDict()
		d.SetString("pkgver", p)
		d.SetString("architecture", "noarch")
		d.SetString("short_desc", "a package")
		if url := fixtureHomepages[p]; url != "" {
			d.SetString("homepage", url)
		}
		if sum := fixtureSums[p]; sum != "" {
			d.SetString("filename-sha256", sum)
		}
		for key, values := range map[string][]string{"provides": fixtureProvides[p], "run_depends": fixtureDepends[p]} {
			if values != nil {
				a := plist.NewArray()
				for _, v := range values {
					a.AddString(v)
				}
				d.Set(key, a)
			}
		}
		if groups := fixtureAlternatives[p]; groups != nil {
			alts := plist.NewDict()
			for g, links := range groups {
				a := plist.NewArray()
				for _, l := range links {
					a.AddString(l)
				}
				alts.Set(g, a)
			}
			d.Set("alternatives", alts)
		}
		index.Set(p[:strings.LastIndexByte(p, '-')], d)
	}
	stage := plist.NewDict()
	for _, p := range fixtureStage {
		d := plist.NewDict()
		d.SetString("pkgver", p)
		d.SetString("architecture", "noarch")
		if sum := fixtureSums[p]; sum != "" {
			d.SetString("filename-sha256", sum)
		}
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
	// status says it too, the fetches that would write to it saying
	// nothing.
	if out, _, _ := run("status"); !strings.Contains(out, "News:          what came new to the repositories is no longer written down: var/db/slxbps/repo-news: line 1") {
		t.Errorf("status:\n%s", out)
	}
	if got := compact(jsonOf(t, &fake{}, 0, "-r", r, "-R", repo, "status")); !strings.Contains(got, `"news_error":"var/db/slxbps/repo-news: line 1:`) {
		t.Errorf("status --json: %s", got)
	}
	os.WriteFile(filepath.Join(r, reponews.NewsPath), saved, 0o644)
	if out, _, _ := run("status"); strings.Contains(out, "News:") {
		t.Errorf("status, news readable:\n%s", out)
	}
	if got := compact(jsonOf(t, &fake{}, 0, "-r", r, "-R", repo, "status")); strings.Contains(got, "news_error") {
		t.Errorf("status --json, news readable: %s", got)
	}
	// --since: every time from then on, or none.
	hourAgo := time.Now().Add(-90 * time.Minute).Format("2006-01-02 15:04")
	if out, _, _ := run("list-newest", "--since", hourAgo); !strings.Contains(out, "3 packages: 1 new, 2 with a new version") {
		t.Errorf("--since an hour and a half ago:\n%s", out)
	}
	if out, _, _ := run("list-newest", "--since", time.Now().Add(-30*time.Minute).Format("2006-01-02 15:04")); !strings.Contains(out, "1 package: 0 new, 1 with a new version") {
		t.Errorf("--since half an hour ago:\n%s", out)
	}
	if out, _, _ := run("list-newest", "--since", time.Now().AddDate(0, 0, 1).Format("2006-01-02")); !strings.HasPrefix(out, "Nothing new was noticed since ") || !strings.Contains(out, "; the last time was 20") {
		t.Errorf("--since tomorrow: %q", out)
	}
	if got := compact(jsonOf(t, &fake{}, 0, "-r", r, "-R", repo, "list-newest", "--since", time.Now().AddDate(0, 0, 1).Format("2006-01-02"))); got != "[]" {
		t.Errorf("--since tomorrow, json: %s", got)
	}
	for _, bad := range [][]string{{"--since", "yesterday"}, {"--since", "2026-13-01"}} {
		if _, stderr, rv := run(append([]string{"list-newest"}, bad...)...); rv != exitUsage || !strings.Contains(stderr, "not a day") {
			t.Errorf("%q: status %d, %q", bad, rv, stderr)
		}
	}
	if _, stderr, rv := run("list-newest", "-l", "2", "--since", "2026-01-01"); rv != exitUsage || !strings.Contains(stderr, "--last or --since") {
		t.Errorf("both: status %d, %q", rv, stderr)
	}
	for _, bad := range []string{"0", "x", "-1"} {
		if _, stderr, rv := run("list-newest", "--last="+bad); rv != exitUsage || !strings.Contains(stderr, "not a number of times") {
			t.Errorf("--last %s: status %d, %q", bad, rv, stderr)
		}
	}
}

// With repositories, what those got, and the times are those when one
// of them had something.
func TestListNewestOf(t *testing.T) {
	r := root(t)
	dir := wordDir(t)
	one, two := filepath.Join(dir, "one"), filepath.Join(dir, "two")
	writeRepo(t, one, "a-1_1")
	writeRepo(t, two, "b-1_1")
	slx(t, &fake{}, "-r", r, "add-repo", "one", one)
	slx(t, &fake{}, "-r", r, "add-repo", "two", two)
	slx(t, &fake{}, "-r", r, "list-newest")
	writeRepo(t, one, "a-2_1")
	slx(t, &fake{}, "-r", r, "list-newest")
	if out, _, rv := slx(t, &fake{}, "-r", r, "list-newest", "two"); rv != 0 || !strings.HasPrefix(out, "Nothing new was noticed in "+two+" yet: ") {
		t.Errorf("two has nothing: status %d, %q", rv, out)
	}
	writeRepo(t, two, "b-2_1")
	slx(t, &fake{}, "-r", r, "list-newest")
	names := func(args ...string) string {
		t.Helper()
		var got []string
		for _, p := range jsonOf(t, &fake{}, 0, append([]string{"-r", r, "list-newest"}, args...)...).([]any) {
			got = append(got, p.(map[string]any)["pkgver"].(string))
		}
		return strings.Join(got, " ")
	}
	for args, want := range map[string]string{
		"":                 "b-2_1",
		"one":              "a-2_1",
		"-l 5 " + one:      "a-2_1",
		"-l 2 one two one": "b-2_1 a-2_1",
		"--new one":        "",
	} {
		if got := names(strings.Fields(args)...); got != want {
			t.Errorf("%q: %q, want %q", args, got, want)
		}
	}
	// Gone from the configuration, by the URL shown, and unknown.
	slx(t, &fake{}, "-r", r, "remove-repo", "one")
	if got := names(one); got != "a-2_1" {
		t.Errorf("removed: %q", got)
	}
	if out, stderr, rv := slx(t, &fake{}, "-r", r, "list-newest", "one"); rv != 2 || out != "" || !strings.Contains(stderr, "no repository one") {
		t.Errorf("unknown: status %d, %q, %q", rv, out, stderr)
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
	pkg := func(d string, pkgvers ...string) {
		os.MkdirAll(d, 0o755)
		for _, p := range pkgvers {
			binpkg(t, filepath.Join(d, p+".noarch.xbps"), p, "noarch")
		}
	}
	// a has an older file, the one indexed and two newer ones; gone
	// has none; kept has its own; new is not in the index; and there
	// are files that are no packages, or not of this architecture, or
	// not named as what they hold.
	pkg(dir, "a-0.9_1", "a-1.0_1", "a-1.2_1", "a-1.10_1", "kept-2_1", "new-1_1")
	indexDir(t, dir, "a-1.0_1", "gone-1_1", "kept-2_1")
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
	if rv != exitFailure || len(f.calls) != 0 || out != want+obsolete+"Nothing was changed: this was a dry run.\n" {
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
	if len(f.calls) != 3 || f.calls[2] != "xbps-rindex --privkey "+key+" --signedby Me <m@e> -s "+dir ||
		!strings.Contains(stderr, "nothing is removed") {
		t.Fatalf("not as it was to be: ran %q, %q", f.calls, stderr)
	}
	// Signed with that key: a package without a signature is signed,
	// one whose signature does not stand with the repository's key
	// signed again, one whose signature stands left as it is. Without
	// the key they are said, with status 1.
	signed := filepath.Join(t.TempDir(), "signed")
	pkg(signed, "none-1_1", "bad-1_1", "good-1_1")
	sign := func(name string) []byte {
		digest, _ := fileDigest(filepath.Join(signed, name+".noarch.xbps"))
		sig, _ := rsa.SignPKCS1v15(rand.Reader, rsaKey, crypto.SHA256, digest[:])
		return sig
	}
	os.WriteFile(filepath.Join(signed, "good-1_1.noarch.xbps.sig2"), sign("good-1_1"), 0o644)
	os.WriteFile(filepath.Join(signed, "bad-1_1.noarch.xbps.sig2"), sign("none-1_1"), 0o644)
	pub, _ := x509.MarshalPKIXPublicKey(&rsaKey.PublicKey)
	meta := plist.NewDict()
	meta.Set("public-key", plist.Data(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pub})))
	sums := map[string]string{}
	for _, p := range []string{"none-1_1", "bad-1_1", "good-1_1"} {
		digest, _ := fileDigest(filepath.Join(signed, p+".noarch.xbps"))
		sums[p] = hex.EncodeToString(digest[:])
	}
	fixtureSums = sums
	writeRepoMeta(t, signed, plist.Externalize(meta), "none-1_1", "bad-1_1", "good-1_1")
	fixtureSums = nil
	f = &fake{}
	if _, stderr, rv := slx(t, f, "-r", r, "index", signed); rv != exitFailure || len(f.calls) != 0 ||
		!strings.Contains(stderr, "the repository is signed and 2 packages have no signature that stands with its key") {
		t.Fatalf("signed, no key: status %d, ran %q, %q", rv, f.calls, stderr)
	}
	f = &fake{}
	slx(t, f, "-r", r, "index", "--sign-key", key, "--signed-by", "Me <m@e>", signed)
	if len(f.calls) != 3 || f.calls[1] != "xbps-rindex --privkey "+key+" --signedby Me <m@e> -S -- "+signed+"/none-1_1.noarch.xbps" ||
		f.calls[2] != "xbps-rindex --privkey "+key+" --signedby Me <m@e> -f -S -- "+signed+"/bad-1_1.noarch.xbps" {
		t.Fatalf("signed: ran %q", f.calls)
	}
	// A file replaced under the same version is dropped by its hash
	// and added again.
	binpkgWith(t, filepath.Join(signed, "good-1_1.noarch.xbps"), "good-1_1", "noarch", "<key>short_desc</key><string>rebuilt</string>")
	f = &fake{}
	out, _, _ = slx(t, f, "-r", r, "index", signed)
	if len(f.calls) != 2 || f.calls[0] != "xbps-rindex -C -c "+signed || f.calls[1] != "xbps-rindex -a -- "+signed+"/good-1_1.noarch.xbps" ||
		!strings.Contains(out, "to add:    good-1_1.noarch.xbps\nchanged:   good-1_1\n") {
		t.Fatalf("rebuilt: ran %q\n%s", f.calls, out)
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
	pkg(up, "a-1.0_1", "a-0.5_1")
	indexDir(t, up, "a-1.0_1")
	f = &fake{}
	if out, _, rv := slx(t, f, "-r", r, "index", up); rv != 0 || len(f.calls) != 0 || out != up+": 1 package in the index of x86_64\n" {
		t.Fatalf("up to date: status %d, ran %q\n%s", rv, f.calls, out)
	}
	f = &fake{}
	if out, stderr, _ := slx(t, f, "-r", r, "index", "--remove-obsolete", up); len(f.calls) != 0 || !strings.HasPrefix(out, "obsolete:  a-0.5_1.noarch.xbps\n") ||
		stderr != "Remove 1 package file the index does not name? [y/N] " {
		t.Fatalf("no answer: ran %q\n%s%s", f.calls, out, stderr)
	}
	f = &fake{}
	if slx(t, f, "-r", r, "-y", "index", "--remove-obsolete", up); !reflect.DeepEqual(f.calls, []string{"xbps-rindex -r " + up}) {
		t.Fatalf("yes: ran %q", f.calls)
	}

	// The format of the index is given to each run that writes it, and
	// one that is in another is written again, by adding what it has.
	f = &fake{}
	out, stderr, rv = slx(t, f, "-r", r, "index", "--compression", "gzip", up)
	if rv != exitFailure || !reflect.DeepEqual(f.calls, []string{"xbps-rindex --compression gzip -f -a -- " + up + "/a-1.0_1.noarch.xbps"}) ||
		!strings.HasPrefix(out, "compress:  the index, with gzip (now none)\n") || !strings.Contains(stderr, "still compressed with none") {
		t.Fatalf("--compression: status %d, ran %q\n%s%s", rv, f.calls, out, stderr)
	}
	f = &fake{}
	if out, _, rv := slx(t, f, "-r", r, "index", "--compression=none", up); rv != 0 || len(f.calls) != 0 || out != up+": 1 package in the index of x86_64\n" {
		t.Fatalf("--compression, the one it has: status %d, ran %q\n%s", rv, f.calls, out)
	}
	f = &fake{}
	slx(t, f, "-r", r, "index", "--compression", "xz", "--sign-key", key, "--signed-by", "Me <m@e>", dir)
	if want := []string{"xbps-rindex --compression xz -c " + dir, "xbps-rindex --compression xz -a -- " + add,
		"xbps-rindex --compression xz --privkey " + key + " --signedby Me <m@e> -s " + dir}; len(f.calls) < 3 || !reflect.DeepEqual(f.calls[:3], want) {
		t.Fatalf("--compression, each run: ran %q", f.calls)
	}
	f = &fake{}
	if _, stderr, rv := slx(t, f, "-r", r, "index", "--compression", "gz", dir); rv != exitUsage || len(f.calls) != 0 || !strings.Contains(stderr, "none, gzip, bzip2") {
		t.Fatalf("--compression gz: status %d, ran %q, %q", rv, f.calls, stderr)
	}

	// Versions are compared as versions, 1.10 after 1.9; when the
	// file the index names is gone, the newest that is left is the
	// one to name, an older one too; and a version that reverts a
	// later one is the newer of the two, in the index or in a file.
	odd := filepath.Join(t.TempDir(), "odd")
	pkg(odd, "v-1.9_1", "v-1.10_1", "back-1_1", "back-0.5_1", "rev-2.0_1", "fixed-1.0_2", "fixed-2.0_1")
	binpkgWith(t, filepath.Join(odd, "rev-1.0_2.noarch.xbps"), "rev-1.0_2", "noarch", "<key>reverts</key><array><string>2.0_1</string></array>")
	pkg(odd, "chain-1.10_1", "chain-1.20_1")
	binpkgWith(t, filepath.Join(odd, "chain-1.9_1.noarch.xbps"), "chain-1.9_1", "noarch", "<key>reverts</key><array><string>1.20_1</string></array>")
	indexDir(t, odd, "v-1.9_1", "back-2_1", "rev-2.0_1", "fixed-1.0_2", "chain-1.10_1")
	out, _, rv = slx(t, &fake{}, "-r", r, "-n", "index", "--remove-obsolete", odd)
	// What is shown is where each package ends: 1.20 after 1.10, then
	// 1.9, which reverts 1.20. Every file taken on the way is given to
	// -a, which compares each with the one before as it goes.
	if rv != 0 || out != "to add:    back-1_1.noarch.xbps\nto add:    chain-1.9_1.noarch.xbps\n"+
		"to add:    fixed-2.0_1.noarch.xbps\nto add:    rev-1.0_2.noarch.xbps\nto add:    v-1.10_1.noarch.xbps\ngone:      back-2_1\n"+
		"obsolete:  back-0.5_1.noarch.xbps\nobsolete:  chain-1.10_1.noarch.xbps\nobsolete:  chain-1.20_1.noarch.xbps\nobsolete:  fixed-1.0_2.noarch.xbps\n"+
		"obsolete:  rev-2.0_1.noarch.xbps\nobsolete:  v-1.9_1.noarch.xbps\nNothing was changed: this was a dry run.\n" {
		t.Errorf("versions: status %d\n%s", rv, out)
	}

	f = &fake{}
	slx(t, f, "-r", r, "index", odd)
	if len(f.calls) != 2 || f.calls[1] != "xbps-rindex -a -- "+odd+"/back-0.5_1.noarch.xbps "+odd+"/back-1_1.noarch.xbps "+
		odd+"/chain-1.20_1.noarch.xbps "+odd+"/chain-1.9_1.noarch.xbps "+odd+"/fixed-2.0_1.noarch.xbps "+odd+"/rev-1.0_2.noarch.xbps "+odd+"/v-1.10_1.noarch.xbps" {
		t.Errorf("the chains: ran %q", f.calls)
	}
	// A chain that ends where it began is not run.
	loop := filepath.Join(t.TempDir(), "loop")
	pkg(loop, "n-1.10_1")
	binpkgWith(t, filepath.Join(loop, "n-1.9_1.noarch.xbps"), "n-1.9_1", "noarch", "<key>reverts</key><array><string>1.10_1</string></array>")
	indexDir(t, loop, "n-1.9_1")
	f = &fake{}
	if out, _, rv := slx(t, f, "-r", r, "index", loop); rv != 0 || len(f.calls) != 0 || strings.Contains(out, "to add") {
		t.Errorf("a loop: status %d, ran %q\n%s", rv, f.calls, out)
	}

	// A package in the stage is known as one in the index is: its
	// file is not to add, the older one the index names is not
	// obsolete, and it is said to wait there.
	staged := filepath.Join(t.TempDir(), "staged")
	pkg(staged, "lib-1.0_1", "lib-2.0_1", "lib-0.5_1")
	fixtureStage = []string{"lib-2.0_1"}
	indexDir(t, staged, "lib-1.0_1", "lib-2.0_1")
	fixtureStage = nil
	f = &fake{}
	out, stderr, rv = slx(t, f, "-r", r, "-n", "index", "--remove-obsolete", staged)
	if rv != 0 || out != "obsolete:  lib-0.5_1.noarch.xbps\nNothing was changed: this was a dry run.\n" {
		t.Errorf("staged, dry: status %d\n%s%s", rv, out, stderr)
	}
	if out, _, rv := slx(t, f, "-r", r, "index", staged); rv != 0 || len(f.calls) != 0 ||
		!strings.HasPrefix(out, staged+": 1 package in the index of x86_64\n1 package in the stage, not in the index yet: ") {
		t.Errorf("staged: status %d, ran %q\n%s", rv, f.calls, out)
	}

	// -c looks a name up in the index merged with the stage: when the
	// staged file is gone, the name goes from both, the file the
	// index names though it is there, and it is added again.
	// A directory named as a package file is said, and is obsolete:
	// -r removes it when it is empty.
	os.Remove(filepath.Join(staged, "lib-2.0_1.noarch.xbps"))
	os.Mkdir(filepath.Join(staged, "x-1_1.noarch.xbps"), 0o755)
	if out, stderr, rv := slx(t, &fake{}, "-r", r, "-n", "index", "--remove-obsolete", staged); rv != exitFailure ||
		out != "to add:    lib-1.0_1.noarch.xbps\ngone:      lib-1.0_1\ngone:      lib-2.0_1\nobsolete:  lib-0.5_1.noarch.xbps\nobsolete:  x-1_1.noarch.xbps\nNothing was changed: this was a dry run.\n" ||
		!strings.Contains(stderr, "x-1_1.noarch.xbps is not a package") {
		t.Errorf("staged file gone: status %d\n%s%s", rv, out, stderr)
	}

	// Usage, and what is not there; a key that is none is said before
	// anything is run.
	for _, args := range [][]string{{"--sign-key", key, dir}, {"--signed-by", "x", dir}} {
		if _, _, rv := slx(t, &fake{}, append([]string{"-r", r, "index"}, args...)...); rv != exitUsage {
			t.Errorf("%q: status %d", args, rv)
		}
	}
	for _, by := range []string{"Me\n", "Me\x1b[8m", "Me\u009b2K", "\x7fMe"} {
		f = &fake{}
		if _, stderr, rv := slx(t, f, "-r", r, "index", "--sign-key", key, "--signed-by", by, signed); rv != exitUsage || len(f.calls) != 0 || !strings.Contains(stderr, "--signed-by has a control character") {
			t.Errorf("signed by %q: status %d, ran %q, %q", by, rv, f.calls, stderr)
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

// index: a signature made with a key of less than 1024 bits is none, as
// it is none to who installs, whatever crypto/rsa is told to allow; and
// nothing is signed with such a key.
func TestIndexShortKey(t *testing.T) {
	t.Setenv("XBPS_ARCH", "x86_64")
	t.Setenv("GODEBUG", "rsa1024min=0")
	r := root(t, "a-1.0_1")
	dir := filepath.Join(t.TempDir(), "repo")
	os.MkdirAll(dir, 0o755)
	file := filepath.Join(dir, "a-1.0_1.noarch.xbps")
	binpkg(t, file, "a-1.0_1", "noarch")
	key, err := rsa.GenerateKey(rand.Reader, 512)
	if err != nil {
		t.Fatal(err)
	}
	digest, _ := fileDigest(file)
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(file+".sig2", sig, 0o644)
	pub, _ := x509.MarshalPKIXPublicKey(&key.PublicKey)
	meta := plist.NewDict()
	meta.Set("public-key", plist.Data(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pub})))
	fixtureSums = map[string]string{"a-1.0_1": hex.EncodeToString(digest[:])}
	writeRepoMeta(t, dir, plist.Externalize(meta), "a-1.0_1")
	fixtureSums = nil
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "index", dir); rv != exitFailure || !strings.Contains(stderr, "1 package has no signature that stands with its key") {
		t.Errorf("signed with 512 bits: status %d, %q", rv, stderr)
	}
	pkcs8, _ := x509.MarshalPKCS8PrivateKey(key)
	for typ, der := range map[string][]byte{"RSA PRIVATE KEY": x509.MarshalPKCS1PrivateKey(key), "PRIVATE KEY": pkcs8} {
		name := filepath.Join(t.TempDir(), "key.pem")
		os.WriteFile(name, pem.EncodeToMemory(&pem.Block{Type: typ, Bytes: der}), 0o600)
		f := &fake{}
		if _, stderr, rv := slx(t, f, "-r", r, "index", "--sign-key", name, "--signed-by", "Me", dir); rv != exitFailure || len(f.calls) != 0 ||
			!strings.Contains(stderr, "is a key of 512 bits: xbps-install verifies nothing with one of less than 1024") {
			t.Errorf("%s: status %d, ran %q, %q", typ, rv, f.calls, stderr)
		}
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

// The names of the files of a directory, and what a package in it says
// it holds, are whoever put them there's: on a terminal index shows
// their control characters as "?".
func TestIndexNamesOnTerminal(t *testing.T) {
	t.Setenv("XBPS_ARCH", "x86_64")
	r := root(t)
	dir := filepath.Join(t.TempDir(), "repo")
	os.MkdirAll(dir, 0o755)
	indexDir(t, dir, "gone\x1b[2J-1_1")
	os.WriteFile(filepath.Join(dir, "junk\x1b[2J-1_1.noarch.xbps"), []byte("junk"), 0o644)
	binpkg(t, filepath.Join(dir, "wrong-1_1.noarch.xbps"), "right\x1b[2J-2_1", "noarch")
	binpkg(t, filepath.Join(dir, "new\a-1_1.noarch.xbps"), "new\a-1_1", "noarch")
	args := []string{"-r", r, "--no-color", "-n", "index", "--remove-obsolete", dir}
	if out, stderr, _ := slx(t, &fake{}, args...); !strings.Contains(out+stderr, "junk\x1b[2J-1_1.noarch.xbps is not a package") {
		t.Errorf("in a pipe:\n%q\n%q", out, stderr)
	}
	onTerminal(t, 0)
	out, stderr, _ := slx(t, &fake{}, args...)
	if strings.ContainsAny(out+stderr, "\x1b\a") {
		t.Errorf("control characters on a terminal:\n%q\n%q", out, stderr)
	}
	for _, want := range []string{"to add:    new?-1_1.noarch.xbps\n", "gone:      gone?[2J-1_1\n", "obsolete:  junk?[2J-1_1.noarch.xbps\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in %q", want, out)
		}
	}
	for _, want := range []string{"junk?[2J-1_1.noarch.xbps is not a package", "wrong-1_1.noarch.xbps holds right?[2J-2_1 (noarch)"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("no %q in %q", want, stderr)
		}
	}
}

// A clock that was put back, or was wrong for a while, hides nothing of
// what --since asks for, and the last is what was noticed last.
func TestListNewestClockPutBack(t *testing.T) {
	r := root(t)
	at := func(day int) time.Time { return time.Date(2026, 3, day, 12, 0, 0, 0, time.UTC) }
	os.MkdirAll(filepath.Join(r, filepath.Dir(reponews.NewsPath)), 0o755)
	rewriteNews(t, r, []reponews.Change{
		{Time: at(20), Repository: "/r", Name: "a", Pkgver: "a-1_1"},
		{Time: at(2), Repository: "/r", Name: "b", Pkgver: "b-1_1"},
		{Time: at(20), Repository: "/r", Name: "c", Pkgver: "c-1_1"},
		{Time: at(3), Repository: "/r", Name: "d", Pkgver: "d-1_1"},
	})
	for args, want := range map[string]string{
		"--since 2026-03-10": "a c", "--since 2026-03-01": "d a c b", "--since 2026-04-01": "", "--last 1": "d", "--last 2": "d a c",
	} {
		var got []string
		for _, n := range jsonOf(t, &fake{}, 0, append([]string{"-r", r, "list-newest"}, strings.Fields(args)...)...).([]any) {
			got = append(got, n.(map[string]any)["name"].(string))
		}
		if strings.Join(got, " ") != want {
			t.Errorf("%s: %q, want %q", args, got, want)
		}
	}
}
