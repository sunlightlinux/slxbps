// xbps-checkvers lists the templates of a void-packages tree whose
// version is newer than the one in the repositories or in the installed
// system. Port of bin/xbps-checkvers.
package main

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/internal/ccrash"
	"github.com/sunlightlinux/slxbps/internal/cstdio"
	"github.com/sunlightlinux/slxbps/internal/getopt"
	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// rcv is rcv_t.
type rcv struct {
	fname string
	// format is the output format and what follows it in memory: a
	// format that ends in '%' or '\' makes the C code read on.
	format                                           []byte
	distdir, cachefile                               string
	showAll, manual, installed, removed, showRemoved bool
	env                                              *plist.Dict
	cache                                            *plist.Dict
	templates                                        map[string]bool
	h                                                xbps.Handle
}

func showUsage(prog string, fail bool) {
	fmt.Fprintf(os.Stderr,
		"Usage: %s [OPTIONS] [FILES...]\n\n"+
			"OPTIONS:\n"+
			" -h, --help              Show usage\n"+
			" -C, --config <dir>      Set path to xbps.d\n"+
			" -D, --distdir <dir>     Set (or override) the path to void-packages\n"+
			"                         (defaults to ~/void-packages)\n"+
			" -d, --debug             Enable debug output to stderr\n"+
			" -e, --removed           List packages present in repos, but not in distdir\n"+
			" -f, --format <fmt>      Output format\n"+
			" -I, --installed         Check for outdated packages in rootdir, rather\n"+
			"                         than in the XBPS repositories\n"+
			" -i, --ignore-conf-repos Ignore repositories defined in xbps.d\n"+
			" -m, --manual            Only process listed files\n"+
			" -R, --repository=<url>  Append repository to the head of repository list\n"+
			" -r, --rootdir <dir>     Set root directory (defaults to /)\n"+
			" -s, --show-all          List all packages, in the format 'pkgname repover srcver'\n"+
			"     --staging           Enable use of staged packages\n"+
			"\n  [FILES...]           Extra packages to process with the outdated\n"+
			"                         ones (only processed if missing).\n", prog)
	if fail {
		cstdio.Exit(1)
	}
	cstdio.Exit(0)
}

// fail ends the program as f says.
func fail(f *failure) {
	switch {
	case f.assert != "":
		ccrash.AssertFail("main.c", f.line, "rcv_get_pkgver", f.assert)
	case f.sig == syscall.SIGSEGV:
		ccrash.Segfault()
	}
	fmt.Fprint(os.Stderr, f.msg)
	cstdio.Exit(1)
}

// loadFile is rcv_load_file(): the text of a template, up to its first
// NUL byte. The size is where a seek to the end lands, which is how a
// directory in place of the file reads as an empty one.
func (r *rcv) loadFile(fname string) ([]byte, bool) {
	r.fname = fname
	f, err := os.Open(fname)
	if err != nil {
		if !r.manual {
			xbps.Errorf("FileError: can't open '%s': %s\n", fname, xbps.Strerror(xbps.Errno(err)))
		}
		return nil, false
	}
	defer f.Close()
	size, err := f.Seek(0, io.SeekEnd)
	if err != nil {
		size = 0
	}
	f.Seek(0, io.SeekStart)
	if size >= 1<<47 {
		// What some filesystems answer for a directory; calloc()
		// cannot give that much.
		xbps.Errorf("MemError: can't allocate memory: %s\n", xbps.Strerror(syscall.ENOMEM))
		return nil, false
	}
	buf, _ := io.ReadAll(io.LimitReader(f, size))
	return cstr(buf), true
}

// popen runs a $(command) of a template as popen(3) and the loop after
// it do: by the shell, in srcpkgs, reading up to the first newline.
func popen(cmd string) ([]byte, bool) {
	c := exec.Command("/bin/sh", "-c", "--", cmd)
	c.Args[0] = "sh"
	c.Stdin = os.Stdin
	c.Stderr = os.Stderr
	out, err := c.StdoutPipe()
	if err != nil {
		return nil, false
	}
	if err := c.Start(); err != nil {
		return nil, false
	}
	line, _ := bufio.NewReader(out).ReadBytes('\n')
	line = bytes.TrimSuffix(line, []byte("\n"))
	line = bytes.ReplaceAll(line, []byte{0}, nil)
	out.Close()
	return line, c.Wait() == nil
}

