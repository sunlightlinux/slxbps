package repoconf

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/xbps"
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
	// The URL of a disabled repository can be given another name:
	// that is how a repository of a system file gets another place.
	if _, err := c.SetEnabled(false, "main"); err != nil {
		t.Fatal(err)
	}
	if err := c.Add("mine", "https://example.org/current", 10); err != nil {
		t.Fatalf("the URL of a disabled repository: %v", err)
	}
	// The URL now means the one in use; the other has its name.
	if r, err := c.Find("https://example.org/current"); err != nil || r.Name != "mine" {
		t.Fatalf("by URL: %v, %v", r.Name, err)
	}
	if rs, err := c.SetEnabled(false, "https://example.org/current"); err != nil || rs[0].Name != "mine" {
		t.Fatalf("disabled by URL: %v, %v", rs, err)
	}
	// With both disabled the URL singles out neither.
	if _, err := c.Find("https://example.org/current"); err == nil || !strings.Contains(err.Error(), "several repositories have that URL (main, mine)") {
		t.Fatalf("ambiguous URL: %v", err)
	}
	if _, err := c.Remove("https://example.org/current"); err == nil {
		t.Fatal("removed by an ambiguous URL")
	}
	// One URL is in use through one repository: the second cannot be
	// enabled beside the first.
	if _, err := c.SetEnabled(true, "main"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.SetEnabled(true, "mine"); err == nil || !strings.Contains(err.Error(), "repository main has that URL already") {
		t.Fatalf("two enabled with one URL: %v", err)
	}
	if got := names(t, c); !strings.Contains(got, "main") {
		t.Fatalf("list: %q", got)
	}
}

