package main

import (
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

// flag is one option of the command line.
type flag struct {
	long  string
	short byte   // 0 for none
	arg   string // name of its argument in the help; empty for a switch
	help  string
}

// options holds the options given: every value of an option that takes
// one, and one empty string for each time a switch was given.
type options map[string][]string

func (o options) has(long string) bool { return len(o[long]) > 0 }

// last returns the value given last, or def.
func (o options) last(long, def string) string {
	if v := o[long]; len(v) > 0 {
		return v[len(v)-1]
	}
	return def
}

func findLong(flags []flag, name string) *flag {
	for i := range flags {
		if flags[i].long == name {
			return &flags[i]
		}
	}
	return nil
}

func findShort(flags []flag, c byte) *flag {
	for i := range flags {
		if flags[i].short == c {
			return &flags[i]
		}
	}
	return nil
}

// parse reads options from args into opts. With stopAtOperand it
// returns at the first operand, and the rest begins with it; otherwise
// options and operands may be mixed, and "--" ends the options.
// Long options take their argument as --name=value or as the next
// word; short ones as -nvalue or the next word, and switches may be
// put together as -yn.
func parse(args []string, flags []flag, opts options, stopAtOperand bool) (operands, rest []string, err error) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			if stopAtOperand {
				return operands, args[i+1:], nil
			}
			return append(operands, args[i+1:]...), nil, nil
		case strings.HasPrefix(a, "--"):
			name, val, hasVal := strings.Cut(a[2:], "=")
			f := findLong(flags, name)
			if f == nil {
				if says := eopkgAnswer(flags, name, "--"+name); says != "" {
					return nil, nil, fmt.Errorf("unknown option --%s\n%s", name, says)
				}
				if near := nearestLong(flags, name); len(near) > 0 {
					return nil, nil, fmt.Errorf("unknown option --%s\n%s", name, meant(near))
				}
				return nil, nil, fmt.Errorf("unknown option --%s", name)
			}
			switch {
			case f.arg == "" && hasVal:
				return nil, nil, fmt.Errorf("option --%s takes no argument", name)
			case f.arg == "":
				val = ""
			case !hasVal:
				if i+1 >= len(args) {
					return nil, nil, fmt.Errorf("option --%s needs an argument", name)
				}
				i++
				val = args[i]
			}
			opts[f.long] = append(opts[f.long], val)
		case len(a) > 1 && a[0] == '-':
			for j := 1; j < len(a); j++ {
				f := findShort(flags, a[j])
				if f == nil {
					// The letter that was typed, which may be of several
					// bytes.
					r, _ := utf8.DecodeRuneInString(a[j:])
					if long := eopkgShort(flags, r); long != "" {
						if says := eopkgAnswer(flags, long, fmt.Sprintf("-%c, --%s,", r, long)); says != "" {
							return nil, nil, fmt.Errorf("unknown option -%c\n%s", r, says)
						}
					}
					return nil, nil, fmt.Errorf("unknown option -%c", r)
				}
				if f.arg == "" {
					opts[f.long] = append(opts[f.long], "")
					continue
				}
				val := a[j+1:]
				if val == "" {
					if i+1 >= len(args) {
						return nil, nil, fmt.Errorf("option -%c needs an argument", a[j])
					}
					i++
					val = args[i]
				}
				opts[f.long] = append(opts[f.long], val)
				break
			}
		default:
			if stopAtOperand {
				return operands, args[i:], nil
			}
			operands = append(operands, a)
		}
	}
	return operands, nil, nil
}

// flagHelp formats the options for a usage text.
func flagHelp(flags []flag) string {
	var left []string
	width := 0
	for _, f := range flags {
		s := "    "
		if f.short != 0 {
			s = fmt.Sprintf("-%c, ", f.short)
		}
		s += "--" + f.long
		if f.arg != "" {
			s += " " + f.arg
		}
		left = append(left, s)
		if len(s) > width {
			width = len(s)
		}
	}
	// The text of an option is kept within helpWidth columns: the
	// words that do not fit go on under where it starts.
	var b strings.Builder
	indent := strings.Repeat(" ", width+4)
	for i, f := range flags {
		lines := wrap(f.help, helpWidth-len(indent))
		fmt.Fprintf(&b, "  %-*s  %s\n", width, left[i], lines[0])
		for _, l := range lines[1:] {
			b.WriteString(indent + l + "\n")
		}
	}
	return b.String()
}

// helpWidth is how wide the help is written: a terminal of 80
// columns shows it without folding lines itself.
const helpWidth = 79