// mtimeData is the st_mtim of a file as the cache stores it: the bytes
// of the struct timespec.
func mtimeData(st *syscall.Stat_t) plist.Data {
	var b bytes.Buffer
	binary.Write(&b, binary.NativeEndian, st.Mtim)
	return plist.Data(b.Bytes())
}

// processFile is rcv_process_file(): read the three variables of a
// template, from the cache when the file is as old as its entry, and
// check them.
func (r *rcv) processFile(fname string) {
	var st syscall.Stat_t
	if syscall.Stat(fname, &st) != nil {
		return
	}
	mtime := mtimeData(&st)

	obj := r.cache.Get(fname)
	d, _ := obj.(*plist.Dict)
	if cached, ok := d.Get("mtime").(plist.Data); ok && bytes.Equal(cached, mtime) {
		r.env = d
		r.fname = fname
	} else {
		buf, ok := r.loadFile(fname)
		if !ok {
			return
		}
		r.env = plist.NewDict()
		t := &template{fname: fname, buf: buf, env: r.env, sh: popen,
			dbg: func(key, val string) { xbps.Dbgf("%s: %s %s\n", fname, key, val) }}
		if f := t.getPkgver(); f != nil {
			fail(f)
		}
		pkgname, ok1 := r.env.GetString("pkgname")
		version, ok2 := r.env.GetString("version")
		revision, ok3 := r.env.GetString("revision")
		if !ok1 || !ok2 || !ok3 {
			xbps.Errorf("'%s': missing required variable (pkgname, version or revision)!", fname)
			cstdio.Exit(1)
		}
		if obj == nil {
			d = plist.NewDict()
			dictSet(r.cache, fname, d)
		}
		// As upstream: an entry that is brought up to date keeps the
		// "reverts" of the older template when the new one has none.
		d.SetString("pkgname", pkgname)
		d.SetString("version", version)
		d.SetString("revision", revision)
		if reverts, ok := r.env.GetString("reverts"); ok {
			d.SetString("reverts", reverts)
		}
		d.Set("mtime", mtime)
	}
	r.checkVersion()
	r.env = nil
}

// printf is rcv_printf(): one line in the format of -f. A backslash is
// printed together with the character after it, which is then printed
// once more; only before a real newline or tab does it vanish.
func (r *rcv) printf(pkgname, repover, srcver, repourl string) {
	f := r.format
	w := cstdio.Out
	putc := func(c byte) { w.Write([]byte{c}) }
	for i := 0; at(f, i) != 0; i++ {
		if f[i] == '\\' {
			i++
			switch c := at(f, i); c {
			case '\n', '\t', 0:
				putc(c)
			default:
				putc('\\')
				putc(c)
			}
		}
		if at(f, i) != '%' {
			putc(at(f, i))
			continue
		}
		i++
		switch at(f, i) {
		case '%':
			putc('%')
		case 'n':
			io.WriteString(w, pkgname)
		case 'r':
			io.WriteString(w, repover)
		case 'R':
			io.WriteString(w, repourl)
		case 's':
			io.WriteString(w, srcver)
		case 't':
			name, _, _ := strings.Cut(r.fname, "/")
			io.WriteString(w, name)
		}
	}
	putc('\n')
}