func TestDisableEnableSystemRepo(t *testing.T) {
	c := conf(t)
	sysFile := filepath.Join(c.Sysconfdir, "00-repository-main.conf")
	before, _ := os.ReadFile(sysFile)

	if _, err := c.SetEnabled(false, "main#2"); err != nil {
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
	if _, err := c.SetEnabled(false, "https://example.org/nonfree"); err != nil {
		t.Fatal(err)
	}
	if again, _ := os.ReadFile(filepath.Join(c.Confdir, "00-repository-main.conf")); string(again) != want {
		t.Fatal("second disable changed the file")
	}
	// Enabled again, the copy says what the system file says and goes.
	if _, err := c.SetEnabled(true, "main#2"); err != nil {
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
	c.SetEnabled(false, "main")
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
	// A repository of a system file keeps its place, enabled, disabled
	// or at the number its file already has: nothing is written.
	for _, prio := range []int{0, 5} {
		if _, err := c.SetPriority("main", prio); err == nil {
			t.Fatalf("moved a repository of a system file to %d", prio)
		}
	}
	c.SetEnabled(false, "main#2")
	if _, err := c.SetPriority("main#2", 5); err == nil {
		t.Fatal("moved a repository of a changed system file")
	}
	if got := names(t, c); got != "main (main#2) b a" {
		t.Fatalf("after the refusals: %q", got)
	}
	c.SetEnabled(true, "main#2")
	if ents, _ := os.ReadDir(c.Confdir); len(ents) != 2 {
		t.Fatalf("files in the configuration directory: %v", ents)
	}
	// A name that another repository has is not taken: "x#2" would
	// become "x-2".
	os.WriteFile(filepath.Join(c.Confdir, "70-repository-x.conf"), []byte("repository=/srv/x1\nrepository=/srv/x2\n"), 0o644)
	c.Add("x-2", "/srv/other", 80)
	if _, err := c.SetPriority("x#2", 30); err == nil {
		t.Fatal("two repositories named x-2")
	}
	if r, err := c.SetPriority("a", 20); err != nil || r.Priority != 20 {
		t.Fatalf("moving a: %+v %v", r, err)
	}
	if got := names(t, c); got != "b a x x#2 x-2 main main#2" {
		t.Fatalf("at the end: %q", got)
	}
	if _, err := c.SetPriority("nothing", 10); !errors.Is(err, ErrNotFound) {
		t.Fatalf("moving what is not there: %v", err)
	}
}

// The list is XBPS's own: the same URLs in the same order as a handle
// initialised on the same directories ends up with.
func TestListIsWhatXBPSReads(t *testing.T) {
	c := conf(t)
	c.Add("zz", "/srv/zz", 90)
	c.Add("first", "https://example.org/first", 5)
	c.Add("off", "/srv/off", 1)
	c.SetEnabled(false, "off")
	c.SetEnabled(false, "main")
	os.WriteFile(filepath.Join(c.Confdir, "40-odd.conf"), []byte("  repo = /srv/abbrev  \nrepository=/srv/crlf\r\n# repository=/srv/comment\n"), 0o644)
	os.Mkdir(filepath.Join(c.Confdir, "45-dir.conf"), 0o755)
	h := &xbps.Handle{Rootdir: t.TempDir(), Confdir: c.Confdir, Sysconfdir: c.Sysconfdir}
	if rv := h.Init(); rv != 0 {
		t.Fatal(rv)
	}
	repos, err := c.List()
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range repos {
		if !r.Disabled {
			got = append(got, r.URL)
		}
	}
	if strings.Join(got, "|") != strings.Join(h.Repositories, "|") {
		t.Fatalf("list %q\nxbps %q", got, h.Repositories)
	}
	if len(got) != 5 {
		t.Fatalf("%d repositories: %q", len(got), got)
	}
}

// A file is rewritten with the mode it had, a link where it points,
// and enabling gives back the bytes that were there.
func TestRewriteKeepsTheFile(t *testing.T) {
	c := conf(t)
	os.MkdirAll(c.Confdir, 0o755)
	file := filepath.Join(c.Confdir, "50-repository-priv.conf")
	orig := "repository = https://user:secret@example.org/a\n  repo=https://example.org/b\n"
	os.WriteFile(file, []byte(orig), 0o600)
	if _, err := c.SetEnabled(false, "priv#2"); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(file); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
	if _, err := c.SetEnabled(true, "https://example.org/b"); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(file); string(data) != "repository = https://user:secret@example.org/a\nrepo=https://example.org/b\n" {
		t.Fatalf("after enabling: %q", data)
	}
	// A system file whose line is spelt with blanks: the copy made to
	// disable it goes away when it is enabled.
	os.WriteFile(filepath.Join(c.Sysconfdir, "10-spaced.conf"), []byte("repository = /srv/spaced\n"), 0o644)
	c.SetEnabled(false, "spaced")
	c.SetEnabled(true, "spaced")
	if _, err := os.Stat(filepath.Join(c.Confdir, "10-spaced.conf")); !os.IsNotExist(err) {
		t.Fatalf("the copy stayed: %v", err)
	}
	// Through a symbolic link.
	target := filepath.Join(t.TempDir(), "real.conf")
	os.WriteFile(target, []byte("repository=/srv/linked\n"), 0o644)
	link := filepath.Join(c.Confdir, "60-repository-linked.conf")
	os.Symlink(target, link)
	if _, err := c.SetEnabled(false, "linked"); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Lstat(link); st.Mode()&os.ModeSymlink == 0 {
		t.Fatal("the link was replaced")
	}
	if data, _ := os.ReadFile(target); string(data) != "#slxbps-disabled repository=/srv/linked\n" {
		t.Fatalf("the target: %q", data)
	}
}

// add-repo does not replace a file that is there, with or without a
// repository in it, and does not hide a system file.
func TestAddKeepsFiles(t *testing.T) {
	c := conf(t)
	os.MkdirAll(c.Confdir, 0o755)
	file := filepath.Join(c.Confdir, "50-repository-x.conf")
	os.WriteFile(file, []byte("ignorepkg=foo\n"), 0o644)
	os.WriteFile(filepath.Join(c.Sysconfdir, "50-repository-y.conf"), []byte("syslog=false\n"), 0o644)
	for _, name := range []string{"x", "y"} {
		if err := c.Add(name, "/srv/"+name, 50); err == nil {
			t.Errorf("add %s replaced or hid a file", name)
		}
	}
	if data, _ := os.ReadFile(file); string(data) != "ignorepkg=foo\n" {
		t.Fatalf("the file: %q", data)
	}
	for _, u := range []string{"https://", "http://", "ftp://"} {
		if ValidURL(u) {
			t.Errorf("%s taken for a URL", u)
		}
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
		{"repo=/srv/x", "/srv/x", false, true},           // XBPS takes the abbreviation
		{"repository=/srv/x\r", "/srv/x\r", false, true}, // and the carriage return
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

// A file of the configuration that is a link out of the root
// directory is not written through; a new file with a password in its
// URL is its owner's alone.
func TestWriteStaysInRoot(t *testing.T) {
	c := conf(t)
	c.Rootdir = filepath.Dir(c.Confdir)
	os.MkdirAll(c.Confdir, 0o755)
	host := filepath.Join(t.TempDir(), "00-repository-main.conf")
	os.WriteFile(host, []byte("repository=https://host.example.org/\n"), 0o644)
	os.Symlink(host, filepath.Join(c.Confdir, "10-repository-x.conf"))
	if _, err := c.SetEnabled(false, "x"); err == nil || !strings.Contains(err.Error(), "is a link out of the root directory") {
		t.Errorf("disable through a link out: %v", err)
	}
	if b, _ := os.ReadFile(host); string(b) != "repository=https://host.example.org/\n" {
		t.Errorf("the file out of the root is %q", b)
	}
	// In the root, a link is written through, as before.
	in := filepath.Join(c.Rootdir, "kept.conf")
	os.WriteFile(in, []byte("repository=https://in.example.org/\n"), 0o644)
	os.Symlink(in, filepath.Join(c.Confdir, "20-repository-y.conf"))
	if _, err := c.SetEnabled(false, "y"); err != nil {
		t.Errorf("disable through a link in: %v", err)
	}
	if b, _ := os.ReadFile(in); !strings.HasPrefix(string(b), "#") {
		t.Errorf("the file in the root is %q", b)
	}

	if err := c.Add("secret", "https://me:pw@example.org/r", 30); err != nil {
		t.Fatal(err)
	}
	if err := c.Add("open", "https://example.org/open", 40); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]os.FileMode{"30-repository-secret.conf": 0o600, "40-repository-open.conf": 0o644} {
		if fi, err := os.Stat(filepath.Join(c.Confdir, name)); err != nil || fi.Mode().Perm() != want {
			t.Errorf("%s: %v, %v", name, fi.Mode(), err)
		}
	}
	// The configuration directory under the root directory a link to
	// the host's: neither a file there nor a new one is written.
	host2 := t.TempDir()
	os.WriteFile(filepath.Join(host2, "10-repository-w.conf"), []byte("repository=https://w.example.org/\n"), 0o644)
	lr := t.TempDir()
	os.MkdirAll(filepath.Join(lr, "etc"), 0o755)
	os.Symlink(host2, filepath.Join(lr, "etc/xbps.d"))
	linked := Conf{Rootdir: lr, Confdir: filepath.Join(lr, "etc/xbps.d"), Sysconfdir: c.Sysconfdir}
	if _, err := linked.SetEnabled(false, "w"); err == nil || !strings.Contains(err.Error(), "is a link out of the root directory") {
		t.Errorf("disable through a directory link out: %v", err)
	}
	if err := linked.Add("v", "https://v.example.org/", 20); err == nil || !strings.Contains(err.Error(), "is a link out of the root directory") {
		t.Errorf("add through a directory link out: %v", err)
	}
	if ents, _ := os.ReadDir(host2); len(ents) != 1 {
		t.Errorf("the host's directory has %v", ents)
	}
	if b, _ := os.ReadFile(filepath.Join(host2, "10-repository-w.conf")); string(b) != "repository=https://w.example.org/\n" {
		t.Errorf("the host's file is %q", b)
	}

	// A configuration directory out of the root directory (-C) is
	// written in, its links followed, as the one who named it wants.
	out := conf(t)
	out.Rootdir = t.TempDir()
	if err := out.Add("z", "https://example.org/z", 50); err != nil {
		t.Fatal(err)
	}
	if _, err := out.SetEnabled(false, "z"); err != nil {
		t.Errorf("-C out of the root: %v", err)
	}
	os.Symlink(host, filepath.Join(out.Confdir, "60-repository-h.conf"))
	if _, err := out.SetEnabled(false, "h"); err != nil {
		t.Errorf("-C out of the root, through a link: %v", err)
	}
}

// A file that not everybody may read says something about its URL,
// a token in a query say: the line that moves to a file of its own, and
// the copy of a system file, are as closed as where they come from.
func TestNewFileKeepsTheMode(t *testing.T) {
	c := conf(t)
	os.MkdirAll(c.Confdir, 0o755)
	os.WriteFile(filepath.Join(c.Confdir, "50-repository-t.conf"), []byte("repository=https://example.org/r?token=s3cret\n"), 0o600)
	if _, err := c.SetPriority("t", 10); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(c.Sysconfdir, "20-sys.conf"), []byte("repository=https://example.org/s?token=s3cret\n"), 0o600)
	if _, err := c.SetEnabled(false, "sys"); err != nil {
		t.Fatal(err)
	}
	// One that everybody reads stays so.
	c.Add("open", "/srv/open", 50)
	if _, err := c.SetPriority("open", 20); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]os.FileMode{"10-repository-t.conf": 0o600, "20-sys.conf": 0o600, "20-repository-open.conf": 0o644} {
		fi, err := os.Stat(filepath.Join(c.Confdir, name))
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != want {
			t.Errorf("%s: mode %v, want %v", name, fi.Mode().Perm(), want)
		}
	}
}

// A token is given as the user alone too ("https://TOKEN@host/").
func TestTokenURLMode(t *testing.T) {
	c := conf(t)
	if err := c.Add("tok", "https://s3cret@example.org/r", 30); err != nil {
		t.Fatal(err)
	}
	if err := c.Add("at", "https://example.org/r@2", 40); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]os.FileMode{"30-repository-tok.conf": 0o600, "40-repository-at.conf": 0o644} {
		fi, err := os.Stat(filepath.Join(c.Confdir, name))
		if err != nil {
			t.Fatal(err)
		}
		if fi.Mode().Perm() != want {
			t.Errorf("%s: mode %v, want %v", name, fi.Mode().Perm(), want)
		}
	}
}

