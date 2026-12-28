// slxbps is one command over the tools of XBPS, with subcommands in the
// manner of eopkg, and with what XBPS does not have: a history of the
// operations with a way back, and commands for the repositories of
// xbps.d.
//
// It is not a port of anything, and it is the one place where slxbps
// has an interface of its own. The xbps-* tools stay what the C ones
// are; this command runs them for everything they can do, with the
// options it was given, so that an operation done through it is the
// operation xbps-install or xbps-remove would have done. The tools are
// taken from the directory this command is in, then from PATH: the C
// tools serve as well.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/internal/ccrash"
	"github.com/sunlightlinux/slxbps/internal/history"
	"github.com/sunlightlinux/slxbps/internal/settings"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// Exit statuses of slxbps itself. A tool's own status, an errno for
// most failures, is passed on as it is.
const (
	exitOK      = 0
	exitFailure = 1
	exitUsage   = 64 // EX_USAGE: no errno of the tools is that high
)

var globalFlags = []flag{
	{"rootdir", 'r', "DIR", "Work on the system under DIR"},
	{"config", 'C', "DIR", "Configuration directory instead of <rootdir>/etc/xbps.d"},
	{"cachedir", 'c', "DIR", "Package cache instead of <rootdir>/var/cache/xbps"},
	{"repository", 'R', "URL", "Use this repository before the configured ones; may be repeated"},
	{"ignore-conf-repos", 0, "", "Use the repositories given with --repository only, not the configured ones"},
	{"memory-sync", 0, "", "Fetch the indexes of remote repositories into memory, and write none"},
	{"yes", 'y', "", "Assume yes, but not to the import of a repository key"},
	{"dry-run", 'n', "", "Show what would be done and do nothing; refused where that cannot be"},
	{"no-history", 0, "", "Do not record this operation in the history"},
	{"retry", 0, "N", "When a download fails, try the run again up to N times (0 to 10)"},
	{"bandwidth-limit", 'L', "KB", "Download no faster than this many KB a second; 0 is no limit"},
	{"no-color", 0, "", "No colours on the terminal (as NO_COLOR=1 does)"},
	{"json", 0, "", "Give the result as JSON; for the lists, queries, status, history and a few more (see the manual)"},
	{"verbose", 'v', "", "Verbose messages"},
	{"debug", 'd', "", "Debug messages on standard error"},
	{"help", 'h', "", "Show help, for a command when one is named"},
	{"version", 'V', "", "Show the version"},
}

// env is what a command works with.
type env struct {
	opts   options
	argv   []string // the command line, for the history
	stdin  io.Reader
	stdout io.Writer
	stderr io.Writer
	// locked says this command holds the lock of the root directory.
	locked bool
	// lockHeld says that the lock is held indeed: not where the file
	// system has no locks, or the file could not be made.
	lockHeld bool
	// name is the command that runs, for what it says.
	name string
	// tempRepos are the repositories made for this run out of package
	// files: directories that are gone when it ends.
	tempRepos []string
	// fromFile are the packages, pkgver to path, that were given as
	// package files to a command that asks about packages; fileRepo
	// is the repository made of them for the run.
	fromFile map[string]string
	fileRepo string
	// leftOut are the packages that the upgrade leaves out, with what
	// has it do so, and needed those of them it cannot do without.
	leftOut map[string]string
	needed  []jsonExcluded
	// repos asks the repositories: see repositories.
	repos *xbps.Handle
	// recordFirst writes down the operation that recorded runs, before
	// it is at its end: see beforeMarks. It is nil without one.
	recordFirst func(rv int)
	// outErr is the first error of writing to standard output.
	outErr error
	// unsettled is the state before the marks were put right that an
	// interrupted slxbps had left; nil when it left none.
	unsettled history.State
	// changing says that the command asked for the lock: it is not
	// one that only shows something.
	changing bool
	// run runs one of the xbps-* tools and returns its exit status.
	// A nil out means the tool writes to standard output itself.
	run func(tool string, args []string, out io.Writer) int
}

func (e *env) errorf(format string, a ...any) {
	text := fmt.Sprintf(format, a...)
	// A name in it may be one that a package or an index brought.
	if isTerminal(e.stderr) {
		text = (&plainLines{}).lines(text)
	}
	fmt.Fprintf(e.stderr, "%s %s\n", e.paint(e.stderr, sgrBold+sgrRed, "slxbps:"), text)
}

func (e *env) printf(format string, a ...any) {
	fmt.Fprintf(e.out(), format, a...)
}

