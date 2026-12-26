package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/sunlightlinux/slxbps/internal/history"
	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// A selection is what export writes and import reads: the packages
// asked for, with their marks, the repositories they came from, and
// the alternatives chosen. One directive a line:
//
//	repository URL
//	package NAME [hold] [repolock] [automatic]
//	alternative GROUP PACKAGE
//
// "#" begins a comment, to the end of the line; blank lines are
// nothing. A package is "automatic" only when it carries a mark that
// makes it worth naming: a hold or a repolock.
type selection struct {
	Repositories []string
	Packages     []selectedPkg // by name, in byte order
	Alternatives []selectedAlt // by group, in byte order
}

type selectedPkg struct {
	Name                      string
	Hold, Repolock, Automatic bool
}

type selectedAlt struct {
	Group, Package string
}

// maxSelection is how large a file import reads may be.
const maxSelection = 1 << 20

// pkgnameRE is what a package name of a selection may be: what XBPS
// names are made of, and nothing a pattern, an option or a path has.
var pkgnameRE = regexp.MustCompile(`^[A-Za-z0-9_+][A-Za-z0-9_.+-]*$`)

// parseSelection reads a selection. An error names the line.
func parseSelection(r io.Reader, name string) (*selection, error) {
	sel := &selection{}
	byName := map[string]int{}
	groups := map[string]bool{}
	// Read whole, so that what is too large is known before a line of
	// it is taken: a line cut at the limit would name another package.
	data, err := io.ReadAll(io.LimitReader(r, maxSelection+1))
	if err != nil {
		return nil, fmt.Errorf("%s: %v", name, err)
	}
	if len(data) > maxSelection {
		return nil, fmt.Errorf("%s: larger than %d bytes", name, maxSelection)
	}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 4096), maxSelection+1)
	n := 0
	for sc.Scan() {
		n++
		line := sc.Text()
		// Nothing of the file is a control character: what is said of
		// it, a repository, goes to the terminal as it is.
		if i := strings.IndexFunc(line, func(c rune) bool { return (c < 0x20 && c != '\t') || c == 0x7f }); i >= 0 {
			return nil, fmt.Errorf("%s:%d: a control character (%#02x)", name, n, line[i])
		}
		if i := strings.IndexByte(line, '#'); i >= 0 {
			line = line[:i]
		}
		f := strings.Fields(line)
		if len(f) == 0 {
			continue
		}
		bad := func(format string, a ...any) error {
			return fmt.Errorf("%s:%d: %s", name, n, fmt.Sprintf(format, a...))
		}
		switch f[0] {
		case "repository":
			if len(f) != 2 || !strings.Contains(f[1], "/") {
				return nil, bad("\"repository\" takes one URL or directory")
			}
			sel.Repositories = append(sel.Repositories, f[1])
		case "package":
			if len(f) < 2 {
				return nil, bad("\"package\" needs a name")
			}
			if !pkgnameRE.MatchString(f[1]) {
				return nil, bad("%q is not a package name", f[1])
			}
			p := selectedPkg{Name: f[1]}
			for _, m := range f[2:] {
				switch m {
				case "hold":
					p.Hold = true
				case "repolock":
					p.Repolock = true
				case "automatic":
					p.Automatic = true
				default:
					return nil, bad("unknown mark %q (hold, repolock, automatic)", m)
				}
			}
			// Named twice: the marks of both.
			if i, ok := byName[p.Name]; ok {
				q := &sel.Packages[i]
				q.Hold, q.Repolock = q.Hold || p.Hold, q.Repolock || p.Repolock
				q.Automatic = q.Automatic && p.Automatic
				continue
			}
			byName[p.Name] = len(sel.Packages)
			sel.Packages = append(sel.Packages, p)
		case "alternative":
			if len(f) != 3 || !pkgnameRE.MatchString(f[2]) || strings.ContainsAny(f[1], "/") {
				return nil, bad("\"alternative\" takes a group and a package name")
			}
			if groups[f[1]] {
				return nil, bad("group %s chosen twice", f[1])
			}
			groups[f[1]] = true
			sel.Alternatives = append(sel.Alternatives, selectedAlt{f[1], f[2]})
		default:
			return nil, bad("unknown directive %q (repository, package, alternative)", f[0])
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("%s: %v", name, err)
	}
	sort.Slice(sel.Packages, func(i, j int) bool { return sel.Packages[i].Name < sel.Packages[j].Name })
	sort.Slice(sel.Alternatives, func(i, j int) bool { return sel.Alternatives[i].Group < sel.Alternatives[j].Group })
	return sel, nil
}

