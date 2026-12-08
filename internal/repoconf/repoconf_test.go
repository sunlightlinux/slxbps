package repoconf

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// conf makes a configuration with one system file that has two
// repositories and an option that is not one.
func conf(t *testing.T) Conf {
	t.Helper()
	d := t.TempDir()
	c := Conf{Confdir: filepath.Join(d, "etc"), Sysconfdir: filepath.Join(d, "share")}
	os.MkdirAll(c.Sysconfdir, 0o755)
	sys := "# main\nrepository=https://example.org/current\nsyslog=false\nrepository=https://example.org/nonfree\n"
	if err := os.WriteFile(filepath.Join(c.Sysconfdir, "00-repository-main.conf"), []byte(sys), 0o644); err != nil {
		t.Fatal(err)
	}
	return c
}

func names(t *testing.T, c Conf) string {
	t.Helper()
	repos, err := c.List()
	if err != nil {
		t.Fatal(err)
	}
	var s []string
	for _, r := range repos {
		n := r.Name
		if r.Disabled {
			n = "(" + n + ")"
		}
		s = append(s, n)
	}
	return strings.Join(s, " ")
}

func TestListOrder(t *testing.T) {
	c := conf(t)
	if got := names(t, c); got != "main main#2" {
		t.Fatalf("system file: %q", got)
	}
	// The configuration directory comes first whatever the numbers,
	// and within it the names decide.
	for _, a := range [][2]string{{"zz", "/srv/zz"}, {"local", "/srv/local"}} {
		if err := c.Add(a[0], a[1], 90); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Add("first", "https://example.org/first", 5); err != nil {
		t.Fatal(err)
	}
	if got := names(t, c); got != "first local zz main main#2" {
		t.Fatalf("order: %q", got)
	}
}

func TestAddRefuses(t *testing.T) {
	c := conf(t)
	if err := c.Add("local", "/srv/local", 50); err != nil {
		t.Fatal(err)
	}
	for _, a := range []struct {
		name, url string
		prio      int
	}{
		{"local", "/srv/other", 50},              // name in use
		{"other", "/srv/local", 50},              // URL in use
		{"main", "/srv/x", 50},                   // name of a system repository
		{"x", "https://example.org/current", 50}, // URL of a system repository
		{"../x", "/srv/x", 50},
		{"a b", "/srv/x", 50},
		{"", "/srv/x", 50},
		{"-x", "/srv/x", 50},
		{"x", "relative/dir", 50},
		{"x", "https://example.org/a\nrootdir=/", 50},
		{"x", " /srv/x", 50},
		{"x", "/srv/my repo", 50},
		{"x", "/srv/x\x00y", 50},
		{"x", "/srv/x\ty", 50},
		{".x", "/srv/x", 50},
		{"x", "file:///srv/x", 50},
		{"x", "/srv/x", 100},
		{"x", "/srv/x", -1},
	} {
		if err := c.Add(a.name, a.url, a.prio); err == nil {
			t.Errorf("Add(%q, %q, %d) accepted", a.name, a.url, a.prio)
		}
	}
	ents, _ := os.ReadDir(c.Confdir)
	if len(ents) != 1 {
		t.Fatalf("files left behind: %v", ents)
	}
}

func TestDisableEnableSystemRepo(t *testing.T) {
	c := conf(t)
	sysFile := filepath.Join(c.Sysconfdir, "00-repository-main.conf")
	before, _ := os.ReadFile(sysFile)

	if _, err := c.SetEnabled("main#2", false); err != nil {
		t.Fatal(err)
	}
	if got := names(t, c); got != "main (main#2)" {
		t.Fatalf("after disable: %q", got)
	}
	// The package's file is as it was; a copy carries the change, and
	// keeps the option that is not a repository.
	if after, _ := os.ReadFile(sysFile); string(after) != string(before) {
		t.Fatal("the system file was written to")
	}
	override, err := os.ReadFile(filepath.Join(c.Confdir, "00-repository-main.conf"))
	if err != nil {
		t.Fatal(err)
	}
	want := "# main\nrepository=https://example.org/current\nsyslog=false\n#slxbps-disabled repository=https://example.org/nonfree\n"
	if string(override) != want {
		t.Fatalf("override:\n%s", override)
	}
	// Disabling again changes nothing.
	if _, err := c.SetEnabled("https://example.org/nonfree", false); err != nil {
		t.Fatal(err)
	}
	if again, _ := os.ReadFile(filepath.Join(c.Confdir, "00-repository-main.conf")); string(again) != want {
		t.Fatal("second disable changed the file")
	}
	// Enabled again, the copy says what the system file says and goes.
	if _, err := c.SetEnabled("main#2", true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(c.Confdir, "00-repository-main.conf")); !os.IsNotExist(err) {
		t.Fatalf("the copy stayed: %v", err)
	}
	if got := names(t, c); got != "main main#2" {
		t.Fatalf("after enable: %q", got)
	}
}

func TestRemove(t *testing.T) {
	c := conf(t)
	if _, err := c.Remove("main"); err == nil {
		t.Fatal("removed a repository of a system file")
	}
	c.SetEnabled("main", false)
	if _, err := c.Remove("main"); err == nil {
		t.Fatal("removed a repository of a changed system file")
	}
	if err := c.Add("local", "/srv/local", 50); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(c.Confdir, "50-repository-local.conf")
	// A file with more than the repository keeps the rest.
	os.WriteFile(file, []byte("repository=/srv/local\nsyslog=false\n"), 0o644)
	if _, err := c.Remove("/srv/local"); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(file); string(data) != "syslog=false\n" {
		t.Fatalf("rest of the file: %q", data)
	}
	// One with only the repository goes.
	os.WriteFile(file, []byte("repository=/srv/local\n"), 0o644)
	if _, err := c.Remove("local"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatalf("the file stayed: %v", err)
	}
	if _, err := c.Remove("local"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("removing what is not there: %v", err)
	}
}

func TestSetPriority(t *testing.T) {
	c := conf(t)
	c.Add("a", "/srv/a", 50)
	c.Add("b", "/srv/b", 60)
	if _, err := c.SetPriority("b", 10); err != nil {
		t.Fatal(err)
	}
	if got := names(t, c); got != "b a main main#2" {
		t.Fatalf("after moving b: %q", got)
	}
	if _, err := os.Stat(filepath.Join(c.Confdir, "60-repository-b.conf")); !os.IsNotExist(err) {
		t.Fatal("the old file of b stayed")
	}
	// Out of a system file: the line there becomes a comment in a
	// copy, the repository is listed once, and stays disabled if it was.
	c.SetEnabled("main#2", false)
	r, err := c.SetPriority("main#2", 5)
	if err != nil {
		t.Fatal(err)
	}
	if r.Name != "main-2" || r.System {
		t.Fatalf("moved repository: %+v", r)
	}
	if got := names(t, c); got != "main (main-2) b a" {
		t.Fatalf("after moving main#2: %q", got)
	}
	repos, _ := c.List()
	n := 0
	for _, r := range repos {
		if r.URL == "https://example.org/nonfree" {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("the moved repository is listed %d times", n)
	}
	if _, err := c.SetPriority("a", 10); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SetPriority("nothing", 10); !errors.Is(err, ErrNotFound) {
		t.Fatalf("moving what is not there: %v", err)
	}
}

// What XBPS reads as a repository line and what this package reads
// have to be the same lines.
func TestRepoLine(t *testing.T) {
	for _, c := range []struct {
		line     string
		url      string
		disabled bool
		ok       bool
	}{
		{"repository=https://e.org/x", "https://e.org/x", false, true},
		{"  repository = /srv/x  ", "/srv/x", false, true},
		{"#slxbps-disabled repository=/srv/x", "/srv/x", true, true},
		{"# repository=/srv/x", "", false, false},
		{"#slxbps-moved repository=/srv/x", "", false, false},
		{"repository=", "", false, false},
		{"repositories=/srv/x", "", false, false},
		{"repo=/srv/x", "/srv/x", false, true}, // XBPS takes the abbreviation
		{"#slxbps-disabled repo = /srv/x", "/srv/x", true, true},
		{"rootdir=/srv/x", "", false, false},
		{"syslog=false", "", false, false},
		{"", "", false, false},
	} {
		url, disabled, ok := repoLine(c.line)
		if url != c.url || disabled != c.disabled || ok != c.ok {
			t.Errorf("repoLine(%q) = %q, %v, %v", c.line, url, disabled, ok)
		}
	}
}