// checkVersion is rcv_check_version(): compare the version of the
// template with that of the binary package named after its directory,
// and print the line if the options ask for it.
func (r *rcv) checkVersion() {
	pkgname, ok1 := r.env.GetString("pkgname")
	version, ok2 := r.env.GetString("version")
	revision, ok3 := r.env.GetString("revision")
	if !ok1 || !ok2 || !ok3 {
		xbps.Errorf("couldn't get pkgname, version, and/or revision\n")
		cstdio.Exit(1)
	}
	reverts, hasReverts := r.env.GetString("reverts")

	srcver := "?"
	if !r.removed {
		srcver = version + "_" + revision
	}
	if len(srcver) >= 8192 { // BUFSIZ
		xbps.Errorf("failed to write version")
		cstdio.Exit(1)
	}

	// Check against binpkg's pkgname, not pkgname from template.
	binpkgname, _, _ := strings.Cut(r.fname, "/")

	var pkgd *plist.Dict
	repourl, hasURL := "", false
	if r.installed {
		pkgd = r.h.PkgdbGetPkg(binpkgname)
	} else {
		pkgd, _ = r.h.RpoolGetPkg(binpkgname)
		repourl, hasURL = pkgd.GetString("repository")
	}
	repover, hasVer := pkgd.GetString("pkgver")
	if hasVer {
		// The version is what follows the directory's name and one
		// more character. A directory named like a pattern finds a
		// package too and cuts its pkgver somewhere else; past its
		// end the C code reads what is not its to read.
		if n := len(binpkgname) + 1; n <= len(repover) {
			repover = repover[n:]
		} else {
			repover = ""
		}
	}

	switch {
	case !hasVer && r.manual:
	case r.showAll:
	case r.showRemoved && r.removed:
	case r.showRemoved && !r.removed:
		return
	case hasVer && (xbps.Cmpver(repover, srcver) < 0 || hasReverts && checkReverts(repover, reverts)):
	default:
		return
	}
	if !hasVer {
		repover = "?"
	}
	if !hasURL {
		repourl = "?"
	}
	r.printf(pkgname, repover, srcver, repourl)
}

// processDir is rcv_process_dir(): every entry of srcpkgs, in the
// order the directory gives them. Without -I a symbolic link, which is
// what a subpackage is, is left out.
func (r *rcv) processDir() {
	fail := func(err error) {
		xbps.Errorf("while processing dir '%s/srcpkgs': %s\n", r.distdir, xbps.Strerror(xbps.Errno(err)))
		cstdio.Exit(1)
	}
	dir, err := os.Open(".")
	if err != nil {
		fail(err)
	}
	names, err := dir.Readdirnames(-1)
	dir.Close()
	if err != nil {
		fail(err)
	}
	for _, name := range names {
		var st syscall.Stat_t
		if err := syscall.Lstat(name, &st); err != nil {
			fail(err)
		}
		if r.showRemoved && len(name) <= pdkMaxKey {
			r.templates[name] = true
		}
		if st.Mode&syscall.S_IFMT == syscall.S_IFLNK && !r.installed {
			continue
		}
		r.processFile(name + "/template")
	}
}

// templateRemoved is template_removed_cb(): a package of the
// repositories or of the system with no directory in srcpkgs, the one
// of the package it is the -32bit or -dbg of included.
func (r *rcv) templateRemoved(key string) {
	pkgname := key
	if i := strings.LastIndexByte(key, '-'); i >= 0 && (key[i:] == "-32bit" || key[i:] == "-dbg") {
		pkgname = key[:i]
	}
	if r.templates[pkgname] {
		return
	}
	r.removed = true
	r.env = plist.NewDict()
	r.env.SetString("pkgname", key)
	r.env.SetString("version", "-")
	r.env.SetString("revision", "-")
	r.fname = key
	r.checkVersion()
	r.removed = false
	r.env = nil
}