// The refusal to write out of the root directory comes before anything
// is made there.
func TestNoDirectoryOutOfRoot(t *testing.T) {
	r, host := t.TempDir(), t.TempDir()
	os.Symlink(host, filepath.Join(r, "etc"))
	c := Conf{Rootdir: r, Confdir: filepath.Join(r, "etc/xbps.d")}
	if err := c.Add("v", "https://v.example.org/", 20); err == nil || !strings.Contains(err.Error(), "is a link out of the root directory") {
		t.Errorf("add: %v", err)
	}
	if ents, _ := os.ReadDir(host); len(ents) != 0 {
		t.Errorf("made out of the root directory: %v", ents)
	}
}

// A rewritten file keeps its group, as its mode: 0640 for a group is
// nothing without it.
func TestRewriteKeepsTheGroup(t *testing.T) {
	groups, _ := os.Getgroups()
	gid := -1
	for _, g := range groups {
		if g != os.Getegid() {
			gid = g
		}
	}
	if gid < 0 && os.Geteuid() == 0 {
		gid = 1 // root gives a file any group, if its namespace has it
	}
	if gid < 0 {
		t.Skip("this user has one group")
	}
	c := conf(t)
	os.MkdirAll(c.Confdir, 0o755)
	file := filepath.Join(c.Confdir, "50-repository-g.conf")
	os.WriteFile(file, []byte("repository=https://user:secret@example.org/a\n"), 0o640)
	if err := os.Chown(file, -1, gid); err != nil {
		t.Skip(err)
	}
	os.Chmod(file, 0o640) // whatever the umask is
	if _, err := c.SetEnabled(false, "g"); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if got := int(fi.Sys().(*syscall.Stat_t).Gid); got != gid || fi.Mode().Perm() != 0o640 {
		t.Errorf("group %d mode %v, want %d and 0640", got, fi.Mode().Perm(), gid)
	}
}