// currentAlternatives is, by group, the package the package database
// has as the current provider (the first of its list), for the groups
// with more than one: where there is a choice.
func currentAlternatives(db *plist.Dict) []selectedAlt {
	var out []selectedAlt
	for g, list := range alternativeGroups(db) {
		if len(list) > 1 {
			out = append(out, selectedAlt{g, list[0]})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Group < out[j].Group })
	return out
}

// alternativeGroups is, by group, the packages that provide it, the
// current one first.
func alternativeGroups(db *plist.Dict) map[string][]string {
	groups := map[string][]string{}
	alts := db.GetDict("_XBPS_ALTERNATIVES_")
	if alts == nil {
		return groups
	}
	for _, g := range alts.Keys() {
		if a := alts.GetArray(g); a != nil && len(a.Strings()) > 0 {
			groups[g] = a.Strings()
		}
	}
	return groups
}

// selectionOf is the selection of a root: the packages asked for, and
// those installed as dependencies that are on hold or locked.
func selectionOf(cur history.State, repos []string, db *plist.Dict) *selection {
	sel := &selection{Repositories: redact(repos)}
	for _, name := range cur.Names() {
		p := cur[name]
		if p.Auto && !p.Hold && !p.Repolock {
			continue
		}
		sel.Packages = append(sel.Packages, selectedPkg{name, p.Hold, p.Repolock, p.Auto})
	}
	sel.Alternatives = currentAlternatives(db)
	return sel
}

func (s *selection) write(w io.Writer, when time.Time) {
	asked := 0
	for _, p := range s.Packages {
		if !p.Automatic {
			asked++
		}
	}
	fmt.Fprintf(w, "# slxbps export, %s: %d packages asked for.\n", when.Format("2006-01-02 15:04 MST"), asked)
	fmt.Fprintf(w, "# \"slxbps import FILE\" installs them, with their marks, on another system.\n")
	for _, r := range s.Repositories {
		fmt.Fprintf(w, "repository %s\n", r)
	}
	for _, p := range s.Packages {
		line := "package " + p.Name
		for _, m := range []struct {
			on   bool
			word string
		}{{p.Hold, "hold"}, {p.Repolock, "repolock"}, {p.Automatic, "automatic"}} {
			if m.on {
				line += " " + m.word
			}
		}
		fmt.Fprintln(w, line)
	}
	for _, a := range s.Alternatives {
		fmt.Fprintf(w, "alternative %s %s\n", a.Group, a.Package)
	}
}

type jsonSelection struct {
	Repositories []string            `json:"repositories"`
	Packages     []jsonSelectedPkg   `json:"packages"`
	Alternatives []map[string]string `json:"alternatives"`
}

type jsonSelectedPkg struct {
	Name      string `json:"name"`
	Hold      bool   `json:"hold"`
	Repolock  bool   `json:"repolock"`
	Automatic bool   `json:"automatic"`
}

// bareURL is a repository without credentials and a trailing slash,
// for telling whether two name the same one.
func bareURL(u string) string {
	u = strings.TrimRight(u, "/")
	if scheme := strings.Index(u, "://"); scheme >= 0 {
		rest := u[scheme+3:]
		host := rest
		if end := strings.IndexByte(rest, '/'); end >= 0 {
			host = rest[:end]
		}
		if at := strings.LastIndexByte(host, '@'); at >= 0 {
			u = u[:scheme+3] + rest[at+1:]
		}
	}
	return u
}

