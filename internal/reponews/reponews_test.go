package reponews

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestDiff(t *testing.T) {
	old := map[string]string{"a": "a-1_1", "b": "b-1_1", "gone": "gone-1_1"}
	new := map[string]string{"a": "a-1_1", "b": "b-2_1", "c": "c-1_1", "0": "0-1_1"}
	want := []Change{{Name: "0", Pkgver: "0-1_1"}, {Name: "b", Pkgver: "b-2_1", Old: "b-1_1"}, {Name: "c", Pkgver: "c-1_1"}}
	if got := Diff(old, new); !reflect.DeepEqual(got, want) {
		t.Errorf("%+v", got)
	}
	if got := Diff(new, new); got != nil {
		t.Errorf("the same: %+v", got)
	}
	if got := Diff(nil, map[string]string{"a": "a-1_1"}); len(got) != 1 || got[0].Old != "" {
		t.Errorf("from nothing: %+v", got)
	}
}

// repo is a repository with these packages, whose stamp says so.
func repo(url string, loads *int, pkgvers ...string) Repo {
	pkgs := map[string]string{}
	for _, p := range pkgvers {
		pkgs[p[:strings.LastIndex(p, "-")]] = p
	}
	return Repo{URL: url, Stamp: strings.Join(pkgvers, ","), Load: func() (map[string]string, error) {
		if loads != nil {
			*loads++
		}
		return pkgs, nil
	}}
}

func TestUpdate(t *testing.T) {
	r := t.TempDir()
	t0 := time.Date(2026, 12, 8, 10, 0, 0, 500, time.UTC)
	loads := 0
	// Seen first: where it starts, nothing new.
	if c, err := Update(r, []Repo{repo("/a", &loads, "x-1_1", "y-1_1")}, t0, true); err != nil || c != nil || loads != 1 {
		t.Fatalf("first: %+v, %v, %d loads", c, err, loads)
	}
	// Unchanged: not read, nothing written.
	before, _ := os.Stat(filepath.Join(r, StatePath))
	if c, err := Update(r, []Repo{repo("/a", &loads, "x-1_1", "y-1_1")}, t0.Add(time.Hour), true); err != nil || c != nil || loads != 1 {
		t.Fatalf("unchanged: %+v, %v, %d loads", c, err, loads)
	}
	if after, _ := os.Stat(filepath.Join(r, StatePath)); !after.ModTime().Equal(before.ModTime()) {
		t.Error("unchanged: the state was written")
	}
	if _, err := os.Stat(filepath.Join(r, NewsPath)); err == nil {
		t.Error("no news, and a file of them")
	}
	// Changed, not saved: found, and found again.
	t1 := t0.Add(2 * time.Hour)
	now := []Repo{repo("/a", &loads, "x-2_1", "y-1_1", "z-1_1"), repo("/b", &loads, "q-1_1")}
	want := []Change{
		{Time: t1, Repository: "/a", Name: "x", Pkgver: "x-2_1", Old: "x-1_1"},
		{Time: t1, Repository: "/a", Name: "z", Pkgver: "z-1_1"},
	}
	if c, err := Update(r, now, t1, false); err != nil || !reflect.DeepEqual(c, want) {
		t.Fatalf("not saved: %+v, %v", c, err)
	}
	if news, _ := News(r); news != nil {
		t.Fatalf("not saved, and written: %+v", news)
	}
	if c, err := Update(r, now, t1, true); err != nil || !reflect.DeepEqual(c, want) {
		t.Fatalf("saved: %+v, %v", c, err)
	}
	if news, err := News(r); err != nil || !reflect.DeepEqual(news, want) {
		t.Fatalf("news: %+v, %v", news, err)
	}
	// And once: the next look finds nothing; the other repository,
	// seen before, has something now.
	t2 := t1.Add(time.Hour)
	c, err := Update(r, []Repo{repo("/a", nil, "x-2_1", "y-1_1", "z-1_1"), repo("/b", nil, "q-1_1", "w-3_1")}, t2, true)
	if err != nil || len(c) != 1 || c[0].Repository != "/b" || c[0].Pkgver != "w-3_1" {
		t.Fatalf("second: %+v, %v", c, err)
	}
	if news, _ := News(r); len(news) != 3 || news[2].Pkgver != "w-3_1" || !news[0].Time.Equal(t1) {
		t.Fatalf("news: %+v", news)
	}
	// An index that cannot be read: said, the others looked at, and
	// what was remembered of it stays.
	bad := Repo{URL: "/a", Stamp: "other", Load: func() (map[string]string, error) { return nil, errors.New("broken") }}
	c, err = Update(r, []Repo{bad, repo("/b", nil, "q-2_1", "w-3_1")}, t2.Add(time.Minute), true)
	if err == nil || !strings.Contains(err.Error(), "/a: broken") || len(c) != 1 || c[0].Old != "q-1_1" {
		t.Fatalf("unreadable: %+v, %v", c, err)
	}
	if c, _ := Update(r, []Repo{repo("/a", nil, "x-2_1", "y-1_1", "z-1_1")}, t2.Add(2*time.Minute), true); c != nil {
		t.Fatalf("after unreadable: %+v", c)
	}
	// Not looked at for long, a repository is forgotten and starts
	// anew.
	late := t2.Add(Forget + 48*time.Hour)
	if c, _ := Update(r, []Repo{repo("/b", nil, "q-2_1", "w-3_1")}, late, true); c != nil {
		t.Fatalf("late: %+v", c)
	}
	if c, _ := Update(r, []Repo{repo("/a", nil, "x-9_1"), repo("/b", nil, "q-2_1", "w-3_1")}, late.Add(time.Minute), true); c != nil {
		t.Fatalf("forgotten: %+v", c)
	}
}