// Two lines of a file may have one URL: the name with its number says
// which, and that one is changed, not the first that has the URL.
func TestSameURLTwice(t *testing.T) {
	d := t.TempDir()
	c := Conf{Confdir: filepath.Join(d, "etc"), Sysconfdir: filepath.Join(d, "share")}
	os.MkdirAll(c.Confdir, 0o755)
	file := filepath.Join(c.Confdir, "10-repository-x.conf")
	read := func() string {
		b, _ := os.ReadFile(file)
		return string(b)
	}
	os.WriteFile(file, []byte("repository=/srv/a\n# the mirror\nrepository=/srv/a\nrepository=/srv/b\n"), 0o644)
	if _, err := c.SetEnabled(false, "x#2"); err != nil || read() != "repository=/srv/a\n# the mirror\n#slxbps-disabled repository=/srv/a\nrepository=/srv/b\n" {
		t.Errorf("disable x#2: %v, %q", err, read())
	}
	os.WriteFile(file, []byte("repository=/srv/a\n# the mirror\nrepository=/srv/a\nrepository=/srv/b\n"), 0o644)
	if _, err := c.Remove("x#2"); err != nil || read() != "repository=/srv/a\n# the mirror\nrepository=/srv/b\n" {
		t.Errorf("remove x#2: %v, %q", err, read())
	}
	// Both disabled: the second is enabled by its name.
	os.WriteFile(file, []byte("#slxbps-disabled repository=/srv/a\n#slxbps-disabled repository=/srv/a\n"), 0o644)
	if _, err := c.SetEnabled(true, "x#2"); err != nil || read() != "#slxbps-disabled repository=/srv/a\nrepository=/srv/a\n" {
		t.Errorf("enable x#2: %v, %q", err, read())
	}
}

// A hidden file is none of the configuration files of XBPS.
func TestListLeavesHiddenFiles(t *testing.T) {
	c := conf(t)
	if err := os.WriteFile(filepath.Join(c.Sysconfdir, ".old.conf"), []byte("repository=/srv/old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := names(t, c); got != "main main#2" {
		t.Errorf("repositories %q, want %q", got, "main main#2")
	}
}
