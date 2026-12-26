package main

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

func init() {
	register(&command{
		name: "provides", alias: "pv", group: "Queries", operand: "NAME...",
		summary: "Find the packages that have a command, a library or a virtual package",
		long: "Lists the packages that provide each name: a command (\"htop\", or its\n" +
			"path, \"/usr/bin/htop\"), a shared library (\"libssl.so.3\", or its path,\n" +
			"\"/usr/lib/libssl.so.3\") or a virtual package (\"awk\"). \"[*]\" marks the\n" +
			"version installed. The answer comes from the repository indexes, which\n" +
			"list the commands of every package: no file list is fetched, as\n" +
			"\"search-file --available\" does. With --installed, only the installed\n" +
			"packages are asked.\n" +
			"\n" +
			"The name is matched whole, and as it is written: \"vi\" is not \"vim\", nor\n" +
			"\"VI\". A name nothing provides is said, and the status is then 2. A\n" +
			"package that several repositories have is listed from the first, which\n" +
			"XBPS installs it from.\n" +
			"\n" +
			"--hint is for a shell that did not find a command. It prints one line,\n" +
			"as: htop: command not found; \"slxbps install htop\" installs it. When no\n" +
			"package has the command, or the indexes cannot be read, it prints\n" +
			"nothing, and its status is not 0.\n" +
			"/usr/share/slxbps/command-not-found.sh, sourced in ~/.bashrc or\n" +
			"~/.zshrc, runs it.",
		runs: "xbps-query -Rs --regex --property=provides '^(cmd:)?NAME-[^-]+$'; for a library, --property=shlib-provides '^NAME$'",
		flags: []flag{
			{"installed", 'i', "", "Ask the installed packages, not the repositories"},
			{"hint", 0, "", "For a command a shell did not find: one line, or nothing"},
		},
		json: true,
		min:  1, max: -1,
		run: runProvides,
	})
}

// binDirs are the directories whose files XBPS lists as commands
// (cmd:NAME): a path in one of them is the command of its name.
var binDirs = map[string]bool{"/usr/bin": true, "/bin": true, "/usr/sbin": true, "/sbin": true}

// libDirs are where the shared libraries of shlib-provides are: a
// library's path in one of them is the library of its name.
var libDirs = map[string]bool{"/usr/lib": true, "/usr/lib64": true, "/usr/lib32": true, "/lib": true, "/lib64": true, "/lib32": true}

// isLibrary says whether a name is that of a shared library, as the
// indexes list them in shlib-provides: "libfoo.so" or "libfoo.so.1".
var isLibrary = regexp.MustCompile(`\.so(\.[0-9]+)*$`).MatchString

// provider is a package that provides a name.
type provider struct {
	Name       string `json:"name"`
	Kind       string `json:"kind"` // command, library or virtual
	Pkgver     string `json:"pkgver"`
	Installed  bool   `json:"installed"`
	Repository string `json:"repository,omitempty"`
	// value is what the package provides, as the index has it.
	value string
}

// providesExactly says whether a value of provides or shlib-provides
// is the name, letters as written: xbps-query searches with
// REG_ICASE, and "LS" is no command of coreutils.
func providesExactly(value, name string) bool {
	if value == name {
		return true
	}
	for _, prefix := range []string{"cmd:" + name + "-", name + "-"} {
		if v, ok := strings.CutPrefix(value, prefix); ok && v != "" && !strings.Contains(v, "-") {
			return true
		}
	}
	return false
}

func runProvides(e *env, names []string) int {
	if e.opts.has("hint") {
		if len(names) != 1 || e.opts.has("installed") || e.opts.has("json") {
			e.errorf("provides: --hint takes one command, and not --installed or --json")
			return exitUsage
		}
		return commandHint(e, names[0])
	}
	// Every name is checked before anything is asked.
	for i, n := range names {
		if !strings.Contains(n, "/") {
			continue
		}
		dir, base := path.Dir(path.Clean(n)), path.Base(n)
		if !binDirs[dir] && !(libDirs[dir] && isLibrary(base)) {
			e.errorf("provides: %s is neither a command (in /usr/bin, /usr/sbin) nor a library (in /usr/lib); \"slxbps search-file -a %s\" finds any file", n, n)
			return exitUsage
		}
		names[i] = path.Base(n)
	}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	mode := "-Rs"
	if e.opts.has("installed") {
		mode = "-s"
	}
	ask := func(property, re string) ([]provider, int) {
		out, rv := e.capture("xbps-query", e.toolArgs("xbps-query", mode, "--regex", "--property="+property, "--", re))
		if rv != 0 {
			// The tool said why, on its standard error.
			if msg := strings.TrimSpace(out); msg != "" {
				e.errorf("%s", msg)
			}
			return nil, rv
		}
		return parseProviders(out), 0
	}
	found := []provider{}
	status := exitOK
	for _, n := range names {
		q := regexp.QuoteMeta(n)
		got, rv := ask("provides", "^(cmd:)?"+q+"-[^-]+$")
		if rv != 0 {
			return rv
		}
		if isLibrary(n) {
			libs, rv := ask("shlib-provides", "^"+q+"$")
			if rv != 0 {
				return rv
			}
			got = append(got, libs...)
		}
		got = slices.DeleteFunc(got, func(p provider) bool { return !providesExactly(p.value, n) })
		if len(got) == 0 {
			where := "in the repositories"
			if e.opts.has("installed") {
				where = "installed"
			}
			e.errorf("nothing %s provides %s; \"slxbps search-file -a\" looks for a file of any name", where, n)
			status = int(syscall.ENOENT)
			continue
		}
		// XBPS takes a package from the first repository that has it,
		// whatever the version: the same package in a later one is
		// not what would be installed, and is not listed.
		seen := map[string]bool{}
		for _, p := range got {
			p.Name = n
			name, ok := xbps.PkgName(p.Pkgver)
			if seen[p.Kind+" "+name] {
				continue
			}
			seen[p.Kind+" "+name] = true
			if ok {
				if d := h.PkgdbGetPkg(name); d != nil && d.Str("pkgver") == p.Pkgver {
					p.Installed = true
				}
			}
			found = append(found, p)
		}
	}
	if e.opts.has("json") {
		if rv := e.jsonOut(found); rv != exitOK {
			return rv
		}
		return status
	}
	if len(found) == 0 {
		return status
	}
	header := []string{"PACKAGE", "PROVIDES", "REPOSITORY"}
	if e.opts.has("installed") {
		header = header[:2]
	}
	var rows [][]string
	for _, p := range found {
		mark := "[-] "
		if p.Installed {
			mark = "[*] "
		}
		row := []string{mark + p.Pkgver, p.Kind + " " + p.Name}
		if !e.opts.has("installed") {
			row = append(row, p.Repository)
		}
		rows = append(rows, row)
	}
	e.table(header, rows)
	return status
}

