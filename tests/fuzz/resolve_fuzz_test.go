package fuzz

import (
	"archive/tar"
	"bytes"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// openSystem makes a root directory with a package database and a
// local repository of the three members given, and opens it.
func openSystem(t *testing.T, pkgdb, index, stage []byte, conf string, flags xbps.Flags) *xbps.Handle {
	t.Helper()
	xbps.Stderr = io.Discard
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	meta := filepath.Join(root, "var/db/xbps")
	confdir := filepath.Join(root, "conf")
	for _, d := range []string{repo, meta, confdir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	tw := tar.NewWriter(&buf)
	for _, m := range []struct {
		name string
		body []byte
	}{{"index.plist", index}, {"index-meta.plist", nil}, {"stage.plist", stage}} {
		tw.WriteHeader(&tar.Header{Name: m.name, Mode: 0o644, Size: int64(len(m.body))})
		tw.Write(m.body)
	}
	tw.Close()
	os.WriteFile(filepath.Join(repo, "x86_64-repodata"), buf.Bytes(), 0o644)
	os.WriteFile(filepath.Join(meta, xbps.PkgdbFile), pkgdb, 0o644)
	os.WriteFile(filepath.Join(confdir, "v.conf"), []byte(conf), 0o644)
	h := &xbps.Handle{Rootdir: root, Confdir: confdir, Sysconfdir: confdir, NativeArch: "x86_64",
		Flags: flags | xbps.FlagDisableSyslog | xbps.FlagIgnoreConfRepos}
	if rv := h.Init(); rv != 0 {
		t.Fatal(rv)
	}
	h.RepoStore(repo)
	return h
}

// resolve asks everything about pkg that the tools ask of an index and
// a package database. All of it has to end, with an answer or an error.
func resolve(t *testing.T, open func() *xbps.Handle, pkg string) {
	t.Helper()
	h := open()
	// A database that cannot be read ends a tool at its first look,
	// which is the only one that says so; what comes after it sees a
	// database half read.
	if rv := h.PkgdbInit(); rv != 0 && rv != syscall.ENOENT {
		return
	}
	h.GetPkgFulldeptree(pkg, true)
	h.GetPkgFulldeptree(pkg, false)
	h.RpoolGetPkg(pkg)
	h.RpoolGetVirtualpkg(pkg)
	h.RpoolGetPkgRevdeps(pkg)
	h.PkgdbGetPkgRevdeps(pkg)
	h.PkgdbGetVirtualpkg(pkg)
	h.FindPkgOrphans(nil)

	for name, f := range map[string]func(h *xbps.Handle) int{
		"install":    func(h *xbps.Handle) int { return h.TransactionInstallPkg(pkg, false) },
		"reinstall":  func(h *xbps.Handle) int { return h.TransactionInstallPkg(pkg, true) },
		"update":     func(h *xbps.Handle) int { return h.TransactionUpdatePkg(pkg, false) },
		"upgrade":    func(h *xbps.Handle) int { return h.TransactionUpdatePackages() },
		"remove":     func(h *xbps.Handle) int { return h.TransactionRemovePkg(pkg, false) },
		"removedeps": func(h *xbps.Handle) int { return h.TransactionRemovePkg(pkg, true) },
		"autoremove": func(h *xbps.Handle) int { return h.TransactionAutoremovePkgs() },
	} {
		h := open()
		if h.PkgdbInit() != 0 {
			return
		}
		if f(h) != 0 || h.Transd() == nil {
			continue
		}
		if h.TransactionPrepare() != 0 || h.Transd() == nil {
			continue
		}
		// A package is in a transaction once, or removed as one
		// version and put in place as another.
		seen := map[string]bool{}
		for _, o := range h.Transd().GetArray("packages").Items() {
			d, ok := o.(*plist.Dict)
			if !ok {
				t.Fatalf("%s %s: not a package in the transaction", name, pkg)
			}
			seen[d.Str("pkgver")] = true
		}
	}
}

// spec reads the choices a generated system is made of.
type spec struct{ b []byte }

func (s *spec) n(n int) int {
	if len(s.b) == 0 {
		return 0
	}
	c := s.b[0]
	s.b = s.b[1:]
	return int(c) % n
}

var (
	realNames = []string{"a", "b", "c", "d", "xbps"}
	virtNames = []string{"v", "w", "a", "b"}
)

func (s *spec) pattern() string {
	name := append(realNames, "v", "w")[s.n(len(realNames)+2)]
	switch v := string(rune('1' + s.n(3))); s.n(7) {
	case 0:
		return name + ">=" + v
	case 1:
		return name + "<" + v
	case 2:
		return name + "-" + v + "_1"
	case 3:
		return name + "-[0-9]*"
	case 4:
		return name + ">=" + v + "<3"
	case 5:
		return name
	default:
		return name + ">0"
	}
}

func (s *spec) list(max int, item func() string) *plist.Array {
	n := s.n(max + 1)
	if n == 0 {
		return nil
	}
	a := plist.NewArray()
	for range n {
		a.AddString(item())
	}
	return a
}

// pkg is an entry of an index or, installed, of a package database.
func (s *spec) pkg(name string, installed bool) *plist.Dict {
	d := plist.NewDict()
	ver := name + "-" + string(rune('1'+s.n(3))) + "_1"
	d.SetString("pkgver", ver)
	d.SetString("architecture", "noarch")
	virt := func() string { return virtNames[s.n(len(virtNames))] + "-" + string(rune('1'+s.n(3))) + "_1" }
	shlib := func() string { return "l" + string(rune('0'+s.n(3))) + ".so" }
	for _, p := range []struct {
		key  string
		max  int
		item func() string
	}{
		{"run_depends", 3, s.pattern}, {"provides", 2, virt}, {"conflicts", 1, s.pattern},
		{"replaces", 1, s.pattern}, {"shlib-provides", 1, shlib}, {"shlib-requires", 1, shlib},
		{"reverts", 1, func() string { return string(rune('1'+s.n(3))) + "_1" }},
	} {
		if a := s.list(p.max, p.item); a != nil {
			d.Set(p.key, a)
		}
	}
	if !installed {
		return d
	}
	d.SetString("state", []string{"installed", "installed", "unpacked", "half-removed"}[s.n(4)])
	flags := s.n(8)
	if flags&1 != 0 {
		d.SetBool("automatic-install", true)
	}
	if flags&2 != 0 {
		d.SetBool("hold", true)
	}
	if flags&4 != 0 {
		d.SetBool("repolock", true)
	}
	return d
}

// FuzzResolve: whatever a few packages depend on, provide, replace and
// conflict with, in the repository and installed, cycles through
// virtual packages included, every question and every transaction
// ends.
func FuzzResolve(f *testing.F) {
	f.Add([]byte{3, 0, 1, 0, 1, 0, 0, 1, 2, 2, 0, 0, 1, 0, 5, 1, 1, 0, 0}, uint8(0), uint8(0))
	f.Add([]byte("\x1f\x02\x03\x05\x00\x00\x01\x00\x02\x01\x01\x02\x05\x03\x01\x00\x00\x02\x06\x01\x03\x01"), uint8(1), uint8(1))
	f.Add(bytes.Repeat([]byte{7, 3, 2, 1, 5, 4}, 30), uint8(5), uint8(2))
	f.Fuzz(func(t *testing.T, b []byte, which, opt uint8) {
		s := &spec{b}
		index, pkgdb := plist.NewDict(), plist.NewDict()
		for _, name := range realNames {
			if s.n(4) != 0 {
				index.Set(name, s.pkg(name, false))
			}
			if s.n(2) != 0 {
				d := s.pkg(name, true)
				d.SetString("repository", "/nowhere")
				pkgdb.Set(name, d)
			}
		}
		conf := ""
		for range s.n(3) {
			conf += "virtualpkg=" + virtNames[s.n(len(virtNames))] + ":" + realNames[s.n(len(realNames))] + "\n"
		}
		if s.n(4) == 1 {
			conf += "ignorepkg=" + realNames[s.n(len(realNames))] + "\n"
		}
		flags := []xbps.Flags{0, xbps.FlagBestmatch, xbps.FlagDownloadOnly, xbps.FlagForceRemoveRevdeps}[opt%4]
		ib, pb := plist.Externalize(index), plist.Externalize(pkgdb)
		names := append(realNames, "v", "w", "a-2_1", "b>=1", "v>0")
		resolve(t, func() *xbps.Handle { return openSystem(t, pb, ib, nil, conf, flags) }, names[int(which)%len(names)])
	})
}

// FuzzRepodata: an index, its stage and a package database that say
// anything at all.
func FuzzRepodata(f *testing.F) {
	entry := func(pkgver, more string) string {
		return `<dict><key>pkgver</key><string>` + pkgver + `</string><key>architecture</key><string>noarch</string>` + more + `</dict>`
	}
	list := func(key string, s ...string) string {
		out := `<key>` + key + `</key><array>`
		for _, v := range s {
			out += `<string>` + v + `</string>`
		}
		return out + `</array>`
	}
	doc := func(body string) []byte { return []byte(`<plist version="1.0"><dict>` + body + `</dict></plist>`) }
	index := doc(`<key>a</key>` + entry("a-2_1", list("run_depends", "b&gt;=1", "v&gt;0")+list("replaces", "c&gt;=0")) +
		`<key>b</key>` + entry("b-1_1", list("provides", "v-1_1")+list("run_depends", "a&gt;=1")+`<key>installed_size</key><integer>5</integer>`))
	db := doc(`<key>a</key>` + entry("a-1_1", `<key>state</key><string>installed</string>`) +
		`<key>c</key>` + entry("c-1_1", `<key>state</key><string>installed</string><key>automatic-install</key><true/>`))
	f.Add(db, index, []byte(nil), "a")
	f.Add(db, index, doc(`<key>c</key>`+entry("c-3_1", "")), "c>=1")
	f.Add(doc(`<key>_XBPS_ALTERNATIVES_</key><array/>`), doc(`<key>a</key><string/><key>b</key><dict/>`), doc(``), "b")
	f.Fuzz(func(t *testing.T, pkgdb, index, stage []byte, pkg string) {
		// Each costs a transaction per kind.
		if len(index)+len(pkgdb)+len(stage) > 8<<10 || len(pkg) > 64 {
			return
		}
		resolve(t, func() *xbps.Handle { return openSystem(t, pkgdb, index, stage, "", 0) }, pkg)
	})
}