// A repository has an index for each architecture: what one had is
// not compared with another's. A null entry in the state is none.
// News that cannot be read are not written over.
func TestArchAndDamage(t *testing.T) {
	r := t.TempDir()
	t0 := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	x86, arm := repo("/a", nil, "lib-1.0_1", "onlyx86-1_1"), repo("/a", nil, "lib-1.1_1", "onlyarm-1_1")
	x86.Arch, arm.Arch = "x86_64", "aarch64"
	for i, look := range []Repo{x86, arm, x86, arm} {
		if c, err := Update(r, []Repo{look}, t0.Add(time.Duration(i)*time.Minute), true); err != nil || c != nil {
			t.Fatalf("look %d: %+v, %v", i, c, err)
		}
	}
	// Two looks have two times, however near.
	arm2 := repo("/a", nil, "lib-1.2_1", "onlyarm-1_1")
	arm2.Arch = "aarch64"
	c1, _ := Update(r, []Repo{arm2}, t0.Add(time.Hour), true)
	arm3 := repo("/a", nil, "lib-1.3_1", "onlyarm-1_1")
	arm3.Arch = "aarch64"
	c2, _ := Update(r, []Repo{arm3}, t0.Add(time.Hour+time.Millisecond), true)
	if len(c1) != 1 || len(c2) != 1 || c1[0].Time.Equal(c2[0].Time) {
		t.Fatalf("two looks: %+v %+v", c1, c2)
	}
	if news, err := News(r); err != nil || len(news) != 2 || !news[0].Time.Equal(c1[0].Time) || !news[1].Time.Equal(c2[0].Time) {
		t.Fatalf("news: %+v, %v", news, err)
	}

	// Damaged news stay as they are, and so does the state: the
	// change is found again once they are read.
	good, _ := os.ReadFile(filepath.Join(r, NewsPath))
	bad := append(append([]byte{}, good...), "garbage\n"...)
	os.WriteFile(filepath.Join(r, NewsPath), bad, 0o644)
	arm4 := repo("/a", nil, "lib-1.4_1", "onlyarm-1_1")
	arm4.Arch = "aarch64"
	c, err := Update(r, []Repo{arm4}, t0.Add(2*time.Hour), true)
	if err == nil || !strings.Contains(err.Error(), "line 3") || len(c) != 1 {
		t.Fatalf("damaged: %+v, %v", c, err)
	}
	if now, _ := os.ReadFile(filepath.Join(r, NewsPath)); string(now) != string(bad) {
		t.Fatalf("damaged news were written over:\n%s", now)
	}
	os.WriteFile(filepath.Join(r, NewsPath), good, 0o644)
	if c, err := Update(r, []Repo{arm4}, t0.Add(3*time.Hour), true); err != nil || len(c) != 1 || c[0].Old != "lib-1.3_1" {
		t.Fatalf("after repair: %+v, %v", c, err)
	}

	os.WriteFile(filepath.Join(r, StatePath), []byte(`{"format":1,"repositories":{"x86_64 /gone":null}}`), 0o644)
	if c, err := Update(r, []Repo{x86}, t0.Add(4*time.Hour), true); err != nil || c != nil {
		t.Fatalf("null entry: %+v, %v", c, err)
	}
}

