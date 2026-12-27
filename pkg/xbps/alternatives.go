package xbps

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/internal/cpath"
	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// alternativesKey is the entry of the package database that holds, for
// every alternatives group, the packages providing it; the first one is
// the group's current provider.
const alternativesKey = "_XBPS_ALTERNATIVES_"

// underRoot says whether path, which the kernel resolves from the root
// directory, stays inside it: no ".." above it, no symlink on the way
// that leads out of it. The last component is looked at as a symlink
// only with follow. What is not there yet counts as a directory, which
// is what gets made; what cannot be read is outside. Nothing is outside
// the root directory "/".
func (h *Handle) underRoot(path string, follow bool) bool {
	if h.Rootdir == "/" {
		return true
	}
	var at []string // where the walk is, below the root directory
	todo := strings.Split(path, "/")
	for links := 0; len(todo) > 0; {
		c := todo[0]
		todo = todo[1:]
		switch c {
		case "", ".":
			continue
		case "..":
			if len(at) == 0 {
				return false
			}
			at = at[:len(at)-1]
			continue
		}
		at = append(at, c)
		if len(todo) == 0 && !follow {
			break
		}
		tgt, err := os.Readlink(h.Rootdir + "/" + strings.Join(at, "/"))
		if err != nil {
			switch errno(err) {
			case syscall.EINVAL, syscall.ENOENT, syscall.ENOTDIR:
				// Not a symlink, or not there.
				continue
			}
			// It cannot be told where this leads: the path as
			// followed here may be longer than a path can be
			// while the kernel follows the short one.
			return false
		}
		if links++; links > 40 {
			return false
		}
		at = at[:len(at)-1]
		if strings.HasPrefix(tgt, "/") {
			// The kernel starts again at its own root. The root
			// directory may be named as it was given or, when
			// that name is itself a symlink, by its real path;
			// a link that names it through yet another symlink
			// counts as leading out.
			root := h.Rootdir
			if tgt != root && !strings.HasPrefix(tgt, root+"/") {
				real, err := filepath.EvalSymlinks(h.Rootdir)
				if err != nil || real == "/" || tgt != real && !strings.HasPrefix(tgt, real+"/") {
					return false
				}
				root = real
			}
			at, tgt = at[:0], tgt[len(root):]
		}
		todo = append(strings.Split(tgt, "/"), todo...)
	}
	return true
}

// removeAltSymlinks is remove_symlinks(): remove the links of one
// group. Only symlinks are removed; anything else found in their place
// is left alone, and so is a link that would be outside the root
// directory, which upstream removes.
func (h *Handle) removeAltSymlinks(a *plist.Array, grname string) {
	for _, alt := range a.Strings() {
		l, tgt, ok := strings.Cut(alt, ":")
		if !ok {
			continue
		}
		var lnk string
		if !strings.HasPrefix(l, "/") {
			lnk = h.Rootdir + cpath.Dirname(tgt) + "/" + l
		} else {
			lnk = h.Rootdir + l
		}
		// For a relative link with a relative target upstream's path
		// has no slash after the root directory ("%s%s/%s"): it
		// names nothing below it, and may name a symlink of a
		// directory beside it. Such a path is not looked at.
		if at := lnk[len(h.Rootdir):]; h.Rootdir != "/" && at[0] != '/' || !h.underRoot(at, false) {
			Dbgf("alternatives group '%s': symlink %s is outside the root directory, not removed\n", grname, l)
			continue
		}
		st, err := os.Lstat(lnk)
		if err != nil || st.Mode()&os.ModeSymlink == 0 {
			continue
		}
		h.setCbState(CbStateAltgroupLinkRemoved, 0, "",
			"Removing '%s' alternatives group symlink: %s", grname, l)
		os.Remove(lnk)
	}
}