// sayf is printf of a text that has no colour in it and may have, in a
// name, what a package or an index brought: see plainOut.
func (e *env) sayf(format string, a ...any) {
	e.printf("%s", e.plainOut(fmt.Sprintf(format, a...)))
}

// out is standard output for what is written there in another way than
// with printf: the first error is kept, see outErr, and nobody else is
// told of it.
func (e *env) out() io.Writer { return keepErr{e} }

type keepErr struct{ e *env }

func (k keepErr) Write(p []byte) (int, error) {
	if _, err := k.e.stdout.Write(p); err != nil {
		if errors.Is(err, syscall.EPIPE) {
			pipeBroken()
		}
		if k.e.outErr == nil {
			k.e.outErr = err
		}
	}
	return len(p), nil
}

// wrote ends a command that wrote its answer with status rv: an answer
// that could not be written, to a full disk say, is a failure.
func (e *env) wrote(rv int) int {
	if rv == exitOK && e.outErr != nil {
		e.errorf("write error: %v", e.outErr)
		return exitFailure
	}
	return rv
}

// command is one subcommand.
type command struct {
	name    string
	alias   string
	group   string
	operand string // operands, for the usage line
	summary string
	long    string
	// runs names the tool invocation behind the command, for the help.
	runs  string
	flags []flag
	// min and max bound the number of operands; max < 0 is no bound.
	min, max int
	// json says the command has a result to give with --json.
	json bool
	// dry says the command honours --dry-run; reads says it changes
	// nothing, so the option has nothing to hold back. With neither,
	// --dry-run is refused: the tools behind most such commands have
	// no dry run and would make the change.
	dry, reads bool
	// lists says the command changes something with some of its options
	// or answers, for which it takes the lock, and shows a list without.
	lists bool
	// downloads says the command may download packages, with
	// xbps-install: --retry is for it.
	downloads bool
	run       func(e *env, args []string) int
}

var groups = []string{"Packages", "Queries", "Repositories", "History", "Maintenance"}

// commands is filled by the init functions of the cmd_*.go files.
var commands []*command

func register(c ...*command) { commands = append(commands, c...) }

func lookup(name string) *command {
	for _, c := range commands {
		if c.name == name || (c.alias != "" && c.alias == name) {
			return c
		}
	}
	return nil
}

func usage(w io.Writer) {
	fmt.Fprint(w, "Usage: slxbps [OPTIONS] COMMAND [ARGUMENTS]\n")
	for _, g := range groups {
		fmt.Fprintf(w, "\n%s:\n", g)
		var list []*command
		for _, c := range commands {
			if c.group == g {
				list = append(list, c)
			}
		}
		sort.Slice(list, func(i, j int) bool { return list[i].name < list[j].name })
		for _, c := range list {
			name := c.name
			if c.alias != "" {
				name += " (" + c.alias + ")"
			}
			lines := wrap(c.summary, helpWidth-27)
			fmt.Fprintf(w, "  %-24s %s\n", name, lines[0])
			for _, l := range lines[1:] {
				fmt.Fprintf(w, "  %-24s %s\n", "", l)
			}
		}
	}
	fmt.Fprintf(w, "\nOptions, before or after the command:\n%s", flagHelp(globalFlags))
	fmt.Fprint(w, "\n\"slxbps help COMMAND\" describes a command and names the xbps tool behind it.\n")
}

func commandHelp(w io.Writer, c *command) {
	fmt.Fprintf(w, "Usage: slxbps %s", c.name)
	if len(c.flags) > 0 {
		fmt.Fprint(w, " [OPTIONS]")
	}
	if c.operand != "" {
		fmt.Fprintf(w, " %s", c.operand)
	}
	fmt.Fprintln(w)
	if c.alias != "" {
		fmt.Fprintf(w, "Short name: %s\n", c.alias)
	}
	fmt.Fprintf(w, "\n%s\n", c.long)
	if len(c.flags) > 0 {
		fmt.Fprintf(w, "\nOptions:\n%s", flagHelp(c.flags))
	}
	if ex := examples[c.name]; len(ex) > 0 {
		fmt.Fprint(w, "\nExamples:\n")
		for _, x := range ex {
			fmt.Fprintf(w, "  %s\n", x.line)
			for _, l := range wrap(x.does, helpWidth-6) {
				fmt.Fprintf(w, "      %s\n", l)
			}
		}
	}
	if c.runs != "" {
		lines := wrap(c.runs, helpWidth-6)
		fmt.Fprintf(w, "\nRuns: %s\n", lines[0])
		for _, l := range lines[1:] {
			fmt.Fprintf(w, "      %s\n", l)
		}
	}
}

func version(w io.Writer) {
	fmt.Fprintf(w, "slxbps %s\n%s\n", xbps.Revision, xbps.Relver())
}

