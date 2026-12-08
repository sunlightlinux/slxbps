package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sunlightlinux/slxbps/internal/history"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

func init() {
	register(&command{
		name: "history", alias: "hs", group: "History", operand: "[OPERATION]",
		summary: "Show the operations done, or go back to the state after one",
		long: "Without arguments, lists the operations recorded for this system, the\n" +
			"newest last: its number, when, what, and how many packages it installed\n" +
			"(+), changed the version of (~), removed (-) and changed the marks of (*).\n" +
			"With the number of an operation, lists the packages it changed.\n" +
			"\n" +
			"Operations done through slxbps are recorded as they happen. A change made\n" +
			"otherwise, with xbps-install say, is noticed at the next operation and\n" +
			"recorded as \"external\".\n" +
			"\n" +
			"--takeback N brings the packages back to what they were after operation N:\n" +
			"packages installed since are removed, packages removed since are installed,\n" +
			"and the others return to the version they had. The old versions are taken\n" +
			"from the package cache, where a signature made by a repository key you\n" +
			"trust still stands for each, or from the repositories when they still have\n" +
			"them. If one version cannot be had, nothing is changed. Configuration files\n" +
			"and data are not part of this: only which packages are installed, at\n" +
			"which version, and their marks.",
		flags: []flag{
			{"last", 'l', "N", "List only the last N operations"},
			{"snapshot", 's', "", "Record the present state as an operation of its own"},
			{"takeback", 't', "N", "Go back to the state after operation N"},
			{"unverified", 0, "", "With --takeback: accept cached packages that have no valid signature"},
		},
		max:  1,
		json: true,
		run:  runHistory,
	})
}

func runHistory(e *env, args []string) int {
	cur, rootdir, err := e.snapshot()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	st := history.Open(rootdir)
	n := 0
	for _, o := range []string{"snapshot", "takeback"} {
		if e.opts.has(o) {
			n++
		}
	}
	if n+len(args) > 1 {
		e.errorf("history: one of --snapshot, --takeback and an operation number")
		return exitUsage
	}
	if e.opts.has("json") && n > 0 {
		e.errorf("history: --json is for the list and for one operation")
		return exitUsage
	}
	switch {
	case e.opts.has("snapshot"):
		if e.opts.has("dry-run") {
			return exitOK
		}
		// On an empty record this snapshot is the first entry itself.
		if ids, err := st.IDs(); err != nil || len(ids) > 0 {
			if err == nil {
				err = catchUp(st, cur)
			}
			if err != nil {
				e.errorf("history: %v", err)
				return exitFailure
			}
		}
		entry := &history.Entry{Date: time.Now(), Type: "snapshot", Command: e.argv, State: cur}
		if err := st.Add(entry); err != nil {
			e.errorf("history: %v", err)
			return exitFailure
		}
		e.printf("Recorded the present state as operation %d: %d packages.\n", entry.ID, len(cur))
		return exitOK
	case e.opts.has("takeback"):
		id, err := strconv.Atoi(e.opts.last("takeback", ""))
		if err != nil || id < 1 {
			e.errorf("history: invalid operation number %q", e.opts.last("takeback", ""))
			return exitUsage
		}
		return takeback(e, st, cur, id)
	case len(args) == 1:
		id, err := strconv.Atoi(args[0])
		if err != nil || id < 1 {
			e.errorf("history: invalid operation number %q", args[0])
			return exitUsage
		}
		return showOperation(e, st, id)
	}
	return listHistory(e, st, cur)
}

// previousState is the state before the entry at index i of ids: that
// of the entry before it, or nothing for the first.
func previousState(st *history.Store, ids []int, i int) (history.State, error) {
	if i == 0 {
		return history.State{}, nil
	}
	prev, err := st.Load(ids[i-1])
	if err != nil {
		return nil, err
	}
	return prev.State, nil
}