// importPlan is what import does, worked out from the selection and
// the packages installed.
type importPlan struct {
	Install  []string // not installed
	Manual   []string // installed as dependencies, asked for in the selection
	Auto     []string // installed by this import, automatic in the selection
	Hold     []string
	Repolock []string
	// Alternatives are those of the selection whose group has another
	// current provider now, or whose packages come with this import.
	Alternatives []selectedAlt
	// Repositories are those of the selection not configured here.
	Repositories []string
}

func (p *importPlan) empty() bool {
	return len(p.Install)+len(p.Manual)+len(p.Auto)+len(p.Hold)+len(p.Repolock)+len(p.Alternatives) == 0
}

// makeImportPlan works out what import does. resolve gives the package
// installed under a virtual name of the selection ("awk"), or "".
func makeImportPlan(sel *selection, cur history.State, repos []string, db *plist.Dict, resolve func(string) string) *importPlan {
	p := &importPlan{}
	have := map[string]bool{}
	for _, r := range repos {
		have[bareURL(r)] = true
	}
	for _, r := range sel.Repositories {
		if !have[bareURL(r)] {
			p.Repositories = append(p.Repositories, r)
		}
	}
	for _, s := range sel.Packages {
		c, installed := cur[s.Name]
		if !installed {
			if real := resolve(s.Name); real != "" {
				// Its marks go to the package that is there.
				s.Name = real
				c, installed = cur[real]
			}
		}
		switch {
		case !installed:
			p.Install = append(p.Install, s.Name)
			if s.Automatic {
				p.Auto = append(p.Auto, s.Name)
			}
		case c.Auto && !s.Automatic:
			// An import adds what was asked for; it never makes a
			// package asked for here a dependency.
			p.Manual = append(p.Manual, s.Name)
		}
		if s.Hold && (!installed || !c.Hold) {
			p.Hold = append(p.Hold, s.Name)
		}
		if s.Repolock && (!installed || !c.Repolock) {
			p.Repolock = append(p.Repolock, s.Name)
		}
	}
	// A choice that is made already is not made again. One that cannot
	// be made now may be once packages come, as a dependency too: it is
	// asked of the package database after them, and one that cannot be
	// made then is said.
	groups := alternativeGroups(db)
	for _, a := range sel.Alternatives {
		if list := groups[a.Group]; len(list) == 0 || list[0] != a.Package {
			p.Alternatives = append(p.Alternatives, a)
		}
	}
	return p
}

// lines says the plan, a line a kind of change.
func (p *importPlan) lines() []string {
	var out []string
	add := func(what string, names []string) {
		if len(names) > 0 {
			out = append(out, fmt.Sprintf("  %-28s %s", what+":", strings.Join(names, " ")))
		}
	}
	add("install", p.Install)
	add("mark as asked for", p.Manual)
	add("mark as dependencies", p.Auto)
	add("hold", p.Hold)
	add("lock to their repository", p.Repolock)
	var alts []string
	for _, a := range p.Alternatives {
		alts = append(alts, a.Group+"="+a.Package)
	}
	add("choose the alternatives", alts)
	return out
}

