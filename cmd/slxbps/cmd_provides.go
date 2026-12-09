package main

import (
	"fmt"
	"path"
	"regexp"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

func init() {
	register(&command{
		name: "provides", alias: "pv", group: "Queries", operand: "NAME...",
		summary: "Find the packages that have a command, a library or a virtual package",
		long: "Lists the packages that provide each name: a command (\"htop\", or its\n" +
			"path, \"/usr/bin/htop\"), a shared library (\"libssl.so.3\") or a virtual\n" +
			"package (\"awk\"). \"[*]\" marks the installed ones. The answer comes from\n" +
			"the repository indexes, which list the commands of every package: no\n" +
			"file list is fetched, as \"search-file --available\" does. With\n" +
			"--installed, only the installed packages are asked.\n" +
			"\n" +
			"The name is matched whole: \"vi\" is not \"vim\". A name nothing provides\n" +
			"is said, and the status is then 2. A package that several repositories\n" +
			"have is listed from the first, which XBPS installs it from.\n" +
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
		if !binDirs[path.Dir(path.Clean(n))] {
			e.errorf("provides: %s is not in a directory of commands (/usr/bin, /bin, /usr/sbin, /sbin); \"slxbps search-file -a %s\" finds any file", n, n)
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
			e.errorf("%s", strings.TrimSpace(out))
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
			value, p.Repository = v, strings.TrimSuffix(repo, ")")
		}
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
	var pkgs []string
	seen := map[string]bool{}
	for _, p := range parseProviders(out) {
		n, ok := xbps.PkgName(p.Pkgver)
		if !ok || seen[n] {
			continue
		}
		seen[n] = true
		// Installed, it has the command and the shell did not find
		// it: that is what to say, and not to install it.
		if h.PkgdbGetPkg(n) != nil {
			e.printf("%s: command not found; the installed package %s has it: its directory may not be in PATH, or \"slxbps alternatives\" chose another\n", name, n)
			return exitOK
		}
		pkgs = append(pkgs, n)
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
