package main

import (
	"fmt"
	"io"
	"os"
	"sort"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/sunlightlinux/slxbps/internal/history"
	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// baseMetas are the meta packages of Void Linux and Sunlight Linux
// whose dependencies make a system that works: what eopkg calls the
// system.base component, which XBPS does not have.
var baseMetas = []string{
	"base-system", "base-minimal", "base-container", "base-chroot", "base-voidstrap",
	"sunlight-base",
}

// keptAlone are packages a system needs whatever meta package it has:
// the package manager, which nothing else can put back, and the init
// system of Sunlight Linux. The package manager is xbps or slxbps,
// which replaces it.
var keptAlone = map[string]string{
	"xbps":   packageManager,
	"slxbps": packageManager,
	"slinit": "the init system",
}

const packageManager = "the package manager"

// letManagerGo lets the package manager go where another comes in its
// place in the same operation: slxbps for xbps, or xbps back. Nothing
// is then left without one.
func (p protection) letManagerGo(coming func(name string) bool) {
	for name, why := range keptAlone {
		if why == packageManager && coming(name) {
			for gone, why := range p.why {
				if why == packageManager && gone != name {
					delete(p.why, gone)
				}
			}
			return
		}
	}
}

var ignoreSafetyFlag = flag{"ignore-safety", 0, "", "Remove even the packages the system needs to work (the base meta packages and what they depend on, xbps or slxbps, slinit, the running kernel)"}

// ignoreSafetyInstallFlag is ignoreSafetyFlag for install and
// upgrade, which remove the packages a new one replaces.
var ignoreSafetyInstallFlag = flag{"ignore-safety", 0, "", "Go on even when a new package replaces one the system needs to work, which is then removed"}

// protection is what the system needs to work, by package name: why
// each is needed, and, for one needed only as a provider of a virtual
// package (awk, by gawk or mawk), the other installed packages that
// provide it, any of which lets it go. A package that provides
// several has a list of others for each, and one of every list has to
// stay.
type protection struct {
	why    map[string]string
	others map[string][][]string
}

// protected says, of the installed packages, which ones the system
// needs to work, each with why: the base meta packages installed
// (baseMetas) and everything they depend on, the packages of
// keptAlone, and, when the root directory is the running system, the
// package of the kernel that runs.
func protected(e *env, h *xbps.Handle) protection {
	p := protection{why: map[string]string{}, others: map[string][][]string{}}
	var deps []string // run_depends of the metas and their trees
	tree := map[string]bool{}
	depsOf := func(name string) {
		if d := h.PkgdbGetPkg(name); d != nil {
			deps = append(deps, d.GetArray("run_depends").Strings()...)
		}
	}
	for _, meta := range baseMetas {
		if h.PkgdbGetPkg(meta) == nil {
			continue
		}
		if _, ok := p.why[meta]; !ok {
			p.why[meta] = "a base meta package"
		}
		depsOf(meta)
		full, err := h.GetPkgFulldeptree(meta, false)
		if err != 0 {
			e.errorf("the dependencies of %s cannot be followed (%v): only it is kept from removal", meta, err)
		}
		for _, pv := range full.Strings() {
			name, ok := xbps.PkgName(pv)
			if !ok {
				continue
			}
			if _, ok := p.why[name]; !ok {
				p.why[name] = "needed by " + meta
				tree[name] = true
				depsOf(name)
			}
		}
	}
	// A package of the tree that no dependency names, there because it
	// provides one, may go while another package provides that too.
	byName := map[string]bool{}
	for _, dep := range deps {
		if n, ok := xbps.AnyName(dep); ok {
			byName[n] = true
		} else {
			byName[dep] = true
		}
	}
	for name := range tree {
		d := h.PkgdbGetPkg(name)
		if byName[name] || d == nil {
			continue
		}
		var others [][]string
		for _, dep := range deps {
			if !xbps.MatchVirtualPkgInDict(d, dep) {
				continue
			}
			alt := providers(h, dep, name)
			if len(alt) == 0 {
				others = nil
				break
			}
			others = append(others, alt)
		}
		if len(others) > 0 {
			p.others[name] = others
		}
	}
	for name, what := range keptAlone {
		if h.PkgdbGetPkg(name) != nil {
			p.why[name] = what
			delete(p.others, name)
		}
	}
	if name := runningKernel(h); name != "" {
		p.why[name] = "the kernel that runs"
		delete(p.others, name)
	}
	return p
}

// providers are the installed packages but "but" that satisfy dep, by
// their name and version or by what they provide.
func providers(h *xbps.Handle, dep, but string) []string {
	var found []string
	h.PkgdbForeach(func(d *plist.Dict, name string, _ *bool) int {
		if name == but {
			return 0
		}
		if n, ok := xbps.AnyName(dep); ok && n == name && xbps.PkgPatternMatch(d.Str("pkgver"), dep) == 1 ||
			xbps.MatchVirtualPkgInDict(d, dep) {
			found = append(found, name)
		}
		return 0
	})
	return found
}

// runningKernel names the installed package that has the modules of
// the kernel that runs, when the root directory is the running
// system's: Void's and Sunlight's kernel packages are named linux*.
func runningKernel(h *xbps.Handle) string {
	if fi, err := os.Stat(h.Rootdir); err != nil || !sameFile(fi, "/") {
		return ""
	}
	var un unix.Utsname
	if unix.Uname(&un) != nil {
		return ""
	}
	return kernelPackage(h, unix.ByteSliceToString(un.Release[:]))
}

// kernelPackage names the installed linux* package that has the
// modules of the kernel release given, or "".
func kernelPackage(h *xbps.Handle, release string) string {
	if release == "" {
		return ""
	}
	dir := "/usr/lib/modules/" + release + "/"
	var found string
	h.PkgdbForeach(func(_ *plist.Dict, name string, done *bool) int {
		// The firmware has no modules, and many files to read.
		if !strings.HasPrefix(name, "linux") || strings.HasPrefix(name, "linux-firmware") {
			return 0
		}
		filesd := h.PkgdbGetPkgFiles(name)
		if filesd == nil {
			return 0
		}
		for _, o := range filesd.GetArray("files").Items() {
			if fd, _ := o.(*plist.Dict); fd != nil && strings.HasPrefix(fd.Str("file"), dir) {
				found = name
				*done = true
				return 0
			}
		}
		return 0
	})
	return found
}

func sameFile(fi os.FileInfo, path string) bool {
	other, err := os.Stat(path)
	return err == nil && os.SameFile(fi, other)
}

// safeToRemove refuses, unless --ignore-safety was given, to remove
// any of gone (pkgvers or names) that the system needs to work, as
// eopkg refuses to remove what is in system.base. It says which and
// why, and returns exitOK when nothing protected would go.
func safeToRemove(e *env, h *xbps.Handle, gone []string) int {
	if e.opts.has("ignore-safety") || len(gone) == 0 {
		return exitOK
	}
	return refuseProtected(e, protected(e, h), gone)
}

// safeToGoBack is safeToRemove for a way back to target, a state the
// system was in: there, the base meta packages it keeps needed none
// of what goes, at the versions they had. A package needed by one of
// them alone is let go; a base meta package, one of keptAlone and the
// kernel that runs are refused as ever.
func safeToGoBack(e *env, h *xbps.Handle, gone []string, target history.State) int {
	if e.opts.has("ignore-safety") || len(gone) == 0 {
		return exitOK
	}
	p := protected(e, h)
	p.letManagerGo(func(name string) bool { _, ok := target[name]; return ok })
	for name, why := range p.why {
		if meta, ok := strings.CutPrefix(why, "needed by "); ok {
			if _, stays := target[meta]; stays {
				delete(p.why, name)
			}
		}
	}
	return refuseProtected(e, p, gone)
}

// safeToInstall is safeToRemove for a run of xbps-install with args:
// what a dry run of it says it removes, the packages a new one
// replaces. It is not asked when nothing is protected, nor for a dry
// run, which removes nothing; it returns args then.
//
// A dry run fetches no index: with -S in args the indexes are fetched
// first, in a run of their own, and the arguments returned are args
// without -S, so that what runs is what the dry run planned. A dry run
// that fails is the answer, said once: the run would fail the same
// way. But for EBUSY, the xbps package to update first, which is
// checked when it is updated and again after it: that status is
// returned without a word, for the caller to go to that update.
func safeToInstall(e *env, args []string) ([]string, int) {
	if e.opts.has("ignore-safety") || e.opts.has("dry-run") {
		return args, exitOK
	}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return args, exitFailure
	}
	p := protected(e, h)
	if len(p.why) == 0 {
		return args, exitOK
	}
	var rest []string
	for i, a := range args {
		if a == "--" {
			rest = append(rest, args[i:]...)
			break
		}
		if a != "-S" {
			rest = append(rest, a)
		}
	}
	if len(rest) != len(args) {
		if rv := e.run("xbps-install", e.toolArgs("xbps-install", "-S"), nil); rv != 0 {
			return args, rv
		}
		args = rest
	}
	out, rv := e.capture("xbps-install", append([]string{"-n"}, args...))
	if rv == int(syscall.EBUSY) {
		return args, rv
	}
	if rv != 0 {
		io.WriteString(e.stdout, out)
		return args, rv
	}
	lines, _ := planLines(out)
	var gone []string
	coming := map[string]bool{}
	for _, f := range lines {
		if f[1] == "remove" {
			gone = append(gone, f[0])
		} else if name, ok := xbps.PkgName(f[0]); ok {
			coming[name] = true
		}
	}
	p.letManagerGo(func(name string) bool { return coming[name] })
	return args, refuseProtected(e, p, gone)
}

