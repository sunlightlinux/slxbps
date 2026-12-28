package main

import (
	"slices"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// editDistance is the number of edits that make a b: a letter
// added, removed or changed, or two next to each other swapped, as
// typing errs ("fierfox" is one from "firefox").
func editDistance(a, b string) int {
	ra, rb := []rune(a), []rune(b)
	// Three rows: the one before the previous is for the swaps.
	prev2 := make([]int, len(rb)+1)
	prev := make([]int, len(rb)+1)
	cur := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
			if i > 1 && j > 1 && ra[i-1] == rb[j-2] && ra[i-2] == rb[j-1] {
				cur[j] = min(cur[j], prev2[j-2]+1)
			}
		}
		prev2, prev, cur = prev, cur, prev2
	}
	return prev[len(rb)]
}

// nearest returns, of the candidates, those with the fewest edits from
// name, at most most: each of them when several are as near, by name,
// so that the answer is not that of the order they come in.
func nearest(name string, candidates []string, most int) []string {
	var near []string
	for _, c := range candidates {
		switch d := editDistance(name, c); {
		case d > most:
		case d < most:
			near, most = []string{c}, d
		default:
			near = append(near, c)
		}
	}
	slices.Sort(near)
	return slices.Compact(near)
}

// similarNames returns, of the candidates, at most most that are a
// few edits from name, the closest first and then by name. Case does
// not count. How many edits are allowed grows with the name: one in a
// short name, which is otherwise close to too many.
func similarNames(name string, candidates []string, most int) []string {
	lower := strings.ToLower(name)
	reach := 1
	switch n := len([]rune(name)); {
	case n >= 10:
		reach = 3
	case n >= 5:
		reach = 2
	}
	type near struct {
		name string
		d    int
	}
	var found []near
	for _, c := range candidates {
		// A length that differs by more than the reach cannot be in
		// it; letters, as the distance counts them.
		if c == name || abs(utf8.RuneCountInString(c)-utf8.RuneCountInString(name)) > reach {
			continue
		}
		if d := editDistance(lower, strings.ToLower(c)); d <= reach {
			found = append(found, near{c, d})
		}
	}
	slices.SortFunc(found, func(a, b near) int {
		if a.d != b.d {
			return a.d - b.d
		}
		return strings.Compare(a.name, b.name)
	})
	var out []string
	for _, f := range found {
		if len(out) == most {
			break
		}
		if !slices.Contains(out, f.name) {
			out = append(out, f.name)
		}
	}
	return out
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// suggestMost is how many names one "did you mean" gives.
const suggestMost = 3

// noPackage says that there is no package of that name where the
// command was to look, with the names meant, and returns the status for
// it.
func (e *env) noPackage(pkg string) int {
	if from := e.opts["from"]; len(from) > 0 {
		where := "repository"
		if len(from) > 1 {
			where = "repositories"
		}
		e.errorf("no package %s in the %s %s", pkg, where, strings.Join(redact(from), ", "))
	} else if e.opts.has("available") {
		e.errorf("no package %s in the repositories", pkg)
	} else {
		e.errorf("no package %s, installed or in the repositories", pkg)
	}
	e.didYouMean([]string{pkg}, false)
	return int(syscall.ENOENT)
}

// notInstalled says that no package of that name is installed, with the
// names of installed ones meant, and returns the status for it.
func (e *env) notInstalled(pkg string) int {
	e.errorf("%s is not installed", pkg)
	e.didYouMean([]string{pkg}, true)
	return int(syscall.ENOENT)
}

// didYouMean says, for each of names that is no package, the package
// names it is close to: installed ones, or with installedOnly false,
// those of the repositories too, or alone with --available. It is for after a failure: the
// indexes are read only then. A pattern, a file or a virtual package
// is left out.
func (e *env) didYouMean(names []string, installedOnly bool) {
	if stopAsked() != nil {
		return
	}
	h, err := e.handle()
	if err != nil {
		return
	}
	var candidates []string
	if installedOnly || !e.opts.has("available") {
		if cur, _, err := e.snapshot(); err == nil {
			candidates = cur.Names()
		}
	}
	if !installedOnly {
		h = e.repositories(h)
		h.RpoolForeach(func(r *xbps.Repo, _ *bool) int {
			if r.Idx != nil {
				candidates = append(candidates, r.Idx.Keys()...)
			}
			return 0
		})
	}
	for _, name := range names {
		if name == "" || strings.ContainsAny(name, "/<>=*?[") || strings.HasSuffix(name, ".xbps") || slices.Contains(candidates, name) {
			continue
		}
		if !installedOnly {
			if d, _ := h.RpoolGetVirtualpkg(name); d != nil {
				continue
			}
		}
		if near := similarNames(name, candidates, suggestMost); len(near) > 0 {
			e.errorf("%s: did you mean %s?", name, visible(orList(near)))
		}
	}
}

// orList is "a", "a or b", "a, b or c".
func orList(s []string) string {
	if len(s) < 2 {
		return strings.Join(s, "")
	}
	return strings.Join(s[:len(s)-1], ", ") + " or " + s[len(s)-1]
}