func main() {
	ccrash.LikeC()
	prog := os.Args[0]
	p := getopt.New(os.Args, "hC:D:def:iImR:r:sV", []getopt.Option{
		{Name: "help", Val: 'h'},
		{Name: "config", HasArg: true, Val: 'C'},
		{Name: "distdir", HasArg: true, Val: 'D'},
		{Name: "removed", Val: 'e'},
		{Name: "debug", Val: 'd'},
		{Name: "format", HasArg: true, Val: 'f'},
		{Name: "installed", Val: 'I'},
		{Name: "ignore-conf-repos", Val: 'i'},
		{Name: "manual", Val: 'm'},
		{Name: "repository", HasArg: true, Val: 'R'},
		{Name: "rootdir", HasArg: true, Val: 'r'},
		{Name: "show-all", Val: 's'},
		{Name: "version", Val: 'V'},
		{Name: "staging", Val: 1},
	})
	r := &rcv{format: []byte("%n %r %s %t %R"), templates: map[string]bool{}}
	distdir, hasDistdir := "", false
	for {
		c, arg := p.Next()
		if c == -1 {
			break
		}
		switch c {
		case 'h':
			showUsage(prog, false)
		case 'C':
			r.h.Confdir = arg
		case 'D':
			distdir, hasDistdir = arg, true
		case 'd':
			r.h.Flags |= xbps.FlagDebug
		case 'e':
			r.showRemoved = true
		case 'f':
			// The strings of argv lie one after the other in
			// memory, those of the environment after them.
			mem := append([]string{arg}, p.Rest()...)
			mem = append(mem, os.Environ()...)
			r.format = []byte(strings.Join(mem, "\x00"))
		case 'i':
			r.h.Flags |= xbps.FlagIgnoreConfRepos
		case 'I':
			r.installed = true
		case 'm':
			r.manual = true
		case 'R':
			r.h.RepoStore(arg)
		case 'r':
			r.h.Rootdir = arg
		case 's':
			r.showAll = true
		case 'V':
			cstdio.Printf("%s\n", xbps.Relver())
			cstdio.Exit(0)
		case 1:
			r.h.Flags |= xbps.FlagUseStage
		default:
			showUsage(prog, true)
		}
	}
	args := p.Args()

	// If --distdir not set default to ~/void-packages.
	if !hasDistdir {
		home, ok := os.LookupEnv("HOME")
		if !ok {
			home = "(null)"
		}
		distdir = home + "/void-packages"
	}
	var err error
	if r.distdir, err = realpath(distdir); err != nil {
		xbps.Errorf("realpath(%s): %s\n", distdir, xbps.Strerror(xbps.Errno(err)))
		cstdio.Exit(1)
	}
	r.cachefile = r.distdir + "/.xbps-checkvers-0.58.plist"

	// rcv_init()
	// The cache is read as it is written, uncompressed.
	if b, err := os.ReadFile(r.cachefile); err == nil {
		r.cache, _ = plist.InternalizeDict(b)
	}
	if r.cache == nil {
		r.cache = plist.NewDict()
	}
	if r.h.Init() != 0 {
		ccrash.Abort()
	}

	if err = os.Chdir(r.distdir); err == nil {
		err = os.Chdir("srcpkgs")
	}
	if err != nil {
		xbps.Errorf("while changing directory to '%s/srcpkgs': %s\n", r.distdir, xbps.Strerror(xbps.Errno(err)))
		cstdio.Exit(1)
	}

	if !r.manual {
		r.processDir()
	}
	if r.showRemoved {
		if r.installed {
			r.h.PkgdbForeach(func(_ *plist.Dict, key string, _ *bool) int {
				r.templateRemoved(key)
				return 0
			})
		} else {
			r.h.RpoolForeach(func(repo *xbps.Repo, _ *bool) int {
				xbps.DictForeach(repo.Idx, func(_ *plist.Dict, key string, _ *bool) int {
					r.templateRemoved(key)
					return 0
				})
				return 0
			})
		}
	}

	r.manual = true
	for _, arg := range args {
		arg = strings.TrimPrefix(arg, "srcpkgs/")
		tmpl := arg
		if i := strings.LastIndexByte(arg, '/'); i < 0 || arg[i:] != "/template" {
			tmpl = arg + "/template"
			if len(tmpl) > 4095 { // char tmp[PATH_MAX]
				tmpl = tmpl[:4095]
			}
		}
		r.processFile(tmpl)
	}

	// rcv_end()
	plist.WriteFile(r.cachefile, r.cache)
	r.h.End()
	cstdio.Exit(0)
}

// realpath is realpath(3).
func realpath(p string) (string, error) {
	if p == "" {
		return "", syscall.ENOENT
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}
