package main

import (
	"sort"
	"strings"
	"time"

	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// jsonInstalled is list-installed --json: the packages of the package
// database, or the subset that mode, an option of xbps-query, names.
func jsonInstalled(e *env, mode string) int {
	list, rv := installedSubset(e, mode)
	if rv != exitOK {
		return rv
	}
	return e.jsonOut(list)
}

// jsonSized is a package of list-installed --size.
type jsonSized struct {
	jsonPkg
	InstalledSize int64 `json:"installed_size"`
}

// installedBySize is list-installed --size: the subset with the
// installed size of each, as the package database has it from the
// package, the largest first.
func installedBySize(e *env, mode string) int {
	pkgs, rv := installedSubset(e, mode)
	if rv != exitOK {
		return rv
	}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	list := []jsonSized{}
	var total int64
	for _, p := range pkgs {
		var n int64
		if d := h.PkgdbGetPkg(p.Name); d != nil {
			if num, ok := d.GetNumber("installed_size"); ok {
				n = num.Int64()
			}
		}
		list = append(list, jsonSized{p, n})
		total += n
	}
	// Names are in byte order already: that is the order among equals.
	sort.SliceStable(list, func(i, j int) bool { return list[i].InstalledSize > list[j].InstalledSize })
	if e.opts.has("json") {
		return e.jsonOut(list)
	}
	rows := make([][]string, 0, len(list))
	for _, p := range list {
		rows = append(rows, []string{p.Pkgver, size(p.InstalledSize)})
	}
	e.table([]string{"PACKAGE", "SIZE"}, rows)
	e.printf("\n%s, %s\n", plural(len(list), "package"), size(total))
	return exitOK
}

// jsonNeeded is a package of list-installed --needed-by.
type jsonNeeded struct {
	jsonPkg
	// NeededBy goes from a package installed on request to what needs
	// this one directly; empty when no such package needs it.
	NeededBy []string `json:"needed_by"`
}

// installedNeededBy is list-installed --needed-by: the subset, each
// with the nearest package installed on request that needs it, and the
// dependencies on the way, as "why" finds them.
func installedNeededBy(e *env, mode string) int {
	pkgs, rv := installedSubset(e, mode)
	if rv != exitOK {
		return rv
	}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	list := []jsonNeeded{}
	rows := make([][]string, 0, len(pkgs))
	for _, p := range pkgs {
		chain, cell := []string{}, "-"
		if c := requesters(h, p.Pkgver, true); len(c) > 0 {
			// The chain ends with the package itself.
			chain = c[0][:len(c[0])-1]
			cell = strings.Join(chain, " -> ")
		}
		list = append(list, jsonNeeded{p, chain})
		rows = append(rows, []string{p.Pkgver, cell})
	}
	if e.opts.has("json") {
		return e.jsonOut(list)
	}
	e.table([]string{"PACKAGE", "NEEDED BY"}, rows)
	return exitOK
}

// installedLong is list-installed --long: the subset, each described
// from the package database.
func installedLong(e *env, mode string) int {
	pkgs, rv := installedSubset(e, mode)
	if rv != exitOK {
		return rv
	}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	list := []jsonDescribed{}
	for _, p := range pkgs {
		d := h.PkgdbGetPkg(p.Name)
		list = append(list, jsonDescribed{p, d.Str("short_desc"), d.Str("homepage"), d.Str("changelog")})
	}
	if e.opts.has("json") {
		return e.jsonOut(list)
	}
	for i, p := range list {
		if i > 0 {
			e.printf("\n")
		}
		e.printDescribed(p.Pkgver, p.ShortDesc, p.Homepage, p.Changelog)
	}
	return exitOK
}

// jsonDated is a package of list-installed --date.
type jsonDated struct {
	jsonPkg
	InstallDate string `json:"install_date"`
}

// installDateStamp is the date and hour of a package's install-date,
// which the tools write as "2006-01-02 15:04 MST", in the time of the
// system that installed it.
const installDateStamp = "2006-01-02 15:04"

// installedByDate lists the packages, or a subset of them, with the
// time the package database has for each: when that version was
// installed. The latest first; those without a time (a database
// written with --reproducible has none) last.
func installedByDate(e *env, mode string) int {
	pkgs, rv := installedSubset(e, mode)
	if rv != exitOK {
		return rv
	}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	list := []jsonDated{}
	when := map[string]time.Time{}
	for _, p := range pkgs {
		date := ""
		if d := h.PkgdbGetPkg(p.Name); d != nil {
			date, _ = d.GetString("install-date")
		}
		// A time that cannot be read is shown and sorts as none. The
		// zone is a name ("EET") or an offset ("+0330") and tells
		// little here: times are compared as written, date and hour,
		// which is their order on a system that kept its zone.
		if len(date) >= len(installDateStamp) {
			if t, err := time.Parse(installDateStamp, date[:len(installDateStamp)]); err == nil {
				when[p.Name] = t
			}
		}
		list = append(list, jsonDated{p, date})
	}
	// Names are in byte order already: that is the order among equals.
	sort.SliceStable(list, func(i, j int) bool { return when[list[i].Name].After(when[list[j].Name]) })
	if e.opts.has("json") {
		return e.jsonOut(list)
	}
	rows := make([][]string, 0, len(list))
	for _, p := range list {
		date := p.InstallDate
		if date == "" {
			date = "-"
		}
		rows = append(rows, []string{p.Pkgver, date})
	}
	e.table([]string{"PACKAGE", "INSTALLED"}, rows)
	return exitOK
}

// installedInfo is list-installed --install-info: for each package
// of the subset, by name, its version, whether it was asked for or
// came as a dependency, whether it is on hold or locked to its
// repository, when it was installed or last updated, and the
// repository it came from, all as the package database has them.
func installedInfo(e *env, mode string) int {
	pkgs, rv := installedSubset(e, mode)
	if rv != exitOK {
		return rv
	}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	list := []jsonInstallInfo{}
	for _, p := range pkgs {
		list = append(list, installInfo(h, p))
	}
	if e.opts.has("json") {
		return e.jsonOut(list)
	}
	rows := make([][]string, 0, len(list))
	for _, p := range list {
		reason, flags, date, repo := installInfoCells(&p)
		rows = append(rows, []string{p.Name, p.Version, reason, flags, date, repo})
	}
	e.table([]string{"PACKAGE", "VERSION", "REASON", "FLAGS", "INSTALLED", "REPOSITORY"}, rows)
	return exitOK
}

// installInfo is p with when it was installed or last updated and
// the repository it came from, as the package database has them.
func installInfo(h *xbps.Handle, p jsonPkg) jsonInstallInfo {
	i := jsonInstallInfo{jsonPkg: p}
	if d := h.PkgdbGetPkg(p.Name); d != nil {
		i.InstallDate, _ = d.GetString("install-date")
		i.Repository = redactURL(d.Str("repository"))
	}
	return i
}

// installInfoCells are the cells of a table of --install-info for p:
// why it was installed, its hold and lock, when, and from where; "-"
// for each when p is nil, a package not installed.
func installInfoCells(p *jsonInstallInfo) (reason, flags, date, repo string) {
	if p == nil {
		return "-", "-", "-", "-"
	}
	dash := func(s string) string {
		if s == "" {
			return "-"
		}
		return s
	}
	reason = "manual"
	if p.Automatic {
		reason = "auto"
	}
	var f []string
	if p.Hold {
		f = append(f, "hold")
	}
	if p.Repolock {
		f = append(f, "repolock")
	}
	return reason, dash(strings.Join(f, ",")), dash(p.InstallDate), dash(p.Repository)
}

// installedFilter is what --from and --unavailable leave of the
// installed packages, whatever the subset: a function of the name.
func installedFilter(e *env) (func(name string) bool, int) {
	from, unavailable := e.opts["from"], e.opts.has("unavailable")
	if len(from) == 0 && !unavailable {
		return func(string) bool { return true }, exitOK
	}
	h, err := e.database()
	if err != nil {
		e.errorf("%v", err)
		return nil, exitFailure
	}
	cameFrom := func(name string) string { return h.PkgdbGetPkg(name).Str("repository") }

	// A repository no longer configured is known by its URL, which the
	// packages that came from it have.
	recorded := map[string]bool{}
	if len(from) > 0 {
		h.PkgdbForeach(func(d *plist.Dict, _ string, _ *bool) int {
			recorded[d.Str("repository")] = true
			return 0
		})
	}
	wanted := map[string]bool{}
	for _, n := range from {
		if n != "" && recorded[n] {
			wanted[n] = true
			continue
		}
		url, rv := e.repositoryURL(n)
		if rv != exitOK {
			return nil, rv
		}
		wanted[url] = true
	}

	available := map[string]bool{}
	if unavailable {
		if e.noRepositories() {
			return nil, exitFailure
		}
		// RpoolForeach drops from the list what it cannot open. Without
		// one of the indexes, all that repository has would be listed.
		uris := append([]string{}, h.Repositories...)
		repos := e.repositories(h)
		repos.RpoolForeach(func(r *xbps.Repo, _ *bool) int {
			for _, name := range r.Idx.Keys() {
				available[name] = true
			}
			return 0
		})
		if !e.indexed(repos, uris) {
			return nil, exitFailure
		}
	}
	return func(name string) bool {
		return (len(from) == 0 || wanted[cameFrom(name)]) && (!unavailable || !available[name])
	}, exitOK
}

// installedSubset is the packages of the package database, or the
// subset that mode, an option of xbps-query, names, less what --from
// and --unavailable leave out; by name.
func installedSubset(e *env, mode string) ([]jsonPkg, int) {
	cur, _, err := e.snapshot()
	if err != nil {
		e.errorf("%v", err)
		return nil, exitFailure
	}
	// What an orphan is, is xbps-query's to say.
	orphans := map[string]bool{}
	if mode == "-O" {
		out, rv := e.capture("xbps-query", e.toolArgs("xbps-query", "-O"))
		if rv != 0 {
			return nil, rv
		}
		for _, pkgver := range strings.Fields(out) {
			orphans[pkgver] = true
		}
	}
	also, rv := installedFilter(e)
	if rv != exitOK {
		return nil, rv
	}
	list := []jsonPkg{}
	for _, name := range cur.Names() {
		p := cur[name]
		keep := also(name)
		if !keep {
			continue
		}
		switch mode {
		case "-m":
			keep = !p.Auto
		case "auto":
			keep = p.Auto
		case "-H":
			keep = p.Hold
		case "-O":
			keep = orphans[p.Pkgver]
		case "--list-repolock-pkgs":
			keep = p.Repolock
		}
		if keep {
			list = append(list, toJSONPkg(name, p))
		}
	}
	return list, exitOK
}

// indexed says whether h has the index of each of the repositories
// uris, having opened them all (RpoolForeach), and names those it has
// not: "no repository has it" is no answer without them.
func (e *env) indexed(h *xbps.Handle, uris []string) bool {
	all := true
	for _, uri := range uris {
		if h.RpoolGetRepo(uri) == nil {
			// Of a directory there is nothing to fetch.
			how := "\"slxbps update-repo\" fetches it"
			if !xbps.IsRemote(uri) {
				how = "\"slxbps index\" makes one of the packages in a directory"
			}
			e.errorf("%s has no index here, so what it has is not known: %s; \"slxbps disable-repo\" or \"remove-repo\" does without the repository", redactURL(uri), how)
			all = false
		}
	}
	return all
}
