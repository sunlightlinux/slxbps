package main

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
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
		d.SetString("short_desc", "a package")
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