func listHistory(e *env, st *history.Store, cur history.State) int {
	ids, err := st.IDs()
	if err != nil {
		e.errorf("history: %v", err)
		return exitFailure
	}
	if len(ids) == 0 && !e.opts.has("json") {
		e.printf("No operation is recorded yet. The first one done through slxbps starts the history;\n" +
			"\"slxbps history --snapshot\" starts it now.\n")
		return exitOK
	}
	first := 0
	if e.opts.has("last") {
		n, err := strconv.Atoi(e.opts.last("last", ""))
		if err != nil || n < 1 {
			e.errorf("history: invalid number %q", e.opts.last("last", ""))
			return exitUsage
		}
		if n < len(ids) {
			first = len(ids) - n
		}
	}
	var rows [][]string
	ops := []jsonOperation{}
	var last *history.Entry
	for i := first; i < len(ids); i++ {
		en, err := st.Load(ids[i])
		if err != nil {
			e.errorf("history: %v", err)
			return exitFailure
		}
		prev, err := previousState(st, ids, i)
		if err != nil {
			e.errorf("history: %v", err)
			return exitFailure
		}
		ops = append(ops, jsonOp(en, prev))
		c := history.Diff(prev, en.State)
		changes := fmt.Sprintf("+%d ~%d -%d", len(c.Installed), len(c.Upgraded)+len(c.Downgraded), len(c.Removed))
		if len(c.Marked) > 0 {
			changes += fmt.Sprintf(" *%d", len(c.Marked))
		}
		if en.Type == "snapshot" {
			changes = fmt.Sprintf("%d packages", len(en.State))
		}
		what := en.Type
		if en.Status != 0 {
			what += fmt.Sprintf(" (failed: %d)", en.Status)
		}
		cmd := "-"
		if len(en.Command) > 1 {
			cmd = strings.Join(en.Command[1:], " ")
		}
		rows = append(rows, []string{strconv.Itoa(en.ID), en.Date.Local().Format("2006-01-02 15:04"), what, changes, cmd})
		last = en
	}
	if e.opts.has("json") {
		return e.jsonOut(ops)
	}
	e.table([]string{"NO", "DATE", "OPERATION", "CHANGES", "COMMAND"}, rows)
	if last != nil && !last.State.Equal(cur) {
		e.printf("\nThe packages have changed since operation %d, outside slxbps; the next operation records that.\n", last.ID)
	}
	return exitOK
}

func showOperation(e *env, st *history.Store, id int) int {
	ids, err := st.IDs()
	if err != nil {
		e.errorf("history: %v", err)
		return exitFailure
	}
	idx := -1
	for i, v := range ids {
		if v == id {
			idx = i
		}
	}
	if idx < 0 {
		e.errorf("no operation %d in the history", id)
		return exitFailure
	}
	en, err := st.Load(id)
	if err != nil {
		e.errorf("history: %v", err)
		return exitFailure
	}
	prev, err := previousState(st, ids, idx)
	if err != nil {
		e.errorf("history: %v", err)
		return exitFailure
	}
	if e.opts.has("json") {
		return e.jsonOut(jsonOp(en, prev))
	}
	e.printf("Operation %d: %s, %s\n", en.ID, en.Type, en.Date.Local().Format("2006-01-02 15:04:05"))
	if len(en.Command) > 0 {
		e.printf("Command:   %s\n", strings.Join(en.Command, " "))
	}
	if en.Status != 0 {
		e.printf("Status:    failed with %d\n", en.Status)
	}
	e.printf("Packages:  %d afterwards\n", len(en.State))
	if en.Type == "snapshot" && idx == 0 {
		e.printf("\nThe first entry: it records the packages that were there.\n")
		return exitOK
	}
	lines := changeLines(history.Diff(prev, en.State))
	if len(lines) == 0 {
		e.printf("\nNo package changed.\n")
		return exitOK
	}
	e.printf("\n%s\n", strings.Join(lines, "\n"))
	return exitOK
}

// confirm asks a question whose default answer is no.
func confirm(e *env, question string) bool {
	if e.opts.has("yes") {
		return true
	}
	e.printf("%s [y/N] ", question)
	line, _ := bufio.NewReader(e.stdin).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	}
	return false
}