// wrap breaks text at spaces into lines of at most width bytes; a
// word longer than that has a line to itself. There is always one
// line.
func wrap(text string, width int) []string {
	var lines []string
	line := ""
	for _, w := range strings.Fields(text) {
		switch {
		case line == "":
			line = w
		case len(line)+1+len(w) <= width:
			line += " " + w
		default:
			lines = append(lines, line)
			line = w
		}
	}
	return append(lines, line)
}

// eopkgOptions are long options of eopkg that slxbps has under
// another name: one who knows eopkg types them. Each is said where the
// command has the option it stands for, the first word; a second is
// the value it takes for it.
var eopkgOptions = map[string]string{
	"reinstall":          "force",
	"bypass-update-repo": "no-sync",
	"fetch-only":         "download-only",
	"destdir":            "rootdir",
	"yes-all":            "yes",
	// fetch --repo, search --repository is the global -R here.
	"repo":           "from",
	"output-dir":     "output",
	"explicit":       "manual",
	"retry-attempts": "retry",
	// search --summary: a package of XBPS has one line to be searched.
	"summary":      "description",
	"installdb":    "installed",
	"files-path":   "files",
	"xml":          "json",
	"at":           "priority",
	"ignore-comar": "unpack-only",
	// index's, which takes one, and other names of the formats.
	"compression-types": "compression",
	// Of the commands that remove; install has no such thing.
	"ignore-dependency": "force-revdeps",
}

// eopkgOnlyOptions are long options of eopkg that slxbps has not, with
// why and what comes nearest, as eopkgOnly has the commands. The
// options of the commands it has not are not here: build's, delta's.
var eopkgOnlyOptions = map[string]string{
	"component":                    "XBPS has no components; the meta packages (base-system, ...) group packages, and \"slxbps depends\" lists what one brings",
	"security-only":                "the repositories of XBPS do not say which versions mend a fault of security; \"list-upgrades --long\" shows where the changes of each are told",
	"download-workers":             "XBPS downloads one package after another",
	"username":                     "a repository that asks for a user has it in its URL, https://USER:PASSWORD@HOST/...",
	"password":                     "a repository that asks for a password has it in its URL, https://USER:PASSWORD@HOST/...",
	"ignore-dependency":            "XBPS installs a package with what it depends on, or not at all",
	"ignore-package-conflicts":     "XBPS does not install packages that conflict: remove the other one first",
	"ignore-check":                 "XBPS has no release of the distribution to check, and takes only packages of the architecture it works for",
	"ignore-revdeps-of-deps-check": "XBPS always checks that what depends on an updated package can stay",
	"with-build-host":              "the packages of XBPS do not say where they were built",
	"exclude":                      "XBPS installs a package with all that it needs, so a new dependency cannot be left out; \"slxbps hold PACKAGE\" first keeps an installed one at its version, and a package that needs a newer one is then not installed",
	"exclude-from":                 "XBPS installs a package with all that it needs, so a new dependency cannot be left out; \"slxbps hold PACKAGE\" first keeps an installed one at its version, and a package that needs a newer one is then not installed",
	"language":                     "the packages of XBPS have their descriptions in one language",
	"description":                  "\"search\" looks in the names and the short descriptions unless told otherwise",
	"release":                      "a package of XBPS has no list of its releases; \"blame\" shows where its changes are told",
	"sort-by":                      "\"slxbps files --long PACKAGE\" describes the files of a package, and has --sort-by path, size or type",
	"long":                         "\"slxbps info PACKAGE...\" shows all that is known of packages",
	"no-fetch":                     "the index is not fetched, unless --sync is given",
	"skip-signing":                 "nothing is signed, unless --sign-key is given",
	"absolute-urls":                "an index of XBPS has no links",
}

// eopkgAnswer is what is said of a long option of eopkg that flags has
// not, typed as given: the name it has here, or why there is none. It
// is empty for one that is not eopkg's.
func eopkgAnswer(flags []flag, name, typed string) string {
	if findLong(flags, name) != nil {
		return typed + " is eopkg's; here it is \"--" + name + "\""
	}
	if ours, ok := eopkgOptions[name]; ok && findLong(flags, strings.Fields(ours)[0]) != nil {
		return typed + " is eopkg's; here it is \"--" + ours + "\""
	}
	if why, ok := eopkgOnlyOptions[name]; ok {
		return typed + " is eopkg's: " + why
	}
	return ""
}