// createAltSymlinks is create_symlinks(): make the links of one group.
// Each entry is "link:target"; a relative link lives in the directory
// of its target, and an absolute target is written relative to the
// link, so the links hold under any root directory. It returns 0, an
// errno, or -1 when an entry is not "link:target" or the symlink itself
// cannot be made, as upstream 0.60.7 (which returns EINVAL for the
// first only since commit 7553cb70). An entry whose link, or whose
// target's directory, would be outside the root directory is refused
// with EPERM before anything is made; upstream makes them where the
// path leads.
func (h *Handle) createAltSymlinks(a *plist.Array, grname string) int {
	for _, alternative := range a.Strings() {
		// strtok(): empty fields do not count.
		var toks []string
		for _, t := range strings.Split(alternative, ":") {
			if t != "" {
				toks = append(toks, t)
			}
		}
		if len(toks) < 2 {
			return -1
		}
		tok1, target := toks[0], toks[1]
		dir := cpath.Dirname(target)
		var linkpath string
		if !strings.HasPrefix(tok1, "/") {
			linkpath = h.Rootdir + "/" + dir + "/" + tok1
		} else {
			linkpath = h.Rootdir + "/" + tok1
		}
		// The path the link is made at is the normalized one when
		// the target is absolute.
		made := linkpath[len(h.Rootdir):]
		if strings.HasPrefix(target, "/") {
			made = cpath.Norm(made)
		}
		if !h.underRoot(dir, true) || !h.underRoot(linkpath[len(h.Rootdir):], false) || !h.underRoot(made, false) {
			Errorf("alternatives group '%s': symlink %s -> %s would be made outside the root directory\n",
				grname, tok1, target)
			return int(syscall.EPERM)
		}
		// Both directories are created: the links may dangle.
		dir = h.Rootdir + "/" + dir
		if err := os.MkdirAll(dir, 0o755); err != nil {
			Dbgf("failed to create target dir '%s' for group '%s': %s\n",
				dir, grname, Strerror(errno(err)))
			return int(errno(err))
		}
		dir = cpath.Dirname(linkpath)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			Dbgf("failed to create symlink dir '%s' for group '%s': %s\n",
				dir, grname, Strerror(errno(err)))
			return int(errno(err))
		}
		h.setCbState(CbStateAltgroupLinkAdded, 0, "",
			"Creating '%s' alternatives group symlink: %s -> %s", grname, tok1, target)
		if strings.HasPrefix(target, "/") {
			// Upstream normalizes the link's path in place, so the
			// normalized one is what gets created.
			from := cpath.Norm(linkpath[len(h.Rootdir):])
			linkpath = h.Rootdir + from
			target = cpath.Rel(from, cpath.Norm(target))
		}
		syscall.Unlink(linkpath)
		if err := os.Symlink(target, linkpath); err != nil {
			Dbgf("failed to create alt symlink '%s' for group '%s': %s\n",
				linkpath, grname, Strerror(errno(err)))
			return -1
		}
	}
	return 0
}

// AlternativesSet is xbps_alternatives_set(): make pkgname the current
// provider of group, or of every group it provides when group is nil.
// The package database must be loaded and locked; the caller flushes
// it. It returns 0, an errno (ENOENT when there is nothing to set), or
// -1.
func (h *Handle) AlternativesSet(pkgname string, group *string) int {
	// Upstream asks only whether there is something under the key: where
	// that is no dictionary, no group is found in it and nothing is done.
	if h.pkgdb.Get(alternativesKey) == nil {
		return int(syscall.ENOENT)
	}
	alternatives := h.pkgdb.GetDict(alternativesKey)
	pkgd := h.PkgdbGetPkg(pkgname)
	if pkgd == nil {
		return int(syscall.ENOENT)
	}
	pkgAlternatives := pkgd.GetDict("alternatives")
	if pkgAlternatives.Len() == 0 {
		return int(syscall.ENOENT)
	}
	if group != nil && pkgAlternatives.Get(*group) == nil {
		return int(syscall.ENOENT)
	}
	pkgver := pkgd.Str("pkgver")
	rv := 0
	for _, keyname := range pkgAlternatives.Keys() {
		if group != nil && keyname != *group {
			continue
		}
		array := alternatives.GetArray(keyname)
		if array == nil {
			continue
		}
		// Remove the links of the provider being replaced.
		if prev, ok := array.GetString(0); ok && prev != pkgname {
			if prevAlts := h.PkgdbGetPkg(prev).GetDict("alternatives"); prevAlts.Len() != 0 {
				h.removeAltSymlinks(prevAlts.GetArray(keyname), keyname)
			}
		}
		// Put this package at the head of the group.
		RemoveStringFromArray(array, pkgname)
		array.AddFirst(plist.String(pkgname))
		h.setCbState(CbStateAltgroupAdded, 0, "",
			"%s: applying '%s' alternatives group", pkgver, keyname)
		rv = h.createAltSymlinks(pkgAlternatives.GetArray(keyname), keyname)
		if rv != 0 || group != nil {
			break
		}
	}
	return rv
}

// switchAltGroup is switch_alt_group(): apply group grpn as package
// pkgn provides it. It returns that package's alternatives too.
func (h *Handle) switchAltGroup(grpn, pkgn string) (*plist.Dict, int) {
	h.setCbState(CbStateAltgroupSwitched, 0, "",
		"Switched '%s' alternatives group to '%s'", grpn, pkgn)
	pkgalts := h.PkgdbGetPkg(pkgn).GetDict("alternatives")
	return pkgalts, h.createAltSymlinks(pkgalts.GetArray(grpn), grpn)
}

// AlternativesUnregister is xbps_alternatives_unregister(): pkgd is
// being removed, or updated when it carries "alternatives-update". Its
// links go where it is the current provider, and on removal the next
// provider of each group takes over.
func (h *Handle) AlternativesUnregister(pkgd *plist.Dict) int {
	alternatives := h.pkgdb.GetDict(alternativesKey)
	if alternatives == nil {
		return 0
	}
	pkgAlternatives := pkgd.GetDict("alternatives")
	if pkgAlternatives.Len() == 0 {
		return 0
	}
	pkgver, pkgname := pkgd.Str("pkgver"), pkgd.Str("pkgname")
	update, _ := pkgd.GetBool("alternatives-update")
	for _, keyname := range pkgAlternatives.Keys() {
		array := alternatives.GetArray(keyname)
		if array == nil {
			continue
		}
		first, _ := array.GetString(0)
		current := first == pkgname
		if current {
			h.removeAltSymlinks(pkgAlternatives.GetArray(keyname), keyname)
		}
		if !update {
			h.setCbState(CbStateAltgroupRemoved, 0, "",
				"%s: unregistered '%s' alternatives group", pkgver, keyname)
			RemoveStringFromArray(array, pkgname)
			if s, ok := array.GetString(0); ok {
				first = s
			}
		}
		if array.Len() == 0 {
			alternatives.Remove(keyname)
			continue
		}
		if update || !current {
			continue
		}
		// The next provider takes the group over. As upstream, its
		// alternatives are what the rest of the loop looks at.
		alts, rv := h.switchAltGroup(keyname, first)
		pkgAlternatives = alts
		if rv != 0 {
			break
		}
	}
	return 0
}

