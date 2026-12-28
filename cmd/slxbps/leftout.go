package main

import (
	"bytes"
	"io"
	"path/filepath"
	"strings"

	"github.com/sunlightlinux/slxbps/internal/fnmatch"
	"github.com/sunlightlinux/slxbps/internal/settings"
)

// jsonLeftOut is what list-upgrades gives with --json when there is no
// upgrade because of what is left out of it.
type jsonLeftOut struct {
	Error    string         `json:"error"`
	Excluded []jsonExcluded `json:"excluded"`
}

// jsonExcluded is a package that is left out and that the upgrade needs.
type jsonExcluded struct {
	Package string `json:"package"`
	Needed  string `json:"needed"` // the dependency, as "foo>=1.1_1"
	By      string `json:"by"`     // what leaves it out, as the user wrote it
}

// leavesOut writes down why each package is left out of the upgrade: by
// its name in --exclude, or by the first pattern that it matches.
func (e *env) leavesOut(rootdir string, named, fromFiles, ofSettings, names []string) {
	first := func(patterns []string, name string) string {
		for _, p := range patterns {
			if fnmatch.Match(p, name, 0) {
				return p
			}
		}
		return ""
	}
	e.leftOut = map[string]string{}
	for _, n := range names {
		if p := first(ofSettings, n); p != "" {
			e.leftOut[n] = "exclude=" + p + " in " + filepath.Join(rootdir, settings.Path)
		}
		if p := first(fromFiles, n); p != "" {
			e.leftOut[n] = "--exclude-from, with " + p
		}
	}
	for _, n := range named {
		e.leftOut[n] = "--exclude " + n
	}
}

// saysNeeded looks through what xbps-install wrote before it failed for
// dependencies that nothing gives ("MISSING: foo>=1.1_1"), and says of
// each that names a package left out that this is why: XBPS does not,
// and what is in the settings is easily forgotten.
func (e *env) saysNeeded(said string) {
	for _, l := range strings.Split(said, "\n") {
		dep, ok := strings.CutPrefix(strings.TrimSuffix(l, "\r"), "MISSING: ")
		if !ok {
			continue
		}
		name := namesIn([]string{dep})[0]
		by, ok := e.leftOut[name]
		if !ok {
			continue
		}
		e.errorf("%s is needed for the upgrade, and %s is left out of it by %s", dep, name, by)
		e.needed = append(e.needed, jsonExcluded{Package: name, Needed: dep, By: by})
	}
}

// capture runs a tool and returns what it wrote to standard output.
func (e *env) capture(tool string, args []string) (string, int) {
	var b, said bytes.Buffer
	if tool != "xbps-install" || len(e.leftOut) == 0 {
		rv := e.run(tool, args, &b)
		return b.String(), rv
	}
	rv := e.run(tool, args, &apart{&b, io.MultiWriter(e.stderr, &said)})
	if rv != exitOK {
		e.saysNeeded(said.String())
	}
	return b.String(), rv
}