// cachedPackage finds the binary package of pkgver in the cache.
func cachedPackage(h *xbps.Handle, pkgver string) string {
	for _, arch := range []string{h.Arch(), "noarch"} {
		p := filepath.Join(h.Cachedir, pkgver+"."+arch+".xbps")
		if st, err := os.Lstat(p); err == nil && st.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

// signedByTrustedKey reports whether file has, beside it, a signature
// made with the key of one of the configured repositories, that key
// being one the user has accepted. This is the check an installation
// from a remote repository makes; here it is made again, on a file
// that has been lying in the cache.
func signedByTrustedKey(h *xbps.Handle, file string) bool {
	if _, err := os.Stat(file + ".sig2"); err != nil {
		return false
	}
	ok := false
	h.RpoolForeach(func(r *xbps.Repo, done *bool) int {
		if r.IsSigned && r.VerifyFileSignature(file) {
			ok = true
			*done = true
		}
		return 0
	})
	return ok
}

func takeback(e *env, st *history.Store, cur history.State, id int) int {
	target, err := st.Load(id)
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	plan := history.MakePlan(cur, target.State)
	if plan.Empty() {
		e.printf("The packages are as they were after operation %d: nothing to do.\n", id)
		return exitOK
	}
	e.printf("Going back to the state after operation %d (%s, %s):\n\n%s\n\n", id, target.Type,
		target.Date.Local().Format("2006-01-02 15:04"),
		strings.Join(changeLines(history.Diff(cur, target.State)), "\n"))

	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	// Where each version comes from: the repositories, if they have
	// exactly it, else the cache.
	var fromCache, missing, unsigned []string
	for _, pkgver := range plan.Install {
		out, rv := e.capture("xbps-query", e.toolArgs("xbps-query", "-R", "-p", "pkgver", "--", pkgver))
		if rv == 0 && strings.TrimSpace(out) == pkgver {
			continue
		}
		file := cachedPackage(h, pkgver)
		switch {
		case file == "":
			missing = append(missing, pkgver)
		case !signedByTrustedKey(h, file) && !e.opts.has("unverified"):
			unsigned = append(unsigned, pkgver)
		default:
			fromCache = append(fromCache, file)
		}
	}
	if len(missing) > 0 {
		e.errorf("these versions are neither in the repositories nor in the cache (%s):\n  %s\nNothing was changed.",
			h.Cachedir, strings.Join(missing, "\n  "))
		return exitFailure
	}
	if len(unsigned) > 0 {
		e.errorf("these cached packages have no signature by a repository key you trust:\n  %s\n"+
			"Nothing was changed. --unverified installs them as they are.", strings.Join(unsigned, "\n  "))
		return exitFailure
	}
	if e.opts.has("dry-run") {
		if len(plan.Install) > 0 {
			e.printf("Every version is available: %d from the cache, %d from the repositories.\n",
				len(fromCache), len(plan.Install)-len(fromCache))
		}
		e.printf("Nothing was changed.\n")
		return exitOK
	}
	if !confirm(e, "Do you want to go back?") {
		e.printf("Nothing was changed.\n")
		return exitOK
	}

	return e.recorded("takeback", func() int {
		// The packages are answered for above; the tools need not ask.
		e.opts["yes"] = []string{""}
		if len(plan.Install) > 0 {
			args := e.toolArgs("xbps-install", "-f")
			if len(fromCache) > 0 {
				repo, err := cacheRepository(e, fromCache)
				if repo != "" {
					defer os.RemoveAll(repo)
				}
				if err != nil {
					e.errorf("%v", err)
					return exitFailure
				}
				args = append(args, "--repository="+repo)
			}
			if rv := e.run("xbps-install", append(append(args, "--"), plan.Install...), nil); rv != 0 {
				return rv
			}
		}
		if len(plan.Remove) > 0 {
			args := append(e.toolArgs("xbps-remove", "--"), plan.Remove...)
			if rv := e.run("xbps-remove", args, nil); rv != 0 {
				return rv
			}
		}
		// The marks, from the state as it is now: installing set some.
		now, _, err := e.snapshot()
		if err != nil {
			e.errorf("%v", err)
			return exitFailure
		}
		modes := history.MakePlan(now, target.State).Modes
		for _, m := range []string{"auto", "manual", "hold", "unhold", "repolock", "repounlock"} {
			if len(modes[m]) == 0 {
				continue
			}
			args := append(e.toolArgs("xbps-pkgdb", "-m", m, "--"), modes[m]...)
			if rv := e.run("xbps-pkgdb", args, nil); rv != 0 {
				return rv
			}
		}
		return exitOK
	})
}

// cacheRepository makes a repository of the cached packages given: a
// directory of links to them, indexed by xbps-rindex. The caller
// removes it.
func cacheRepository(e *env, files []string) (string, error) {
	dir, err := os.MkdirTemp("", "slxbps-takeback-")
	if err != nil {
		return "", err
	}
	var links []string
	for _, f := range files {
		l := filepath.Join(dir, filepath.Base(f))
		if err := os.Symlink(f, l); err != nil {
			return dir, err
		}
		links = append(links, l)
	}
	if out, rv := e.capture("xbps-rindex", append(e.toolArgs("xbps-rindex", "-a", "--"), links...)); rv != 0 {
		return dir, fmt.Errorf("xbps-rindex failed with %d: %s", rv, strings.TrimSpace(out))
	}
	return dir, nil
}