// pruneAltgroup is prune_altgroup(): an update of pkgname no longer
// provides group keyname.
func (h *Handle) pruneAltgroup(repod *plist.Dict, pkgname, pkgver, keyname string) {
	h.setCbState(CbStateAltgroupRemoved, 0, "",
		"%s: unregistered '%s' alternatives group", pkgver, keyname)
	alternatives := h.pkgdb.GetDict(alternativesKey)
	array := alternatives.GetArray(keyname)
	curpkg, ok := array.GetString(0)
	if !ok {
		return
	}
	current := curpkg == pkgname
	RemoveStringFromArray(array, pkgname)
	n := array.Len()
	if n == 0 {
		// It was the last provider: the group goes.
		alternatives.Remove(keyname)
		return
	}
	if !current {
		return
	}
	if repod.GetArray("run_depends").Len() == 0 && repod.GetArray("shlib-requires").Len() == 0 {
		// No dependencies: a package that was removed from the
		// repository and left as an empty one. The first provider
		// left takes over.
		newpkg, _ := array.GetString(0)
		h.switchAltGroup(keyname, newpkg)
		return
	}
	// A transitional package replacing the original: the package that
	// replaces it registered the group last.
	newpkg, _ := array.GetString(n - 1)
	RemoveStringFromArray(array, newpkg)
	array.AddFirst(plist.String(newpkg))
	h.switchAltGroup(keyname, newpkg)
}

// removeAltObsoletes is remove_obsoletes(): compare the alternatives of
// the installed pkgname with those of the version in repod.
func (h *Handle) removeAltObsoletes(pkgname, pkgver string, pkgdbAlts, repod *plist.Dict) {
	pkgdAlts := h.PkgdbGetPkg(pkgname).GetDict("alternatives")
	if pkgdAlts == nil {
		return
	}
	repodAlts := repod.GetDict("alternatives")
	for _, keyname := range pkgdAlts.Keys() {
		array := pkgdAlts.GetArray(keyname)
		arrayRepo := repodAlts.GetArray(keyname)
		if array == nil || arrayRepo == nil || !plist.Equal(array, arrayRepo) {
			if array2 := pkgdbAlts.GetArray(keyname); array2 != nil {
				if first, _ := array2.GetString(0); first == pkgname {
					h.removeAltSymlinks(arrayRepo, keyname)
				}
			}
		}
		if arrayRepo.Len() == 0 {
			h.pruneAltgroup(repod, pkgname, pkgver, keyname)
		}
	}
}

// AlternativesRegister is xbps_alternatives_register(): pkgRepod is
// being installed or updated. A group nobody provided is applied; one
// that has a provider only gains this package, at the end.
func (h *Handle) AlternativesRegister(pkgRepod *plist.Dict) int {
	if h.pkgdb == nil {
		return int(syscall.EINVAL)
	}
	alternatives := h.pkgdb.GetDict(alternativesKey)
	if alternatives == nil {
		alternatives = plist.NewDict()
		h.pkgdb.Set(alternativesKey, alternatives)
	}
	pkgver, pkgname := pkgRepod.Str("pkgver"), pkgRepod.Str("pkgname")
	h.removeAltObsoletes(pkgname, pkgver, alternatives, pkgRepod)

	pkgAlternatives := pkgRepod.GetDict("alternatives")
	for _, keyname := range pkgAlternatives.Keys() {
		array := alternatives.GetArray(keyname)
		if array != nil {
			if MatchStringInArray(array, pkgname) {
				if first, _ := array.GetString(0); first != pkgname {
					// Another package is the current provider.
					continue
				}
				// Already the provider: the links may have changed.
				if rv := h.createAltSymlinks(pkgAlternatives.GetArray(keyname), keyname); rv != 0 {
					return rv
				}
			} else {
				array.AddString(pkgname)
				h.setCbState(CbStateAltgroupAdded, 0, "",
					"%s: registered '%s' alternatives group", pkgver, keyname)
			}
			continue
		}
		array = plist.NewArray()
		array.AddString(pkgname)
		alternatives.Set(keyname, array)
		h.setCbState(CbStateAltgroupAdded, 0, "",
			"%s: registered '%s' alternatives group", pkgver, keyname)
		if rv := h.createAltSymlinks(pkgAlternatives.GetArray(keyname), keyname); rv != 0 {
			return rv
		}
	}
	return 0
}
