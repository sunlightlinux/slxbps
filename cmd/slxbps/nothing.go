package main

import (
	"slices"
	"strings"

	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// orSayNothing does what op does. The tools say nothing where there is
// nothing to do, and end with 0: a user who sees an empty answer does not
// know whether the command worked. When op ended well and changed no
// package, nothing says what there is to be said, or "" for it is not so.
//
// On a terminal only, as what record adds: a script is told by the
// status, and has the output of the tools as it is.
func (e *env) orSayNothing(op func() int, nothing func() string) int {
	if !isTerminal(e.stdout) || e.opts.has("json") {
		return op()
	}
	before, _, err := e.snapshot()
	rv := op()
	if err != nil || rv != exitOK || stopped() != nil {
		return rv
	}
	if after, _, err := e.snapshot(); err != nil || !after.Equal(before) {
		return rv
	}
	if s := nothing(); s != "" && stopped() == nil {
		e.sayf("%s\n", s)
	}
	return rv
}

// nothingToUpgrade says that no package has an update, or that those
// with one are on hold or left out. An upgrade that was asked about and
// not wanted has changed nothing either: a dry run tells the two apart.
func (e *env) nothingToUpgrade() string {
	names, rv := e.excluded(nil)
	if rv != exitOK {
		return ""
	}
	back, rv := e.asIfHeld(names)
	if rv != exitOK {
		return ""
	}
	defer back()
	out, rv := e.capture("xbps-install", append(upgradeArgs(e, nil, false), dryRunOf(e)...))
	if rv != 0 {
		return ""
	}
	lines, _ := planLines(out)
	var held []string
	for _, l := range lines {
		if l[1] != "hold" {
			return ""
		}
		name, _ := xbps.PkgName(l[0])
		held = append(held, name)
	}
	if len(held) == 0 {
		return "Every package is up to date."
	}
	slices.Sort(held)
	return "Every package is up to date, but those on hold or left out: " + strings.Join(held, " ") + "."
}

// dryRunOf is the option for a dry run, where toolArgs has not given it.
func dryRunOf(e *env) []string {
	if e.opts.has("dry-run") {
		return nil
	}
	return []string{"-n"}
}