func TestBounds(t *testing.T) {
	r := t.TempDir()
	t0 := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	many := func(v string) Repo {
		var p []string
		for i := 0; i < MaxNews/2+10; i++ {
			p = append(p, "p"+strconv.Itoa(i)+"-"+v+"_1")
		}
		return repo("/a", nil, p...)
	}
	for i, v := range []string{"1", "2", "3", "4"} {
		if _, err := Update(r, []Repo{many(v)}, t0.Add(time.Duration(i)*time.Hour), true); err != nil {
			t.Fatal(err)
		}
	}
	news, err := News(r)
	if err != nil || len(news) != MaxNews || !news[len(news)-1].Time.Equal(t0.Add(3*time.Hour)) || !news[0].Time.Equal(t0.Add(2*time.Hour)) {
		t.Fatalf("%d news, %v", len(news), err)
	}
	// Files that are not what they should be: the news are said to be
	// unreadable; a state that is, is started anew with nothing new.
	os.WriteFile(filepath.Join(r, NewsPath), []byte("{\"name\":\"a\"}\nnot json\n"), 0o644)
	if _, err := News(r); err == nil || !strings.Contains(err.Error(), "line 2") {
		t.Errorf("bad line: %v", err)
	}
	os.WriteFile(filepath.Join(r, StatePath), []byte("{\"format\":99}"), 0o644)
	if c, err := Update(r, []Repo{many("5")}, t0.Add(9*time.Hour), true); err != nil || c != nil {
		t.Errorf("unknown format: %d changes, %v", len(c), err)
	}
	os.Remove(filepath.Join(r, StatePath))
	os.Symlink("/etc/passwd", filepath.Join(r, StatePath))
	if c, err := Update(r, []Repo{many("6")}, t0.Add(10*time.Hour), true); err != nil || c != nil {
		t.Errorf("a link: %d changes, %v", len(c), err)
	}
	if fi, err := os.Lstat(filepath.Join(r, StatePath)); err != nil || !fi.Mode().IsRegular() {
		t.Errorf("the link was written through: %v", err)
	}
	if _, err := News(t.TempDir()); err != nil {
		t.Errorf("no file: %v", err)
	}
}

// A file is on the disk under its name when writeFile returns.
func TestWriteFileSyncsTheDirectory(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state")
	old := syncDir
	t.Cleanup(func() { syncDir = old })
	var saw []string
	syncDir = func(dir string) {
		b, _ := os.ReadFile(path)
		saw = append(saw, dir+": "+string(b))
	}
	for _, v := range []string{"1", "2"} {
		if err := writeFile(path, []byte(v)); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Dir(path)
	if want := []string{dir + ": 1", dir + ": 2"}; !reflect.DeepEqual(saw, want) {
		t.Errorf("the file, when its directory was synced: %q, want %q", saw, want)
	}
}