// eopkgShorts are the options of one letter of eopkg's commands that
// are not the same letter here, with their long names there: where a
// letter has two, that of the command which has the first word as an
// option here.
var eopkgShorts = map[rune][]struct{ has, long string }{
	'D': {{"", "destdir"}},
	'w': {{"", "download-workers"}},
	'u': {{"", "username"}},
	'p': {{"", "password"}},
	'N': {{"", "no-color"}},
	'F': {{"files", "files-path"}},
	'b': {{"no-sync", "bypass-update-repo"}, {"install-info", "with-build-host"}},
	'f': {{"download-only", "fetch-only"}},
	'x': {{"download-only", "exclude"}},
	'e': {{"manual", "explicit"}},
	's': {{"since", "since"}},
	'l': {{"description", "language"}, {"regex", "long"}},
}

// eopkgShort is the long name in eopkg of a letter that flags has not,
// for the command they are of, or nothing.
func eopkgShort(flags []flag, letter rune) string {
	for _, s := range eopkgShorts[letter] {
		if s.has == "" || findLong(flags, s.has) != nil {
			return s.long
		}
	}
	return ""
}

// eopkgCheckConfig looks at the arguments of check for the --config of
// eopkg's, a switch for the configuration files. Here it is the global
// option, whose directory would be the word after it: a package, and
// the check would then be of every package, or of the wrong
// configuration, without a word. A word that is no path is refused; a
// directory can be written as one (./DIR), or --config=DIR.
func eopkgCheckConfig(args []string) error {
	for i, a := range args {
		if a == "--" {
			return nil
		}
		if a != "--config" {
			continue
		}
		if i+1 < len(args) && (strings.Contains(args[i+1], "/") || args[i+1] == "." || args[i+1] == "..") {
			continue
		}
		return fmt.Errorf("--config is the configuration directory here, and is given no path\n" +
			"eopkg's \"check --config\" is \"slxbps check --conf-files\"; a directory is --config=DIR")
	}
	return nil
}

// eopkgHasComponent are the commands whose -c is eopkg's --component.
var eopkgHasComponent = []string{"check", "info", "install", "list-available", "list-installed", "list-upgrades", "remove", "upgrade"}

// componentName is the form of a component of eopkg: "system.base",
// "desktop.kde.core".
var componentName = regexp.MustCompile(`^[a-z][a-z0-9_-]*(\.[a-z][a-z0-9_-]*)+$`)

// eopkgComponent looks at the arguments of such a command for a -c with
// a component, where nothing of that name is there. Here -c is the
// global --cachedir: "upgrade -c system.base" would upgrade every
// package, "check -c system.base" check them all, and the first make a
// cache in a new directory of that name. Any other word is the cache: a
// script may well name a new directory, "install -c pkgcache foo".
func eopkgComponent(command string, args []string, flags []flag) error {
	if !slices.Contains(eopkgHasComponent, command) {
		return nil
	}
	// Read as parse() reads them: -c may follow switches in one word and
	// have its value beside it.
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--":
			return nil
		case strings.HasPrefix(a, "--"):
			name, _, hasVal := strings.Cut(a[2:], "=")
			if f := findLong(flags, name); f != nil && f.arg != "" && !hasVal {
				i++
			}
		case len(a) > 1 && a[0] == '-':
			for j := 1; j < len(a); j++ {
				f := findShort(flags, a[j])
				if f == nil {
					break
				}
				if f.arg == "" {
					continue
				}
				dir := a[j+1:]
				if dir == "" && i+1 < len(args) {
					i++
					dir = args[i]
				}
				if a[j] == 'c' {
					if err := componentAsCache(dir); err != nil {
						return err
					}
				}
				break
			}
		}
	}
	return nil
}

// componentAsCache refuses a cache directory that has the name of a
// component and is not there.
func componentAsCache(dir string) error {
	if !componentName.MatchString(dir) {
		return nil
	}
	if _, err := os.Lstat(dir); err == nil {
		return nil
	}
	return fmt.Errorf("-c %s: the option is --cachedir here, and there is no such directory\n"+
		"-c is --component in eopkg: %s\n"+
		"A new cache directory of that name is -c ./%s.", dir, eopkgOnlyOptions["component"], dir)
}

// nearestLong are the long options of flags nearest to name, a word
// mistyped, with their dashes: within two edits, and no more than half
// the word away, so that a short one is not "corrected" into anything.
func nearestLong(flags []flag, name string) []string {
	var names []string
	for _, f := range flags {
		if f.long != "" {
			names = append(names, f.long)
		}
	}
	near := nearest(name, names, min(2, len(name)/2))
	for i := range near {
		near[i] = "--" + near[i]
	}
	return near
}

// meant asks whether one of near was meant.
func meant(near []string) string {
	if len(near) == 1 {
		return fmt.Sprintf("Did you mean %q?", near[0])
	}
	return "Did you mean one of: " + strings.Join(near, ", ") + "?"
}