// dispatch is main without the process: it reads the command line and
// runs the command.
func dispatch(e *env, args []string) int {
	e.argv = append([]string{"slxbps"}, args...)
	// What the library says of a repository it cannot read has its URL.
	defer func(w io.Writer) { xbps.Stderr = w }(xbps.Stderr)
	xbps.Stderr = redacted{xbps.Stderr}
	e.opts = options{}
	_, rest, err := parse(args, globalFlags, e.opts, true)
	if err != nil {
		e.errorf("%v", err)
		fmt.Fprint(e.stderr, "Try \"slxbps help\".\n")
		return exitUsage
	}
	if e.opts.has("version") {
		version(e.out())
		return e.wrote(exitOK)
	}
	if len(rest) == 0 {
		if e.opts.has("help") {
			usage(e.out())
			return e.wrote(exitOK)
		}
		usage(e.stderr)
		return exitUsage
	}
	c := lookup(rest[0])
	if why, ok := eopkgOnly[rest[0]]; c == nil && ok {
		e.errorf("%s is a command of eopkg that slxbps has not: %s", rest[0], why)
		fmt.Fprint(e.stderr, "Try \"slxbps help\".\n")
		return exitUsage
	}
	if c == nil {
		e.errorf("unknown command %q", rest[0])
		if s := suggest(rest[0]); len(s) > 0 {
			fmt.Fprintln(e.stderr, meant(s))
		}
		fmt.Fprint(e.stderr, "Try \"slxbps help\".\n")
		return exitUsage
	}
	if c.name == "check" {
		if err := eopkgCheckConfig(rest[1:]); err != nil {
			e.errorf("check: %v", err)
			fmt.Fprint(e.stderr, "Try \"slxbps help check\".\n")
			return exitUsage
		}
	}
	flags := append(append([]flag{}, globalFlags...), c.flags...)
	if err := eopkgComponent(c.name, rest[1:], flags); err != nil {
		e.errorf("%s: %v", c.name, err)
		return exitUsage
	}
	operands, _, err := parse(rest[1:], flags, e.opts, false)
	if err != nil {
		e.errorf("%s: %v", c.name, err)
		fmt.Fprintf(e.stderr, "Try \"slxbps help %s\".\n", c.name)
		return exitUsage
	}
	if e.opts.has("help") {
		commandHelp(e.out(), c)
		return e.wrote(exitOK)
	}
	if e.opts.has("version") {
		version(e.out())
		return e.wrote(exitOK)
	}
	if len(operands) < c.min || (c.max >= 0 && len(operands) > c.max) {
		switch {
		case c.max == 0:
			e.errorf("%s takes no arguments", c.name)
		case len(operands) < c.min:
			e.errorf("%s: missing argument: %s", c.name, c.operand)
		default:
			e.errorf("%s: too many arguments", c.name)
		}
		fmt.Fprintf(e.stderr, "Try \"slxbps help %s\".\n", c.name)
		return exitUsage
	}
	e.name = c.name
	if rv := e.optionsFit(c); rv != exitOK {
		return rv
	}
	if c.name != "help" {
		if rv := e.rootdirIsNoName(c); rv != exitOK {
			return rv
		}
		if rv := e.repositoryIsNoName(c); rv != exitOK {
			return rv
		}
		if rv := e.stateIsSafe(); rv != exitOK {
			return rv
		}
	}
	stop, rv := e.limitBandwidth(c)
	if rv != exitOK {
		return rv
	}
	defer stop()
	rv = c.run(e, operands)
	// What a query says is what it is for, and so it is with a dry run
	// and with a list of a command that can change something too. An
	// operation that changed something did not fail.
	if c.asks() || e.opts.has("dry-run") || (c.lists && !e.changing) {
		rv = e.wrote(rv)
	}
	// A command that fetched the indexes: what came new with them is
	// written down, however it ended.
	if e.fetchesIndexes() && !e.opts.has("dry-run") {
		noteRepoNews(e)
	}
	return rv
}

