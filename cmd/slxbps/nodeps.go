package main

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// confPrefix begins the names of the directories of withoutDeps, as
// runName has them.
const confPrefix = "slxbps-conf-"

// noDepsConf is the file of such a directory that says what is ignored,
// or, where the configuration has one of that name, with a "z" before it.
// XBPS reads the files that end in .conf.
const noDepsConf = "zz-slxbps-no-deps.conf"

// withoutDeps has the tools, until back is called, take what the
// packages depend on as given: "xbps-install -D" then downloads the
// packages alone. It has no option for that. What it knows is ignorepkg
// of the configuration, a dependency that is not to be looked at: the
// tools are given the configuration of this system, a directory of links
// to its files, with one more that names the dependencies.
func (e *env) withoutDeps(pkgs []string) (back func(), rv int) {
	back = func() {}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return back, exitFailure
	}
	var conf strings.Builder
	for _, name := range directDeps(h, pkgs) {
		conf.WriteString("ignorepkg=" + name + "\n")
	}
	if conf.Len() == 0 {
		return back, exitOK
	}
	dir, remove, err := guarded(func() (string, error) { return confWith(h.Confdir, noDepsConf, conf.String()) })
	if err != nil {
		remove()
		e.errorf("%v", err)
		return back, exitFailure
	}
	opts, repos := e.opts, e.repos
	e.repos = nil
	e.opts = options{}
	for k, v := range opts {
		e.opts[k] = v
	}
	e.opts["config"] = []string{dir}
	return func() {
		e.opts, e.repos = opts, repos
		remove()
	}, exitOK
}

// directDeps are the names of what the packages of the repositories that
// pkgs name depend on, as their dependencies are written: a virtual
// package by its own name. A package that is nowhere is the tool's to
// say.
func directDeps(h *xbps.Handle, pkgs []string) []string {
	var names []string
	for _, p := range pkgs {
		d, _ := h.RpoolGetPkg(p)
		if d == nil {
			d, _ = h.RpoolGetVirtualpkg(p)
		}
		if d == nil {
			continue
		}
		for _, dep := range d.GetArray("run_depends").Strings() {
			// A name with a line break in it would be another setting.
			if name := namesIn([]string{dep})[0]; !strings.ContainsAny(name, "\n\r") {
				names = append(names, name)
			}
		}
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// confWith makes a configuration directory with all that confdir has
// and one more file, and returns it when it was made, with an error or
// none. The others are links to the files of the system: the new one has
// a name that none of them has, and is never written through one.
func confWith(confdir, name, text string) (dir string, err error) {
	if dir, err = tempDir(runName(confPrefix)); err != nil {
		return "", err
	}
	removeLeft(filepath.Dir(dir), confPrefix)
	if confdir, err = filepath.Abs(confdir); err != nil {
		return dir, err
	}
	ents, err := os.ReadDir(confdir)
	if err != nil && !os.IsNotExist(err) {
		return dir, err
	}
	// (Not those that end in .conf alone: one may include another.)
	for _, de := range ents {
		if err := os.Symlink(filepath.Join(confdir, de.Name()), filepath.Join(dir, de.Name())); err != nil {
			return dir, err
		}
	}
	for slices.ContainsFunc(ents, func(de os.DirEntry) bool { return de.Name() == name }) {
		name = "z" + name
	}
	f, err := os.OpenFile(filepath.Join(dir, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL|syscall.O_NOFOLLOW, 0o644)
	if err != nil {
		return dir, err
	}
	_, err = f.WriteString(text)
	return dir, cmp.Or(err, f.Close())
}
