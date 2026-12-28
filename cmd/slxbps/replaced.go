package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// replacedNow are the names of the installed packages that the removal of
// the installed package d takes away because d replaces them. They are
// looked for as XBPS does, for each pattern one: by name, else by what a
// package provides; not d itself, and none on hold.
func replacedNow(h *xbps.Handle, d *plist.Dict) []string {
	self, _ := xbps.PkgName(d.Str("pkgver"))
	var found []string
	for _, pattern := range d.GetArray("replaces").Strings() {
		// Every package replaces its own older versions.
		if n, ok := xbps.AnyName(pattern); ok && n == self {
			continue
		}
		o := h.PkgdbGetPkg(pattern)
		if o == nil {
			o = h.PkgdbGetVirtualpkg(pattern)
		}
		if o == nil {
			continue
		}
		hold, _ := o.GetBool("hold")
		name, ok := xbps.PkgName(o.Str("pkgver"))
		if ok && !hold && name != self && !slices.Contains(found, name) {
			found = append(found, name)
		}
	}
	return found
}

// takenAway are, for each installed package that would take others away
// (replacedNow), their names. Such a pair is there after a way back, or
// after the older one was installed beside the newer.
func takenAway(h *xbps.Handle) map[string][]string {
	takes := map[string][]string{}
	h.PkgdbForeach(func(d *plist.Dict, name string, _ *bool) int {
		if o := replacedNow(h, d); len(o) > 0 {
			takes[name] = o
		}
		return 0
	})
	return takes
}

// replacer is a package that cannot be removed without one it replaces,
// which others need.
type replacer struct {
	name, replaced string
	by             []string
}

func (r replacer) String() string {
	return fmt.Sprintf("%s replaces %s, which %s needs and xbps-remove would remove with it", r.name, r.replaced, strings.Join(r.by, ", "))
}

// neededReplaced gives what the removal of gone, the pkgvers a dry run
// says it removes, would take away though a package that stays needs it,
// for no other reason than that a package which goes replaces it: XBPS
// removes that along with it, and asks nobody. asked are the names the
// removal is for.
func neededReplaced(h *xbps.Handle, takes map[string][]string, gone, asked []string) (left []replacer) {
	names := namesOf(gone)
	going := slices.Clone(names)
	// What is kept may need another of those that go.
	for again := true; again; {
		again = false
		for _, name := range names {
			for _, o := range takes[name] {
				// A replaced package takes none away itself: only
				// the plan says what goes.
				if !slices.Contains(names, o) || slices.ContainsFunc(left, func(r replacer) bool { return r.name == name && r.replaced == o }) {
					continue
				}
				if by := neededBy(h, o, going); len(by) > 0 {
					left = append(left, replacer{name, o, by})
					again = true
				}
			}
		}
		going = slices.DeleteFunc(going, func(n string) bool {
			return slices.ContainsFunc(left, func(r replacer) bool { return r.replaced == n })
		})
	}
	// It is not for one that goes only as replaced, where one that was
	// asked for does the same.
	return slices.DeleteFunc(left, func(r replacer) bool {
		return !slices.Contains(asked, r.name) && slices.ContainsFunc(left, func(o replacer) bool {
			return o.replaced == r.replaced && slices.Contains(asked, o.name)
		})
	})
}

func namesOf(pkgvers []string) []string {
	var names []string
	for _, p := range pkgvers {
		if name, ok := xbps.PkgName(p); ok {
			names = append(names, name)
		}
	}
	return names
}

// installedNames are the names of the installed packages that pkgs, names
// or pkgvers, are given for.
func installedNames(h *xbps.Handle, pkgs []string) (names []string) {
	for _, p := range pkgs {
		if d := h.PkgdbGetPkg(p); d != nil {
			names = append(names, namesOf([]string{d.Str("pkgver")})...)
		}
	}
	return names
}

// neededBy names the installed packages that need the package name once
// those of going are gone: that depend on it, or require a shared library
// of it, where no package that stays does for that. None needs one that
// the configuration ignores (ignorepkg).
func neededBy(h *xbps.Handle, name string, going []string) (by []string) {
	d := h.PkgdbGetPkg(name)
	if d == nil || h.IsIgnored(d.Str("pkgver")) {
		return nil
	}
	pkgver, libs := d.Str("pkgver"), d.GetArray("shlib-provides")
	other := func(found []string) bool {
		return slices.ContainsFunc(found, func(o string) bool { return !slices.Contains(going, o) })
	}
	h.PkgdbForeach(func(r *plist.Dict, rname string, _ *bool) int {
		if rname == name || slices.Contains(going, rname) {
			return 0
		}
		needs := false
		for _, dep := range r.GetArray("run_depends").Strings() {
			if (xbps.PkgPatternMatch(pkgver, dep) == 1 || xbps.MatchVirtualPkgInDict(d, dep)) && !other(providers(h, dep, name)) {
				needs = true
			}
		}
		if libs.Len() > 0 {
			for _, lib := range r.GetArray("shlib-requires").Strings() {
				if xbps.MatchStringInArray(libs, lib) && !other(libProviders(h, lib, name)) {
					needs = true
				}
			}
		}
		if needs {
			by = append(by, rname)
		}
		return 0
	})
	slices.Sort(by)
	return by
}