// optionsFit refuses the options that go before any command where this
// one, or another option given with them, has no use for them. It also
// has an upgrade with --memory-sync fetch no index, as --no-sync does.
func (e *env) optionsFit(c *command) int {
	if e.opts.has("dry-run") && !c.dry && !c.asks() {
		e.errorf("%s: --dry-run is not supported here; nothing was changed", c.name)
		return exitUsage
	}
	if e.opts.has("json") && !c.json {
		e.errorf("%s has no --json output", c.name)
		return exitUsage
	}
	if e.opts.has("memory-sync") {
		// The tools write the indexes they are told to fetch, -M or
		// not: what is to write none does not fetch them. An upgrade
		// fetches them unless told otherwise, and is told.
		if e.opts.has("sync") || c.name == "update-repo" {
			e.errorf("%s: --memory-sync reads the indexes the repositories have now and writes none: not with what fetches and writes them", c.name)
			return exitUsage
		}
		if c.name == "upgrade" {
			e.opts["no-sync"] = []string{""}
		}
	}
	if e.opts.has("retry") {
		n, err := strconv.Atoi(e.opts.last("retry", ""))
		if err != nil || n < 0 || n > settings.MaxDownloadRetries || strings.Trim(e.opts.last("retry", ""), "0123456789") != "" {
			e.errorf("--retry is a number from 0 to %d, not %q", settings.MaxDownloadRetries, e.opts.last("retry", ""))
			return exitUsage
		}
		// An option that would be ignored is a mistake to be told of.
		if !c.downloads {
			var those []string
			for _, d := range commands {
				if d.downloads {
					those = append(those, d.name)
				}
			}
			slices.Sort(those)
			e.errorf("%s downloads no package: --retry is for %s", c.name, strings.Join(those, ", "))
			return exitUsage
		}
	}
	// What the cache may lose is judged by the repositories of the
	// system, as xbps-remove -O judges it.
	if e.opts.has("ignore-conf-repos") && c.name == "delete-cache" {
		e.errorf("delete-cache: not with --ignore-conf-repos: what the configured repositories still have stays in the cache")
		return exitUsage
	}
	return exitOK
}

// asks says whether the command only asks: it changes nothing.
func (c *command) asks() bool { return c.reads || c.group == "Queries" }

// fetchesIndexes says whether this command, with its options, fetches
// the repository indexes, when it is no dry run.
func (e *env) fetchesIndexes() bool {
	return e.name == "update-repo" || (e.name == "upgrade" && !e.opts.has("no-sync")) || e.opts.has("sync")
}

// eopkgOnly are the commands of eopkg, and their short names, that
// slxbps has not, with why and what comes nearest: one who knows
// eopkg types them.
var eopkgOnly = map[string]string{}

func init() {
	for names, why := range map[string]string{
		"build bi":           "packages are built with xbps-src, from a void-packages tree",
		"emerge em":          "packages are built with xbps-src, from a void-packages tree",
		"delta dt":           "XBPS has no delta packages: an upgrade fetches the whole package",
		"list-components lc": "XBPS has no components; the meta packages (base-system, ...) group packages, and \"slxbps depends\" lists what one brings",
		"rebuild-db rdb":     "the package database of XBPS is one file, which \"slxbps check --only pkgdb\" checks",
		"clean":              "eopkg clean removes stale locks, and slxbps leaves none: its lock goes when the operation ends, killed or not; \"slxbps delete-cache\" removes downloaded packages",
	} {
		for _, n := range strings.Fields(names) {
			eopkgOnly[n] = why
		}
	}
}

// suggest returns the commands s may have been meant for, by name:
// those whose name s begins, or else those nearest to it, all that are
// as near, a letter or two away.
func suggest(s string) []string {
	var begun, names []string
	for _, c := range commands {
		if len(s) >= 2 && strings.HasPrefix(c.name, s) {
			begun = append(begun, c.name)
		}
		names = append(names, c.name)
	}
	if len(begun) > 0 {
		sort.Strings(begun)
		return begun
	}
	return nearest(s, names, 2)
}

func init() {
	register(&command{
		reads: true,
		name:  "help", alias: "?", group: "Maintenance", operand: "[COMMAND...]",
		summary: "Describe the commands, or one of them",
		long:    "Without an argument, lists the commands. With one, or several, describes\neach: what it does, its options and the xbps tool it runs.",
		max:     -1,
		run: func(e *env, args []string) int {
			if len(args) == 0 {
				usage(e.out())
				return exitOK
			}
			// All are known before any is described, not to have the
			// error scroll away.
			var cmds []*command
			for _, name := range args {
				c := lookup(name)
				if c == nil {
					e.errorf("unknown command %q", name)
					return exitUsage
				}
				cmds = append(cmds, c)
			}
			for i, c := range cmds {
				if i > 0 {
					e.printf("\n")
				}
				commandHelp(e.out(), c)
			}
			return exitOK
		},
	})
}

func main() {
	relayMain()
	ccrash.Panics()
	takeSignals()
	e := &env{stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr}
	e.run = e.runTool
	rv := dispatch(e, os.Args[1:])
	if s := stopAsked(); s != nil {
		endBy(s)
	}
	os.Exit(rv)
}