// parseProviders reads what xbps-query -s --property prints, a line a
// value: "PKGVER: VALUE", and " (REPOSITORY)" after it for the
// repositories. A value of provides that begins with "cmd:" is a
// command; one of shlib-provides is a library, as it has no version.
func parseProviders(out string) []provider {
	var list []provider
	for _, l := range strings.Split(out, "\n") {
		pkgver, value, ok := strings.Cut(l, ": ")
		if !ok {
			continue
		}
		p := provider{Pkgver: pkgver, Kind: "virtual"}
		if v, repo, ok := strings.Cut(value, " ("); ok && strings.HasSuffix(repo, ")") {
			value, p.Repository = v, redactURL(strings.TrimSuffix(repo, ")"))
		}
		p.value = value
		switch {
		case strings.HasPrefix(value, "cmd:"):
			p.Kind = "command"
		case isLibrary(value):
			p.Kind = "library"
		}
		list = append(list, p)
	}
	return list
}

// isCommand says whether a value of provides is the command name:
// "cmd:NAME-VERSION".
func isCommand(value, name string) bool {
	return strings.HasPrefix(value, "cmd:") && providesExactly(value, name)
}

// hintMost is how many packages a hint names; more are counted.
const hintMost = 4

// commandHint is provides --hint: the line a shell prints for a
// command it did not find, from the commands the repository indexes
// list. It says nothing when it has nothing to say, an error
// included: the shell then says "command not found" alone, as it
// would without it.
func commandHint(e *env, name string) int {
	if strings.Contains(name, "/") || name == "" {
		return int(syscall.ENOENT)
	}
	h, err := e.handle()
	if err != nil {
		return exitFailure
	}
	out, rv := e.capture("xbps-query", e.toolArgs("xbps-query", "-Rs", "--regex", "--property=provides", "--", "^cmd:"+regexp.QuoteMeta(name)+"-[^-]+$"))
	if rv != 0 {
		return rv
	}
	var pkgs, update []string
	seen := map[string]bool{}
	for _, p := range parseProviders(out) {
		n, ok := xbps.PkgName(p.Pkgver)
		if !ok || seen[n] || !isCommand(p.value, name) {
			continue
		}
		seen[n] = true
		d := h.PkgdbGetPkg(n)
		n = e.shown(n)
		if d == nil {
			pkgs = append(pkgs, n)
			continue
		}
		// Installed: the version installed has the command, and the
		// shell did not find it, or a version to come brings it.
		if slices.ContainsFunc(d.GetArray("provides").Strings(), func(v string) bool { return isCommand(v, name) }) {
			e.printf("%s: command not found; the installed package %s has it: its directory may not be in PATH, or \"slxbps alternatives\" chose another\n", name, n)
			return exitOK
		}
		update = append(update, n)
	}
	if len(update) > 0 {
		e.printf("%s: command not found; the version of %s in the repositories has it: \"slxbps upgrade %s\" brings it\n", name, update[0], update[0])
		return exitOK
	}
	switch {
	case len(pkgs) == 0:
		return int(syscall.ENOENT)
	case len(pkgs) == 1:
		e.printf("%s: command not found; \"slxbps install %s\" installs it\n", name, pkgs[0])
	default:
		list := strings.Join(pkgs[:len(pkgs)-1], ", ") + " and " + pkgs[len(pkgs)-1]
		if len(pkgs) > hintMost {
			list = strings.Join(pkgs[:hintMost], ", ") + fmt.Sprintf(" and %d more", len(pkgs)-hintMost)
		}
		e.printf("%s: command not found; it is in %s: \"slxbps install PACKAGE\" installs one\n", name, list)
	}
	return exitOK
}
