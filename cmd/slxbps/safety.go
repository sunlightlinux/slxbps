package main

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"golang.org/x/sys/unix"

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
// system of Sunlight Linux.
var keptAlone = map[string]string{
	"xbps":   "the package manager",
	"slinit": "the init system",
}

var ignoreSafetyFlag = flag{"ignore-safety", 0, "", "Remove even the packages the system needs to work (the base meta packages and what they depend on, xbps, slinit, the running kernel)"}

// protected says, of the installed packages, which ones the system
// needs to work, each with why: the base meta packages installed
// (baseMetas) and everything they depend on, the packages of
// keptAlone, and, when the root directory is the running system, the
// package of the kernel that runs. Keys are package names.
func protected(h *xbps.Handle) map[string]string {
	why := map[string]string{}
	for _, meta := range baseMetas {
		d := h.PkgdbGetPkg(meta)
		if d == nil {
			continue
		}
		if _, ok := why[meta]; !ok {
			why[meta] = "a base meta package"
		}
		deps, _ := h.GetPkgFulldeptree(meta, false)
		for _, pv := range deps.Strings() {
			name, ok := xbps.PkgName(pv)
			if !ok {
				continue
			}
			if _, ok := why[name]; !ok {
				why[name] = "needed by " + meta
			}
		}
	}
	for name, what := range keptAlone {
		if h.PkgdbGetPkg(name) != nil {
			why[name] = what
		}
	}
	if name := runningKernel(h); name != "" {
		why[name] = "the kernel that runs"
	}
	return why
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
		if !strings.HasPrefix(name, "linux") {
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
	return refuseProtected(e, protected(h), gone)
}

// refuseProtected is safeToRemove with what is protected known: why
// has, by package name, why the system needs it.
func refuseProtected(e *env, why map[string]string, gone []string) int {
	var refused []string
	for _, g := range gone {
		name, ok := xbps.PkgName(g)
		if !ok {
			name = g
		}
		if reason, ok := why[name]; ok {
			refused = append(refused, fmt.Sprintf("%s (%s)", g, reason))
		}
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
