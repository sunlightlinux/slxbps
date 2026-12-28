package main

import (
	"cmp"
	"io"
	"maps"
	"slices"
	"strings"

	"github.com/sunlightlinux/slxbps/internal/history"
	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// needs tells which packages of the state a way back leads to need one
// that would be removed on it, as xbps-remove will see it once the
// others are at their versions: by its name, by what it provides, or by
// a shared library of it that nothing else brings.
type needs struct {
	h    *xbps.Handle
	cur  history.State
	of   map[string][]*plist.Dict // by name, the properties at the version it is to have
	same map[string]bool          // by name: that is the package installed
	said map[string][]string      // what xbps-remove named besides, by the name of what would go
}

func newNeeds(h *xbps.Handle, cur history.State) *needs {
	return &needs{h: h, cur: cur, of: map[string][]*plist.Dict{}, same: map[string]bool{}, said: map[string][]string{}}
}

// properties are those of the package name at the version p: of the
// installed one, if it stays that; else of each file or repository that
// p may be installed from. Of a version found nowhere, those of the
// installed one are taken: what needed the package may do so still.
func (n *needs) properties(name string, p history.Pkg) []*plist.Dict {
	if ds, ok := n.of[name]; ok {
		return ds
	}
	inst := n.h.PkgdbGetPkg(name)
	c, there := n.cur[name]
	var ds []*plist.Dict
	if there && c.Pkgver == p.Pkgver && c.SameBuild(p) {
		n.same[name] = true
	} else {
		if f := keptPackage(n.h, p.Pkgver, p.Build); f != "" {
			ds = append(ds, propertiesOf(f))
		}
		if f := cachedPackage(n.h, p.Pkgver); f != "" && (p.Build == "" || buildOf(f) == p.Build) {
			ds = append(ds, propertiesOf(f))
		}
		if d, _ := n.h.RpoolGetPkg(p.Pkgver); d != nil && d.Str("pkgver") == p.Pkgver {
			ds = append(ds, d)
		}
		ds = slices.DeleteFunc(ds, func(d *plist.Dict) bool { return d == nil })
	}
	if len(ds) == 0 && inst != nil {
		ds = []*plist.Dict{inst}
	}
	n.of[name] = ds
	return ds
}

// by gives the names of those that need the package name in target.
func (n *needs) by(name string, target history.State) []string {
	d := n.h.PkgdbGetPkg(name)
	if d == nil {
		return nil
	}
	refused := map[string]bool{}
	for _, pv := range n.h.PkgdbGetPkgRevdeps(name).Strings() {
		if r, ok := xbps.PkgName(pv); ok {
			refused[r] = true
		}
	}
	names := append(slices.Clone(n.said[name]), slices.Sorted(maps.Keys(target))...)
	return slices.DeleteFunc(names, func(r string) bool {
		p, stays := target[r]
		if !stays || r == name {
			return true
		}
		if slices.Contains(n.said[name], r) {
			return false
		}
		ds := n.properties(r, p)
		if n.same[r] && refused[r] {
			return false
		}
		return !slices.ContainsFunc(ds, func(rd *plist.Dict) bool { return n.dependsOn(rd, name, d, target) || n.linksTo(rd, name, d, target) })
	})
}

// dependsOn says whether the package r depends on name, whose properties
// are d, by its name or by a virtual package it provides. Another
// provider does for that when it is there now and stays as it is, and
// each of them does: XBPS asks one of them, and after the way back that
// may be another one.
func (n *needs) dependsOn(r *plist.Dict, name string, d *plist.Dict, target history.State) bool {
	provides := d.GetArray("provides")
	for _, dep := range r.GetArray("run_depends").Strings() {
		dn, ok := xbps.AnyName(dep)
		if !ok {
			continue
		}
		if dn == name {
			return true
		}
		if !xbps.MatchPkgnameInArray(provides, dn) {
			continue
		}
		others, stay := 0, true
		for o := range n.cur {
			od := n.h.PkgdbGetPkg(o)
			if o == name || od == nil || o != dn && !xbps.MatchPkgnameInArray(od.GetArray("provides"), dn) {
				continue
			}
			others++
			t, there := target[o]
			c := n.cur[o]
			stay = stay && there && t.Pkgver == c.Pkgver && t.SameBuild(c)
		}
		if others == 0 || !stay {
			return true
		}
	}
	return false
}

// linksTo says whether the package r requires a shared library of name,
// whose properties are d, that no other package of target provides.
func (n *needs) linksTo(r *plist.Dict, name string, d *plist.Dict, target history.State) bool {
	provides := d.GetArray("shlib-provides")
	if provides.Len() == 0 {
		return false
	}
	for _, lib := range r.GetArray("shlib-requires").Strings() {
		if !xbps.MatchStringInArray(provides, lib) {
			continue
		}
		found := false
		for o, p := range target {
			if o == name {
				continue
			}
			ds := n.properties(o, p)
			found = found || len(ds) > 0 && !slices.ContainsFunc(ds, func(od *plist.Dict) bool {
				return !xbps.MatchStringInArray(od.GetArray("shlib-provides"), lib)
			})
		}
		if !found {
			return true
		}
	}
	return false
}

// replacedBy is the first package of target that the installed package name
// replaces, "" for none, and whether one that it replaces is installed now,
// and would go now. As XBPS does, one on hold is passed by where it is and
// stays as it is.
func (n *needs) replacedBy(name string, target history.State) (replaced string, there bool) {
	d := n.h.PkgdbGetPkg(name)
	if d == nil || d.GetArray("replaces").Len() == 0 {
		return "", false
	}
	matches := func(o *plist.Dict) bool {
		pkgver := o.Str("pkgver")
		oname, _ := xbps.PkgName(pkgver)
		return slices.ContainsFunc(d.GetArray("replaces").Strings(), func(pattern string) bool {
			return pattern == oname || xbps.PkgPatternMatch(pkgver, pattern) != 0 || xbps.MatchVirtualPkgInDict(o, pattern)
		})
	}
	for _, o := range slices.Sorted(maps.Keys(target)) {
		p := target[o]
		if o == name || p.State == "half-removed" {
			continue
		}
		ds := n.properties(o, p)
		if n.same[o] && n.cur[o].Hold {
			continue
		}
		inst := n.h.PkgdbGetPkg(o)
		now := inst != nil && matches(inst)
		if now || slices.ContainsFunc(ds, matches) {
			if replaced == "" || now && !there {
				replaced = o
			}
			there = there || now
		}
	}
	return replaced, there
}

// ask runs xbps-remove dry for what target removes, and notes who it says
// would be broken and stays as it is: the removal would be refused after
// the rest of the way was gone. What it says of a package that goes back
// is said of the version that is there now, and is no answer. again is
// whether anything was noted that was not known.
func (n *needs) ask(e *env, target history.State) (again bool, rv int) {
	gone := history.MakePlan(n.cur, target).Remove
	if len(gone) == 0 {
		return false, exitOK
	}
	var out both
	args := append(append([]string{"-n"}, e.toolArgs("xbps-remove", "--")...), gone...)
	trv := e.run("xbps-remove", args, &out)
	if unanswered(trv) {
		return false, cmp.Or(stoppedStatus(), trv)
	}
	if trv == 0 {
		return false, exitOK
	}
	for _, l := range strings.Split(out.String(), "\n") {
		pkgver, broken, lib := brokenBy(l)
		by, ok := xbps.PkgName(broken)
		p, stays := target[by]
		if c := n.cur[by]; !ok || !stays || c.Pkgver != p.Pkgver || !c.SameBuild(p) {
			continue
		}
		for _, g := range gone {
			d := n.h.PkgdbGetPkg(g)
			if d == nil || lib == "" && d.Str("pkgver") != pkgver ||
				lib != "" && !xbps.MatchStringInArray(d.GetArray("shlib-provides"), lib) {
				continue
			}
			if !slices.Contains(n.said[g], by) {
				n.said[g] = append(n.said[g], by)
				again = true
			}
		}
	}
	return again, exitOK
}

// brokenBy reads a line of xbps-remove that says that a removal breaks an
// installed package: which removal, or for want of which library.
func brokenBy(line string) (pkgver, broken, lib string) {
	line = strings.TrimPrefix(strings.TrimSpace(line), "ERROR: ")
	if a, b, ok := strings.Cut(line, " in transaction breaks installed pkg `"); ok {
		return a, strings.TrimSuffix(b, "'"), ""
	}
	if a, b, ok := strings.Cut(line, ": broken, unresolvable shlib `"); ok {
		return "", a, strings.TrimSuffix(b, "'")
	}
	return "", "", ""
}

// propertiesOf are the properties of a package file, nil when it cannot
// be read as one; nothing is said of that.
func propertiesOf(file string) *plist.Dict {
	f, err := openPackage(file)
	if err != nil {
		return nil
	}
	a, err := xbps.NewArchive(f, f)
	if err != nil {
		return nil
	}
	defer a.Close()
	for {
		hdr, err := a.Next()
		if err != nil {
			return nil
		}
		if strings.TrimPrefix(hdr.Name, ".") != "/props.plist" {
			continue
		}
		b, err := io.ReadAll(io.LimitReader(a, 64<<20))
		if err != nil {
			return nil
		}
		d, err := plist.InternalizeDict(b)
		if err != nil {
			return nil
		}
		return d
	}
}