func init() {
	register(&command{
		reads: true,
		name:  "export", group: "Packages",
		summary: "Write the packages asked for, their marks and repositories, for import",
		long: "Writes to the standard output what \"import\" needs to bring another system\n" +
			"to the same packages: the repositories, the packages asked for (not those\n" +
			"that came as dependencies), the marks they carry (hold, repolock), the\n" +
			"dependencies on hold or locked, and, for the alternatives groups with\n" +
			"more than one package, the one that is current. A password in a\n" +
			"repository URL is written as \"***\". Versions are not: the other system\n" +
			"installs what its repositories have.\n" +
			"\n" +
			"One directive a line: \"repository URL\", \"package NAME [hold] [repolock]\n" +
			"[automatic]\", \"alternative GROUP PACKAGE\"; \"#\" begins a comment.",
		max:  0,
		json: true,
		run:  runExport,
	}, &command{
		dry:       true,
		downloads: true,
		name:      "import", group: "Packages", operand: "FILE",
		summary: "Install the packages of a file \"export\" wrote, with their marks",
		long: "Brings this system to the packages of FILE (\"-\" for the standard input),\n" +
			"as \"export\" wrote it: installs those that are missing, with their\n" +
			"dependencies, in one transaction; marks as asked for those of them that\n" +
			"are here as dependencies; puts on hold and locks those that are so there;\n" +
			"chooses the alternatives. It adds and removes nothing else: a package\n" +
			"here that FILE does not name stays.\n" +
			"\n" +
			"A repository of FILE that is not configured here is said, and not added:\n" +
			"adding one means trusting its key, which is for \"add-repo\" to ask.\n" +
			"It is one operation in the history, which --undo takes back.",
		runs: "xbps-install PACKAGE...; xbps-pkgdb -m manual|auto|hold|repolock PACKAGE...; xbps-alternatives -s PACKAGE -g GROUP",
		flags: []flag{
			{"sync", 'S', "", "Fetch the repository indexes first"},
		},
		min: 1, max: 1,
		run: runImport,
	})
}

func runExport(e *env, _ []string) int {
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	if rv := h.PkgdbInit(); rv != 0 && rv != syscall.ENOENT {
		e.errorf("cannot read the package database: %s", xbps.Strerror(rv))
		return exitFailure
	}
	db := h.Pkgdb()
	sel := selectionOf(history.FromPkgdb(db), h.Repositories, db)
	if e.opts.has("json") {
		out := jsonSelection{Repositories: sel.Repositories, Packages: []jsonSelectedPkg{}, Alternatives: []map[string]string{}}
		if out.Repositories == nil {
			out.Repositories = []string{}
		}
		for _, p := range sel.Packages {
			out.Packages = append(out.Packages, jsonSelectedPkg{p.Name, p.Hold, p.Repolock, p.Automatic})
		}
		for _, a := range sel.Alternatives {
			out.Alternatives = append(out.Alternatives, map[string]string{"group": a.Group, "package": a.Package})
		}
		return e.jsonOut(out)
	}
	sel.write(e.stdout, time.Now())
	return exitOK
}

// readSelection opens and parses the file of import.
func readSelection(e *env, file string) (*selection, error) {
	if file == "-" {
		return parseSelection(e.stdin, "standard input")
	}
	// Opened without waiting, as a FIFO would have it wait for a
	// writer, and then asked what it is: what is read is what was
	// asked about.
	f, err := os.OpenFile(file, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: not a regular file", file)
	}
	return parseSelection(f, file)
}