// refuseProtected is safeToRemove with what is protected known.
func refuseProtected(e *env, p protection, gone []string) int {
	going := map[string]bool{}
	for _, g := range gone {
		if name, ok := xbps.PkgName(g); ok {
			going[name] = true
		}
		going[g] = true
	}
	var refused []string
	for _, g := range gone {
		name, ok := xbps.PkgName(g)
		if !ok {
			name = g
		}
		reason, ok := p.why[name]
		if !ok {
			continue
		}
		if others := p.others[name]; len(others) > 0 {
			// Each of what it provides has another provider that
			// stays.
			stays := true
			for _, alt := range others {
				one := false
				for _, o := range alt {
					one = one || !going[o]
				}
				stays = stays && one
			}
			if stays {
				continue
			}
		}
		refused = append(refused, fmt.Sprintf("%s (%s)", g, reason))
	}
	if len(refused) == 0 {
		return exitOK
	}
	sort.Strings(refused)
	e.errorf("these packages are needed for the system to work, and are not removed:\n  %s\n"+
		"Nothing was changed. --ignore-safety removes them all the same.", strings.Join(refused, "\n  "))
	return exitFailure
}

// planRemoved are the pkgvers a dry run of xbps-remove, with dryArgs,
// says would be removed, with what it printed and its status: when
// that is not 0 the removal itself would fail the same way.
func planRemoved(e *env, dryArgs []string) (gone []string, out string, rv int) {
	out, rv = e.capture("xbps-remove", dryArgs)
	lines, _ := planLines(out)
	for _, f := range lines {
		if f[1] == "remove" {
			gone = append(gone, f[0])
		}
	}
	return gone, out, rv
}