// libProviders are the installed packages but "but" that have the shared
// library lib.
func libProviders(h *xbps.Handle, lib, but string) (found []string) {
	h.PkgdbForeach(func(d *plist.Dict, name string, _ *bool) int {
		if name != but && xbps.MatchStringInArray(d.GetArray("shlib-provides"), lib) {
			found = append(found, name)
		}
		return 0
	})
	return found
}

// orphansToGo gives the orphans that can go without taking away what
// another package needs, in the order of gone, the plan for all of them,
// and why each of the others that replaces such a package is left. What
// one that is left needs is left with it. plan is the dry run for the
// names it is given: what goes with those is XBPS's to say.
func orphansToGo(h *xbps.Handle, takes map[string][]string, gone []string, plan func(names []string) ([]string, int)) (names []string, left []replacer, rv int) {
	orphans := map[string]bool{}
	arr := h.FindPkgOrphans(nil)
	for i := range arr.Len() {
		d, _ := arr.Get(i).(*plist.Dict)
		if name, ok := xbps.PkgName(d.Str("pkgver")); ok {
			orphans[name] = true
		}
	}
	// What is in the plan only because an orphan replaces it goes with
	// that one or not at all, and is not named.
	names = slices.DeleteFunc(namesOf(gone), func(n string) bool { return !orphans[n] })
	asked := slices.Clone(names)
	for len(names) > 0 {
		stuck := neededReplaced(h, takes, gone, asked)
		if len(stuck) == 0 {
			break
		}
		left = append(left, stuck...)
		before := len(names)
		drop := func(n string) bool {
			return slices.ContainsFunc(stuck, func(r replacer) bool { return r.name == n })
		}
		names = slices.DeleteFunc(names, drop)
		for n := -1; n != len(names); {
			n = len(names)
			going := slices.Clone(names)
			all := slices.Clone(names)
			for _, o := range names {
				all = append(all, takes[o]...)
			}
			names = slices.DeleteFunc(names, func(o string) bool {
				if len(neededBy(h, o, going)) > 0 {
					return true
				}
				// It takes away what is needed now that others
				// stay.
				stuck := false
				for _, t := range takes[o] {
					if by := neededBy(h, t, all); len(by) > 0 {
						left = append(left, replacer{o, t, by})
						stuck = true
					}
				}
				if stuck {
					return true
				}
				// XBPS refuses to remove the provider it goes by,
				// whichever others there are.
				return slices.ContainsFunc(namesOf(h.PkgdbGetPkgRevdeps(o).Strings()), func(r string) bool { return !slices.Contains(going, r) })
			})
		}
		if len(names) == before {
			// The one that is stuck is no orphan, and goes because
			// an orphan replaces it: that one is left then.
			names = slices.DeleteFunc(names, func(o string) bool { return slices.ContainsFunc(takes[o], drop) })
			if len(names) == before {
				break
			}
		}
		gone = nil
		if len(names) > 0 {
			if gone, rv = plan(names); rv != exitOK {
				return nil, left, rv
			}
		}
	}
	// One that was left may go after all, with another that replaces it,
	// and so may what it replaces, where others do for that.
	last := namesOf(gone)
	left = slices.DeleteFunc(left, func(r replacer) bool { return slices.Contains(last, r.name) || slices.Contains(last, r.replaced) })
	return names, left, exitOK
}

// refuseReplaced says why nothing is removed, and how command, the one
// given, can be done without the loss, unless XBPS would refuse that: gone
// is what the command would remove.
func (e *env) refuseReplaced(h *xbps.Handle, left []replacer, gone []string, command string) int {
	var why, replaced []string
	for _, r := range left {
		why = append(why, r.String())
		if !slices.Contains(replaced, r.replaced) {
			replaced = append(replaced, r.replaced)
		}
	}
	rest := slices.DeleteFunc(namesOf(gone), func(n string) bool { return slices.Contains(replaced, n) })
	advice := ""
	if !slices.ContainsFunc(rest, func(n string) bool { return len(neededBy(h, n, rest)) > 0 }) &&
		!slices.ContainsFunc(left, func(r replacer) bool { return slices.Contains(replaced, r.name) }) {
		old := strings.Join(replaced, " ")
		advice = fmt.Sprintf(" To keep %s:\n  slxbps hold %s\n  slxbps %s\n  slxbps unhold %s", strings.Join(replaced, ", "), old, command, old)
	}
	e.errorf("%s.\nNothing was changed.%s\n--force-revdeps removes them all the same.", strings.Join(why, ";\n  "), advice)
	return exitFailure
}