func runImport(e *env, args []string) int {
	sel, err := readSelection(e, args[0])
	if err != nil {
		e.errorf("import: %v", err)
		return exitFailure
	}
	if len(sel.Packages) == 0 {
		e.errorf("import: %s names no package", args[0])
		return exitFailure
	}
	// The state the plan is made from is read under the lock that the
	// change holds; a dry run changes nothing and takes none.
	plan := func() (*importPlan, int) {
		h, err := e.handle()
		if err != nil {
			e.errorf("%v", err)
			return nil, exitFailure
		}
		if rv := h.PkgdbInit(); rv != 0 && rv != syscall.ENOENT {
			e.errorf("cannot read the package database: %s", xbps.Strerror(rv))
			return nil, exitFailure
		}
		db := h.Pkgdb()
		return makeImportPlan(sel, history.FromPkgdb(db), h.Repositories, db, virtualOf(h)), exitOK
	}
	say := func(p *importPlan) {
		for _, r := range p.Repositories {
			e.errorf("import: the repository %s is not configured here: what only it has will not be found (\"slxbps add-repo\" adds it)", redactURL(r))
		}
		if p.empty() {
			e.printf("Every package of %s is here, with its marks.\n", args[0])
			return
		}
		e.printf("From %s, %d packages:\n\n%s\n\n", args[0], len(sel.Packages), strings.Join(p.lines(), "\n"))
	}
	installArgs := func(p *importPlan) []string {
		a := passSwitches(e, e.toolArgs("xbps-install"), "sync", "-S")
		return append(append(a, "--"), p.Install...)
	}
	if e.opts.has("dry-run") {
		p, rv := plan()
		if rv != exitOK {
			return rv
		}
		say(p)
		if len(p.Install) > 0 {
			if e.opts.has("sync") {
				e.dryRunFetchesNothing()
			}
			rv = installWithSelfUpdate(e, installArgs(p), nil)
			if rv == int(syscall.ENOENT) {
				e.didYouMean(p.Install, false)
			}
			return rv
		}
		if !p.empty() {
			e.printf("Nothing was changed: this was a dry run.\n")
		}
		return exitOK
	}
	var p *importPlan
	rv := e.recorded("import", func() int {
		var rv int
		if p, rv = plan(); rv != exitOK {
			return rv
		}
		say(p)
		if p.empty() {
			return exitOK
		}
		if len(p.Install) > 0 {
			if rv := installWithSelfUpdate(e, installArgs(p), nil); rv != 0 {
				return rv
			}
		}
		// A virtual name the install resolved is marked by the name of
		// the package that came for it.
		resolve := func(string) string { return "" }
		if len(p.Install) > 0 {
			if h, err := e.handle(); err == nil && h.PkgdbInit() == 0 {
				resolve = virtualOf(h)
			}
		}
		for _, m := range []struct {
			mode  string
			names []string
		}{{"manual", p.Manual}, {"auto", p.Auto}, {"hold", p.Hold}, {"repolock", p.Repolock}} {
			if len(m.names) == 0 {
				continue
			}
			names := make([]string, len(m.names))
			for i, n := range m.names {
				names[i] = n
				if real := resolve(n); real != "" {
					names[i] = real
				}
			}
			args := append(e.toolArgs("xbps-pkgdb", "-m", m.mode, "--"), names...)
			if rv := e.run("xbps-pkgdb", args, nil); rv != 0 {
				return rv
			}
		}
		return chooseAlternatives(e, p.Alternatives)
	})
	if rv == int(syscall.ENOENT) && p != nil {
		e.didYouMean(p.Install, false)
	}
	return rv
}

// chooseAlternatives makes each package the current one of its group,
// as the package database is after the packages came: a group or a
// package that is not there is said, and the others are chosen.
func chooseAlternatives(e *env, alts []selectedAlt) int {
	if len(alts) == 0 {
		return exitOK
	}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	if rv := h.PkgdbInit(); rv != 0 && rv != syscall.ENOENT {
		e.errorf("cannot read the package database: %s", xbps.Strerror(rv))
		return exitFailure
	}
	groups := h.Pkgdb().GetDict("_XBPS_ALTERNATIVES_")
	status := exitOK
	for _, a := range alts {
		var list []string
		if groups != nil {
			if arr := groups.GetArray(a.Group); arr != nil {
				list = arr.Strings()
			}
		}
		switch {
		case len(list) == 0:
			e.errorf("import: no alternatives group %s here: %s was not chosen", a.Group, a.Package)
			status = exitFailure
			continue
		case !slices.Contains(list, a.Package):
			e.errorf("import: %s is not an alternative of %s here (%s are)", a.Package, a.Group, orList(list))
			status = exitFailure
			continue
		case list[0] == a.Package:
			continue
		}
		args := e.toolArgs("xbps-alternatives", "-s", a.Package, "-g", a.Group)
		if rv := e.run("xbps-alternatives", args, nil); rv != 0 && status == exitOK {
			status = rv
		}
	}
	return status
}

// virtualOf gives, of a name that no package installed has as its own,
// the package installed that provides it as a virtual package; "" for
// any other name.
func virtualOf(h *xbps.Handle) func(string) string {
	return func(name string) string {
		if h.PkgdbGetPkg(name) != nil {
			return ""
		}
		d := h.PkgdbGetVirtualpkg(name)
		if d == nil {
			return ""
		}
		pv, _ := d.GetString("pkgver")
		real, _ := xbps.PkgName(pv)
		return real
	}
}
