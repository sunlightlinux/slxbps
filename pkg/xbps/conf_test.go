package xbps

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func initRoot(t *testing.T, root string) *Handle {
	t.Helper()
	t.Setenv("XBPS_ARCH", "")
	t.Setenv("XBPS_TARGET_ARCH", "")
	h := &Handle{Rootdir: root}
	if rv := h.Init(); rv != 0 {
		t.Fatalf("Init: %v", rv)
	}
	return h
}

func TestConfDirectories(t *testing.T) {
	root := t.TempDir()
	h := initRoot(t, root)
	for got, want := range map[string]string{
		h.Confdir:    root + "/etc/xbps.d",
		h.Sysconfdir: root + "/usr/share/xbps.d",
		h.Metadir:    root + "/var/db/xbps",
		h.Cachedir:   root + "/var/cache/xbps",
	} {
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
	if h.NativeArch == "" {
		t.Error("native architecture not taken from uname")
	}
}

func TestConfOptions(t *testing.T) {
	root := t.TempDir()
	write(t, root+"/etc/xbps.d/10-main.conf", strings.Join([]string{
		"# comment",
		"",
		"  architecture \t=  myarch  \t",
		"repository=https://example.org/current",
		"repository = https://example.org/current", // duplicate
		"repository=/local/repo",
		"virtualpkg=awk:gawk",
		"virtualpkg=java-runtime-17.0_1:openjdk17",
		"virtualpkg=broken",
		"ignorepkg=linux-firmware",
		"noextract=/usr/share/doc/*",
		"noextract=",
		"preserve=/etc/keep",
		"bestmatching=TRUE",
		"keepconf=true",
		"staging=true",
		"syslog=false",
		"cachedir=cache",
		"nosuchkey=1",
		"no equals sign",
		"include=inc/*.cf",
	}, "\n")) // no trailing newline on purpose
	write(t, root+"/etc/xbps.d/inc/a.cf", "repository=/from/include\ninclude=nested/*.cf\n")
	write(t, root+"/etc/xbps.d/inc/nested/b.cf", "repository=/from/nested\n")
	// Same file name in the system directory is masked; another is read.
	write(t, root+"/usr/share/xbps.d/10-main.conf", "repository=/masked\n")
	write(t, root+"/usr/share/xbps.d/00-sys.conf", "repository=/from/system\n")

	h := initRoot(t, root)
	if h.NativeArch != "myarch" {
		t.Errorf("architecture = %q", h.NativeArch)
	}
	want := "https://example.org/current /local/repo /from/include /from/system"
	if got := strings.Join(h.Repositories, " "); got != want {
		t.Errorf("repositories = %q, want %q", got, want)
	}
	if got := h.vpkgUserConf("awk"); got != "gawk" {
		t.Errorf("virtualpkg awk -> %q", got)
	}
	if got := h.vpkgUserConf("java-runtime>=11"); got != "openjdk17" {
		t.Errorf("virtualpkg java-runtime>=11 -> %q", got)
	}
	if got := h.vpkgUserConf("java-runtime>=21"); got != "" {
		t.Errorf("virtualpkg java-runtime>=21 -> %q, want none", got)
	}
	if !h.IsIgnored("linux-firmware") || !h.IsIgnored("linux-firmware-1_1") || h.IsIgnored("linux") {
		t.Error("ignorepkg")
	}
	if got := h.Noextract.Strings(); len(got) != 1 || got[0] != "/usr/share/doc/*" {
		t.Errorf("noextract = %q", got)
	}
	if got := h.PreservedFiles.Strings(); len(got) != 1 || got[0] != "/etc/keep" {
		t.Errorf("preserve = %q", got)
	}
	for name, bit := range map[string]Flags{
		"bestmatching": FlagBestmatch, "keepconf": FlagKeepConfig,
		"staging": FlagUseStage, "syslog=false": FlagDisableSyslog,
	} {
		if h.Flags&bit == 0 {
			t.Errorf("%s not applied", name)
		}
	}
	if h.Cachedir != root+"/cache" {
		t.Errorf("relative cachedir = %q", h.Cachedir)
	}
}

// Upstream looks keys up with a prefix comparison, so abbreviations
// work. Pinned because configuration in the wild may use them.
func TestConfKeyPrefix(t *testing.T) {
	for in, want := range map[string]confKey{
		"architecture": keyArchitecture, "arch": keyArchitecture,
		"repo": keyRepository, "repository": keyRepository,
		"virtualpkg": keyVirtualpkg, "v": keyVirtualpkg,
		"repositories": keyError, "x": keyError,
	} {
		if got := lookupConfKey(in); got != want {
			t.Errorf("lookupConfKey(%q) = %d, want %d", in, got, want)
		}
	}
}

func TestIgnoreConfRepos(t *testing.T) {
	root := t.TempDir()
	write(t, root+"/etc/xbps.d/a.conf", "repository=/conf\n")
	t.Setenv("XBPS_ARCH", "")
	h := &Handle{Rootdir: root, Flags: FlagIgnoreConfRepos}
	h.RepoStore("/cmdline")
	if rv := h.Init(); rv != 0 {
		t.Fatal(rv)
	}
	if got := strings.Join(h.Repositories, " "); got != "/cmdline" {
		t.Errorf("repositories = %q", got)
	}
}

func TestRemoteRepoString(t *testing.T) {
	for in, want := range map[string]string{
		"http://nocturno.local:8080/repo/x86_64":     "http___nocturno_local_8080_repo_x86_64",
		"https://repo-ci.voidlinux.org//current":     "https___repo-ci_voidlinux_org__current",
		"https://repo-default.voidlinux.org/current": "https___repo-default_voidlinux_org_current",
		"https://user:pw@host/a b":                   "https___host_a%20b",
		"https://host":                               "https___host_",
		// An address in brackets, as libfetch built with INET6
		// takes it, and its port, an int of C.
		"http://[::1]:8080/repo":             "http_____1_8080_repo",
		"http://u@[fe80::1]":                 "http___fe80__1_",
		"http://[a]b/c":                      "http___[a]b_c",
		"http://\xff.h/x":                    "http___\xff_h_x",
		"http://h:99999999999/x":             "http___h_1215752191_x",
		"http://" + strings.Repeat("h", 300): "http___" + strings.Repeat("h", 255) + "_",
	} {
		if got, ok := RemoteRepoString(in); !ok || got != want {
			t.Errorf("RemoteRepoString(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"/local/path", "gopher://x/y", "http://host:port/x"} {
		if got, ok := RemoteRepoString(in); ok {
			t.Errorf("RemoteRepoString(%q) = %q, want failure", in, got)
		}
	}
}

func TestHumanizeNumber(t *testing.T) {
	for n, want := range map[int64]string{
		0: "0B", 512: "512B", 9999: "9999B", 10000: "9.8KB", 1024 * 1024: "1024KB",
		5 * 1024 * 1024: "5120KB", 12345678: "12MB", 1 << 30: "1024MB", 1 << 40: "1024GB",
	} {
		if got := HumanizeNumber(n); got != want {
			t.Errorf("HumanizeNumber(%d) = %q, want %q", n, got, want)
		}
	}
}

// struct xbps_handle has 64 bytes for the architecture and 512 for a
// directory.
func TestInitValueTooLong(t *testing.T) {
	t.Setenv("XBPS_TARGET_ARCH", "")
	long := func(n int) string { return "/" + strings.Repeat("a", n-1) }
	for _, c := range []struct {
		env, conf string
		want      syscall.Errno
	}{
		{long(63), "", 0},
		{long(64), "", syscall.ENOBUFS},
		{"", "architecture=" + long(63), 0},
		{"", "architecture=" + long(64), syscall.ENOMEM},
		{"", "cachedir=" + long(511), 0},
		{"", "cachedir=" + long(512), syscall.ENOMEM},
		{"", "rootdir=" + long(512), syscall.ENOMEM},
		// The rest of the file is read all the same.
		{"", "architecture=" + long(64) + "\nstaging=true", syscall.ENOMEM},
		// Not what upstream does: it forgets the error.
		{"", "architecture=" + long(64) + "\nvirtualpkg=a:b", syscall.ENOMEM},
		{"", "cachedir=" + long(512) + "\ninclude=nosuch", syscall.ENOMEM},
	} {
		t.Setenv("XBPS_ARCH", c.env)
		conf := t.TempDir()
		write(t, conf+"/a.conf", c.conf+"\n")
		h := &Handle{Rootdir: t.TempDir(), Confdir: conf}
		if rv := h.Init(); rv != c.want {
			t.Errorf("Init with XBPS_ARCH=%q and %q = %v, want %v", c.env, c.conf, rv, c.want)
		}
	}
}

// The directories made of the root directory have to fit too: the
// longest of them, "/usr/share/xbps.d", has 17 characters.
func TestInitDirTooLong(t *testing.T) {
	t.Setenv("XBPS_ARCH", "")
	t.Setenv("XBPS_TARGET_ARCH", "")
	t.Chdir("/tmp")
	rel := func(n int) string { return strings.Repeat("a", n) }
	abs := func(n int) string { return "/" + rel(n-1) }
	for _, c := range []struct {
		what string
		h    Handle
		want syscall.Errno
	}{
		{"root 494", Handle{Rootdir: abs(494)}, 0},
		{"root 495", Handle{Rootdir: abs(495)}, syscall.ENOBUFS},
		{"root 600", Handle{Rootdir: abs(600)}, syscall.ENOBUFS},
		{"relative root 489", Handle{Rootdir: rel(489)}, 0},
		{"relative root 490", Handle{Rootdir: rel(490)}, syscall.ENOBUFS},
		{"conf 511", Handle{Confdir: abs(511)}, 0},
		{"conf 512", Handle{Confdir: abs(512)}, syscall.ENOBUFS},
		{"relative conf 510", Handle{Confdir: rel(510)}, 0},
		{"relative conf 511", Handle{Confdir: rel(511)}, syscall.ENOBUFS},
		{"cache 511", Handle{Cachedir: abs(511)}, 0},
		{"cache 512", Handle{Cachedir: abs(512)}, syscall.ENOBUFS},
	} {
		if rv := c.h.Init(); rv != c.want {
			t.Errorf("%s: Init = %v, want %v", c.what, rv, c.want)
		}
	}
}

// What the xbps-install of Void prints for sizes a repository index
// can give and no package has: from 2^63/100 up the multiplication by
// 100 wraps, and what is printed is cut to six characters. Each value
// is what "need ..." said for that installed_size, taken as uint64.
func TestHumanizeNumberWrapped(t *testing.T) {
	for _, c := range []struct {
		n    uint64
		want string
	}{
		{9223372036854775, "8389TB"},
		{92233720368547757, "82PB"},
		{92233720368547758, "82PB"}, // the last that does not wrap
		{92233720368547759, "922337"},
		{92233720368547800, "922337"},
		{99999999999999999, "999999"},
		{100000000000000000, "100000"},
		{184467440737095516, "0B"},
		{184467440737095517, "1B"},
		{184467440737095600, "84B"},
		{1000000000000000000, "69PB"},
		{4611686018427387904, "0B"},
		{9223372036854775807, "184467"},
		{9223372036854775808, "0B"},
		{9223372036854775809, "-18446"},
		{9300000000000000000, "-10783"},
		{18354510353340993857, "-92233"},
		{18354510353340993858, "-92233"},
		{18446744073709451616, "-98KB"},
		{18446744073709551516, "-100B"},
		{18446744073709551615, "-1B"},
	} {
		if got := HumanizeNumber(int64(c.n)); got != c.want {
			t.Errorf("HumanizeNumber(int64(%d)) = %q, want %q", c.n, got, c.want)
		}
	}
}

// Two virtualpkg= lines for one virtual package: both are kept, and
// for the same name and version the later one names the provider.
// xbps 0.60.7 releases the dictionary of the first there and goes on
// using it (doc/divergences.md).
func TestConfVirtualpkgSetTwice(t *testing.T) {
	h := &Handle{vpkgd: plist.NewDict(), vpkgdConf: plist.NewDict()}
	h.storeVirtualpkg("a.conf", 1, "v2:aa")
	h.storeVirtualpkg("a.conf", 2, "v2-1.0_1:cc")
	h.storeVirtualpkg("b.conf", 1, "v2:bb")
	for _, d := range []*plist.Dict{h.vpkgd, h.vpkgdConf} {
		providers := d.GetDict("v2")
		if got := strings.Join(providers.Keys(), " "); got != "v2-1.0_1 v2-99999_1" {
			t.Errorf("entries of v2: %q, want both versions", got)
		}
		if got := providers.Str("v2-99999_1"); got != "bb" {
			t.Errorf("provider of v2: %q, want bb, the one of the later line", got)
		}
	}
	if got := h.vpkgUserConf("v2"); got != "cc" {
		t.Errorf("vpkgUserConf(v2) = %q, want cc, the first entry in the order of the dictionary", got)
	}
}

// The files are those glob(3) finds: not the hidden ones, and an open
// bracket in include= or preserve= is a character of the name.
func TestConfFilesAsGlob(t *testing.T) {
	root := t.TempDir()
	write(t, root+"/etc/xbps.d/a.conf", "include=[x\ninclude=*.cf\npreserve=/etc/b[\npreserve=/etc/*.keep\n")
	write(t, root+"/etc/xbps.d/.h.conf", "repository=/hidden\n")
	write(t, root+"/etc/xbps.d/.h.cf", "repository=/hidden-include\n")
	write(t, root+"/etc/xbps.d/[x", "repository=/bracket\n")
	write(t, root+"/usr/share/xbps.d/.s.conf", "repository=/hidden-system\n")
	write(t, root+"/etc/f.keep", "")
	write(t, root+"/etc/.h.keep", "")
	h := initRoot(t, root)
	if got := strings.Join(h.Repositories, " "); got != "/bracket" {
		t.Errorf("repositories %q, want %q", got, "/bracket")
	}
	if got, want := strings.Join(h.PreservedFiles.Strings(), " "), "/etc/b[ /etc/f.keep"; got != want {
		t.Errorf("preserved files %q, want %q", got, want)
	}
}

// A relative repository is resolved as realpath(3) does it: ".." behind
// a link is the directory above what the link names.
func TestRepoStoreBehindALink(t *testing.T) {
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"far/sub", "far/repo", "repo"} {
		if err := os.MkdirAll(d+"/"+p, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("far/sub", d+"/l"); err != nil {
		t.Fatal(err)
	}
	t.Chdir(d)
	h := &Handle{}
	h.RepoStore("l/../repo")
	if got, want := strings.Join(h.Repositories, " "), d+"/far/repo"; got != want {
		t.Errorf("repository %q, want %q", got, want)
	}
}
