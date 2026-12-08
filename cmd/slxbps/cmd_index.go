package main

import (
	"io"
	"os"
	"path/filepath"
	"sort"

	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// A repository is a directory of package files and an index of them,
// which xbps-rindex keeps in three steps of its own: add files, drop
// from the index what is gone, remove files the index left behind;
// and two more to sign. "index" is the one command for a directory.

// repoDir is what a directory of packages has, for one architecture:
// what its index names, and how the files stand to it.
type repoDir struct {
	indexed  map[string]string // name to pkgver
	add      []string          // files newer than what the index has, or not in it
	gone     []string          // pkgvers the index names whose file is not there
	obsolete []string          // files of versions the index does not name, older ones
	files    []string          // every package file of the architecture
}

// lookAtDir reads the index of dir and its package files of the
// architecture of h, and of no architecture.
func lookAtDir(h *xbps.Handle, dir string) (*repoDir, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	d := &repoDir{indexed: map[string]string{}}
	arches := map[string]string{} // pkgver to the architecture its file must have
	if _, err := os.Stat(filepath.Join(dir, h.Arch()+"-repodata")); err == nil {
		// What the library says of an index it cannot read is this
		// function's error.
		defer func(w io.Writer) { xbps.Stderr = w }(xbps.Stderr)
		xbps.Stderr = io.Discard
		r, rv := h.RepoOpen(dir)
		if rv != 0 {
			return nil, &os.PathError{Op: "read", Path: filepath.Join(dir, h.Arch()+"-repodata"), Err: xbps.Errno(rv)}
		}
		xbps.DictForeach(r.Idx, func(p *plist.Dict, name string, _ *bool) int {
			d.indexed[name] = p.Str("pkgver")
			arches[p.Str("pkgver")] = p.Str("architecture")
			return 0
		})
	}
	// The newest file of each package: the one the index should name.
	newest := map[string]string{}
	have := map[string]bool{}
	type file struct{ path, name, pkgver string }
	var files []file
	for _, en := range entries {
		path := filepath.Join(dir, en.Name())
		pkgver, ok := xbps.BinpkgPkgver(path)
		arch, ok2 := xbps.BinpkgArch(path)
		if !ok || !ok2 || en.IsDir() || !h.PkgArchMatch(arch, "") {
			continue
		}
		name, ok := xbps.PkgName(pkgver)
		if !ok {
			continue
		}
		have[pkgver+"."+arch] = true
		files = append(files, file{path, name, pkgver})
		d.files = append(d.files, path)
		if n, ok := newest[name]; !ok || xbps.Cmpver(pkgver, n) > 0 {
			newest[name] = pkgver
		}
	}
	for _, pkgver := range d.indexed {
		if !have[pkgver+"."+arches[pkgver]] {
			d.gone = append(d.gone, pkgver)
		}
	}
	// What the index is to name of each package once this is done:
	// what it names, when that file is there; the newest file when it
	// is newer, or when the one named is gone.
	for _, f := range files {
		is := d.indexed[f.name]
		if is != "" && !have[is+"."+arches[is]] {
			is = ""
		}
		want := is
		if n := newest[f.name]; is == "" || xbps.Cmpver(n, is) > 0 {
			want = n
		}
		switch {
		case f.pkgver != want:
			d.obsolete = append(d.obsolete, f.path)
		case f.pkgver != is:
			d.add = append(d.add, f.path)
		}
	}
	sort.Strings(d.gone)
	return d, nil
}

func init() {
	register(&command{
		dry:  true,
		name: "index", alias: "ix", group: "Repositories", operand: "[DIRECTORY]",
		summary: "Make or bring up to date the index of a directory of packages",
		long: "Makes a repository of a directory of package files, the current one or\n" +
			"the one given, or brings its index up to date: files that are new or\n" +
			"newer than what the index has are added, and what the index names and\n" +
			"is no longer there is dropped from it. With --remove-obsolete the files\n" +
			"of older versions, which the index does not name, are removed after a\n" +
			"question. With --sign-key and --signed-by the repository is signed, and\n" +
			"every package that has no signature.\n" +
			"\n" +
			"The index is that of this system's architecture, or of XBPS_TARGET_ARCH,\n" +
			"and has the packages of it and those of none. The system itself is not\n" +
			"changed, and the command asks for no more than the right to write to\n" +
			"the directory.",
		runs: "xbps-rindex -c DIR, -a DIR/FILE..., -r DIR, -s DIR, -S DIR/FILE...",
		flags: []flag{
			{"remove-obsolete", 0, "", "Remove the files of versions the index does not name"},
			{"sign-key", 0, "FILE", "Sign with this private RSA key, in PEM; needs --signed-by"},
			{"signed-by", 0, "NAME", "Who signs, as the repository is to say: \"name <address>\""},
		},
		max: 1,
		run: func(e *env, a []string) int {
			dir := "."
			if len(a) == 1 {
				dir = a[0]
			}
			dir, err := filepath.Abs(dir)
			if err != nil {
				e.errorf("index: %v", err)
				return exitFailure
			}
			key, by := e.opts.last("sign-key", ""), e.opts.last("signed-by", "")
			if (key == "") != (by == "") {
				e.errorf("index: --sign-key and --signed-by go together: the key, and who the repository says signed it")
				return exitUsage
			}
			if key != "" {
				if fi, err := os.Stat(key); err != nil || !fi.Mode().IsRegular() {
					e.errorf("index: --sign-key %s: not a file that can be read", key)
					return exitFailure
				}
			}
			h, err := e.handle()
			if err != nil {
				e.errorf("%v", err)
				return exitFailure
			}
			d, err := lookAtDir(h, dir)
			if err != nil {
				e.errorf("index: %v", err)
				return exitFailure
			}
			for _, f := range d.add {
				e.printf("to add:    %s\n", filepath.Base(f))
			}
			for _, p := range d.gone {
				e.printf("gone:      %s\n", p)
			}
			if e.opts.has("remove-obsolete") {
				for _, f := range d.obsolete {
					e.printf("obsolete:  %s\n", filepath.Base(f))
				}
			}
			var unsigned []string
			if key != "" {
				obsolete := map[string]bool{}
				if e.opts.has("remove-obsolete") {
					for _, f := range d.obsolete {
						obsolete[f] = true
					}
				}
				for _, f := range d.files {
					if _, err := os.Stat(f + ".sig2"); err != nil && !obsolete[f] {
						unsigned = append(unsigned, f)
					}
				}
			}
			if e.opts.has("dry-run") {
				if key != "" {
					e.printf("%s to sign.\n", plural(len(unsigned), "package"))
				}
				e.printf("Nothing was changed: this was a dry run.\n")
				return exitOK
			}
			// The order is xbps-rindex's own need: what is gone leaves
			// the index before a file of the same package is added.
			if len(d.gone) > 0 {
				if rv := e.run("xbps-rindex", e.toolArgs("xbps-rindex", "-c", dir), nil); rv != 0 {
					return rv
				}
			}
			if len(d.add) > 0 {
				if rv := e.run("xbps-rindex", append(e.toolArgs("xbps-rindex", "-a", "--"), d.add...), nil); rv != 0 {
					return rv
				}
			}
			removed := 0
			if e.opts.has("remove-obsolete") && len(d.obsolete) > 0 {
				if confirm(e, "Remove "+plural(len(d.obsolete), "obsolete package file")+"?") {
					if rv := e.run("xbps-rindex", e.toolArgs("xbps-rindex", "-r", dir), nil); rv != 0 {
						return rv
					}
					removed = len(d.obsolete)
				}
			}
			if key != "" {
				if rv := e.run("xbps-rindex", e.toolArgs("xbps-rindex", "--privkey", key, "--signedby", by, "-s", dir), nil); rv != 0 {
					return rv
				}
				if len(unsigned) > 0 {
					if rv := e.run("xbps-rindex", append(e.toolArgs("xbps-rindex", "--privkey", key, "--signedby", by, "-S", "--"), unsigned...), nil); rv != 0 {
						return rv
					}
				}
			}
			now, err := lookAtDir(h, dir)
			if err != nil {
				e.errorf("index: %v", err)
				return exitFailure
			}
			sum := dir + ": " + plural(len(now.indexed), "package") + " in the index of " + h.Arch()
			if len(d.add) > 0 {
				sum += "; " + plural(len(d.add), "file") + " added"
			}
			if len(d.gone) > 0 {
				sum += "; " + plural(len(d.gone), "package") + " gone"
			}
			if removed > 0 {
				sum += "; " + plural(removed, "obsolete file") + " removed"
			}
			if key != "" {
				sum += "; signed by " + by
				if len(unsigned) > 0 {
					sum += ", " + plural(len(unsigned), "package signature") + " made"
				}
			}
			e.printf("%s\n", sum)
			// What the tool refused (a file that is no package, one
			// of another architecture inside) is still to add.
			if len(now.add) > 0 || len(now.gone) > 0 {
				e.errorf("index: %s still not in the index, %s still named and gone", plural(len(now.add), "file"), plural(len(now.gone), "package"))
				return exitFailure
			}
			return exitOK
		},
	})
}
