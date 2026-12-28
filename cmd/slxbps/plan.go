package main

import (
	"os"
	"strconv"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// upgrades asks xbps-install what an upgrade would do. Its dry run
// prints a line for each package: pkgver, action, architecture,
// repository, installed size, download size.
func upgrades(e *env) ([][]string, int) {
	if e.opts.has("sync") && e.opts.has("dry-run") {
		e.dryRunFetchesNothing()
	} else if e.opts.has("sync") {
		// A run of its own: xbps-install does not fetch the indexes in
		// a dry run, whatever -S says, and would list what the old ones
		// have. What it prints is not part of the list and goes to
		// standard error, where a question about a new key is seen.
		if rv := e.fetchIndexes(e.stderr); rv != 0 {
			return nil, rv
		}
	}
	// What is left out is on hold for the upgrade; here, for what the
	// dry run is shown.
	names, rv := e.excluded(nil)
	if rv != exitOK {
		return nil, rv
	}
	back, rv := e.asIfHeld(names)
	if rv != exitOK {
		return nil, rv
	}
	defer back()
	args := e.toolArgs("xbps-install", "-u", "-n")
	out, rv := e.capture("xbps-install", args)
	if rv == int(syscall.EBUSY) {
		// The xbps package comes first and alone; show that.
		out, rv = e.capture("xbps-install", append(args, "xbps"))
	}
	// Other lines come on standard output too, the one that says a
	// repository is being updated among them.
	lines, _ := planLines(out)
	return lines, rv
}

// planHeader heads the table of what a transaction would do.
var planHeader = []string{"PACKAGE", "INSTALLED", "NEW", "ACTION", "REPOSITORY"}

// planLines takes, out of what a tool printed in a dry run, the lines
// that say what it would do, "pkgver action arch repository
// installed-size download-size", and gives back the others.
func planLines(out string) (lines [][]string, rest []string) {
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) >= 4 {
			if _, ok := xbps.PkgName(f[0]); ok {
				// The directory of a repository may have a space in
				// its name: it is what is between the architecture
				// and the two sizes.
				if p, n := strings.SplitN(l, " ", 4), len(f); n > 6 && len(p) == 4 {
					sizes := f[n-2] + " " + f[n-1]
					if repo, ok := strings.CutSuffix(p[3], " "+sizes); ok {
						f = []string{p[0], p[1], p[2], repo, f[n-2], f[n-1]}
					}
				}
				lines = append(lines, f)
				continue
			}
		}
		if l != "" {
			rest = append(rest, l)
		}
	}
	return lines, rest
}

// plan makes of such lines the rows of a table, the same as a
// document, and the sentence that sums them up.
//
// With fetchOnly the packages are downloaded and not installed: the
// disk of the system gains nothing.
func plan(e *env, lines [][]string, fetchOnly bool) (rows [][]string, list []jsonUpgrade, sum string, rv int) {
	cur, _, err := e.snapshot()
	if err != nil {
		e.errorf("%v", err)
		return nil, nil, "", exitFailure
	}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return nil, nil, "", exitFailure
	}
	list = []jsonUpgrade{}
	// What is fetched, and what the disk has more (or less)
	// afterwards: the new sizes less those of the versions
	// that go.
	var download, disk int64
	for _, f := range lines {
		name, _ := xbps.PkgName(f[0])
		ver, _ := xbps.PkgVersion(f[0])
		old, installed := "-", ""
		if p, ok := cur[name]; ok {
			old, _ = xbps.PkgVersion(p.Pkgver)
			installed = old
		}
		// The line is "pkgver action arch repository
		// installed-size download-size".
		var isize, dsize int64
		if len(f) >= 6 {
			isize, _ = strconv.ParseInt(f[4], 10, 64)
			dsize, _ = strconv.ParseInt(f[5], 10, 64)
		}
		if isize < 0 || dsize < 0 {
			isize, dsize = 0, 0
		}
		var was int64
		if d := h.PkgdbGetPkg(name); d != nil {
			if n, ok := d.GetNumber("installed_size"); ok {
				was = n.Int64()
			}
		}
		switch f[1] {
		case "install", "update", "downgrade", "reinstall":
			// Fetched is what comes from a remote repository
			// and is not in the cache already.
			// (In the cache with its signature: the tool
			// fetches again one that has none.)
			if !xbps.IsRemote(f[3]) {
				dsize = 0
			} else if c := cachedPackage(h, f[0]); c != "" {
				if _, err := os.Stat(c + ".sig2"); err == nil {
					dsize = 0
				}
			}
			download += dsize
			disk += isize - was
		case "remove":
			disk -= was
		}
		// In the table: a package that goes has no new version, one
		// that is only fetched is not installed, and a repository
		// made for this run of package files is no place to name.
		action, newver, from := f[1], ver, redactURL(f[3])
		if action == "remove" {
			newver = "-"
		}
		if fetchOnly && action != "hold" {
			action = "download"
		}
		for _, t := range e.tempRepos {
			if from == t {
				from = "(package file)"
			}
		}
		rows = append(rows, []string{name, old, newver, action, from})
		list = append(list, jsonUpgrade{Name: name, Installed: installed, New: ver, Action: f[1], Repository: redactURL(f[3]), DownloadSize: dsize, InstalledSize: isize})
	}
	sum = plural(len(rows), "package") + "; " + size(download) + " to download"
	switch {
	case fetchOnly:
	case disk > 0:
		sum += "; " + size(disk) + " more on disk afterwards"
	case disk < 0:
		sum += "; " + size(-disk) + " less on disk afterwards"
	}
	return rows, list, sum, exitOK
}

// upgradeInfoHeader is the table of list-upgrades --install-info.
var upgradeInfoHeader = []string{"PACKAGE", "INSTALLED", "NEW", "ACTION", "REASON", "FLAGS", "DATE", "FROM"}

// upgradesInstallInfo gives each package of list that is installed
// what list-installed --install-info says of it.
func upgradesInstallInfo(e *env, list []jsonUpgrade) int {
	cur, _, err := e.snapshot()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	for i, u := range list {
		if p, ok := cur[u.Name]; ok {
			info := installInfo(h, toJSONPkg(u.Name, p))
			list[i].InstallInfo = &info
		}
	}
	return exitOK
}

// upgradeInfoRows are the rows of list-upgrades --install-info.
func upgradeInfoRows(list []jsonUpgrade) [][]string {
	rows := make([][]string, 0, len(list))
	for _, u := range list {
		reason, flags, date, repo := installInfoCells(u.InstallInfo)
		installed := u.Installed
		if installed == "" {
			installed = "-"
		}
		rows = append(rows, []string{u.Name, installed, u.New, u.Action, reason, flags, date, repo})
	}
	return rows
}

// describeUpgrades fills in, for each package that comes, what the
// index of its repository says of it: the very package the tool
// planned, by its version and its repository. One that goes has
// nothing to tell.
func describeUpgrades(e *env, list []jsonUpgrade) int {
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	// The repositories are opened as they are gone through: one the
	// tool named is found among them.
	repos := map[string]*xbps.Repo{}
	h.RpoolForeach(func(r *xbps.Repo, _ *bool) int {
		repos[redactURL(r.URI)] = r
		return 0
	})
	for i, u := range list {
		if u.Action == "remove" || u.Action == "hold" {
			continue
		}
		d, _ := repos[u.Repository].GetPkg(u.Name + "-" + u.New)
		if d == nil {
			continue
		}
		list[i].ShortDesc, list[i].Homepage, list[i].Changelog = d.Str("short_desc"), d.Str("homepage"), d.Str("changelog")
	}
	return exitOK
}
