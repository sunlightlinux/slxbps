package main

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/internal/history"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

func takeback(e *env, st *history.Store, cur history.State, id int) int {
	target, err := st.Load(id)
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	if target.Type == history.UpdateRepo {
		return e.noWayBack(st, target)
	}
	return goTo(e, cur, target.State, wayTo{
		record: "takeback",
		same:   fmt.Sprintf("The packages are as they were after operation %d: nothing to do.", id),
		intro: fmt.Sprintf("Going back to the state after operation %d (%s, %s):", id, target.Type,
			target.Date.Local().Format("2006-01-02 15:04")),
		ask:  "Do you want to go back?",
		had:  fmt.Sprintf("operation %d had", target.ID),
		rest: fmt.Sprintf("history --takeback %d", target.ID),
	})
}

// revert takes back what operation id did, as dnf's "history undo":
// the state before it and the one after say what it changed, and that
// is undone on the state as it is now. It needs the entry before the
// operation; with one in between that cannot be read, what the
// operation did is not known.
func revert(e *env, st *history.Store, cur history.State, id int) int {
	ids, err := st.IDs()
	if err != nil {
		e.errorf("history: %v", err)
		return exitFailure
	}
	i := slices.Index(ids, id)
	if i < 0 {
		e.errorf("history: no operation %d in the history", id)
		return exitFailure
	}
	en, err := st.Load(id)
	if err != nil {
		e.errorf("history: %v", err)
		return exitFailure
	}
	if en.Type == history.UpdateRepo {
		return e.noWayBack(st, en)
	}
	var before history.State
	switch {
	case i > 0:
		prev, err := st.Load(ids[i-1])
		if err != nil {
			e.errorf("history: operation %d cannot be read, so what %d changed is not known: %v", ids[i-1], id, err)
			return exitFailure
		}
		before = prev.State
	case id == 1 && en.Type != "snapshot":
		before = history.State{}
	default:
		e.errorf("history: operation %d starts the record: what it changed is not known", id)
		return exitFailure
	}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	needs := newNeeds(h, cur)
	target, kept := history.Revert(before, en.State, cur, needs.by)
	// What is removed is asked of xbps-remove too, before anything is
	// done: the plan is not to have what it refuses then.
	for again := true; again; {
		var rv int
		if again, rv = needs.ask(e, target); rv != exitOK {
			return rv
		}
		if again {
			target, kept = history.Revert(before, en.State, cur, needs.by)
		}
	}
	for _, k := range kept {
		switch {
		case k.NeededBy != "":
			e.errorf("%s, which operation %d installed, is needed by %s: left as it is", k.Name, id, k.NeededBy)
		case k.Marked:
			e.errorf("%s, which operation %d installed, was marked or held since: left as it is", k.Name, id)
		case k.Now == "":
			e.errorf("%s was removed since operation %d: left as it is", k.Name, id)
		case k.Then == "":
			e.errorf("%s was installed again since operation %d (%s): left as it is", k.Name, id, k.Now)
		case k.Then == k.Now:
			e.errorf("%s was installed again since operation %d, another build of %s: left as it is", k.Name, id, k.Now)
		default:
			e.errorf("%s is at %s since operation %d left it at %s: left as it is", k.Name, k.Now, id, k.Then)
		}
	}
	return goTo(e, cur, target, wayTo{
		record: "revert",
		same:   fmt.Sprintf("Nothing of what operation %d did is left to take back.", id),
		intro: fmt.Sprintf("Taking back what operation %d (%s, %s) did:", id, en.Type,
			en.Date.Local().Format("2006-01-02 15:04")),
		ask:  "Do you want to take it back?",
		had:  fmt.Sprintf("operation %d had before it", id),
		rest: fmt.Sprintf("history --revert %d", id),
	})
}

// modeOrder are the modes of a plan, as they are set.
var modeOrder = []string{"auto", "manual", "hold", "unhold", "repolock", "repounlock"}

// wayTo is what goTo says of the state it brings the packages to, and
// how the operation is recorded.
type wayTo struct {
	record string // the operation of the history
	same   string // said when the packages are in that state
	intro  string // said ahead of the changes
	ask    string // the question before anything is changed
	had    string // "operation N had": what a build was wanted from
	rest   string // the command that goes the rest of a way that failed
}

// goTo brings the installed packages to the state target: the
// versions (from the repositories, the cache or the files slxbps kept,
// each verified), the packages there and not, and their marks. It is
// the way back of history --takeback and of downgrade.
func goTo(e *env, cur, target history.State, w wayTo) int {
	// Going back removes and replaces versions as any operation does,
	// and the way forward again is kept the same way.
	repacking, rv := e.wantRepack()
	if rv != exitOK {
		return rv
	}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	plan := history.MakePlan(cur, target)
	gone := len(plan.Remove)
	target, removeFirst, rv := e.keepOnTheWay(h, cur, target, plan)
	if rv != exitOK {
		return rv
	}
	if plan.Empty() {
		if len(plan.Remove) < gone {
			w.same = "There is nothing else to do."
		}
		e.sayf("%s\n", w.same)
		return exitOK
	}
	lines := changeLines(history.Diff(cur, target))
	// One left half removed before is no state to go back to, or to
	// stay in: whatever this way back is for, its removal is finished.
	for _, name := range plan.Remove {
		if c := cur[name]; c.State == "half-removed" && target[name].State == c.State {
			lines = append(lines, fmt.Sprintf("  %-10s %s (it is half removed: that is finished)", "removed", c.Pkgver))
		}
	}
	e.sayf("%s\n\n%s\n\n", w.intro, strings.Join(lines, "\n"))

	src := findSources(e, h, plan.Install, plan.Builds, true)
	if rv := stoppedStatus(); rv != exitOK {
		return rv
	}
	if len(src.missing) > 0 {
		e.errorf("these versions are neither in the repositories nor in the cache (%s):\n  %s\nNothing was changed. (An operation given --repack keeps the versions it replaces.)",
			h.Cachedir, strings.Join(src.missing, "\n  "))
		return exitFailure
	}
	if len(src.damaged) > 0 {
		return src.refuseDamaged(e)
	}
	if len(src.unsigned) > 0 {
		return src.refuseUnsigned(e)
	}
	// After what cannot be done at all: --ignore-safety would not
	// help with that.
	if rv := safeToGoBack(e, h, plan.Remove, target); rv != exitOK {
		return rv
	}
	if e.opts.has("dry-run") {
		if len(plan.Install) > 0 {
			src.sayAvailable(e, len(plan.Install))
		}
		e.printf("Nothing was changed.\n")
		return exitOK
	}
	if rv := e.writable(h.Metadir); rv != exitOK {
		return rv
	}
	if !confirm(e, w.ask) {
		e.printf("Nothing was changed.\n")
		return exitOK
	}

	return e.recorded(w.record, func() int {
		// The packages are answered for above; the tools need not ask.
		e.opts["yes"] = []string{""}
		install, clean, rv := src.installArgs(e, plan.Install)
		defer clean()
		if rv != exitOK {
			return rv
		}
		remove := append(e.toolArgs("xbps-remove", "--"), plan.Remove...)
		// An old version may replace a package, which XBPS then removes.
		if len(plan.Install) > 0 {
			// EBUSY: the run says why it stops.
			if install, rv = safeToInstall(e, install); rv != exitOK && rv != int(syscall.EBUSY) {
				return rv
			}
		}

		steps, rv := orderOfSteps(e, plan, install, remove, removeFirst)
		if rv != exitOK {
			return rv
		}

		// Before a mark is taken off: this is done here and not by a
		// tool, a large package takes its time, and a signal then ends
		// slxbps where it is, with nothing to put a mark back.
		if repacking {
			for _, name := range plan.Remove {
				repackSaying(e, h, name)
			}
			for _, pkgver := range plan.Install {
				if name, _ := xbps.PkgName(pkgver); cur[name].Pkgver != "" {
					repackSaying(e, h, name)
				}
			}
		}

		// A package on hold or locked to its repository is not put at
		// another version by XBPS. Those marks are taken off the ones
		// whose version changes; the marks of the target are set at the
		// end, and these are put back if the way there fails.
		held, locked := marked(cur, plan.Install)
		// Noted first: killed from here on, slxbps leaves the names
		// for the next operation to put the marks back.
		// So are the marks of what is installed on the way: a repeat
		// would take a package without them for installed since.
		if err := noteMarks(h.Rootdir, cur, target, plan.Install); err != nil {
			e.errorf("%v; nothing was changed", err)
			return exitFailure
		}
		// What this way back sets is no more to be set by the next
		// operation. The marks of others, that an earlier one left to
		// be set and that could not be yet, are.
		settled := func() {
			e.forgetMarks(h.Rootdir, func(name string) bool {
				t, stays := target[name]
				c, had := cur[name]
				return !stays || !had || !history.State{name: t}.Equal(history.State{name: c})
			})
		}
		putBack, marksSet, rv := liftMarks(e, h.Rootdir, held, locked)
		if rv != 0 {
			settled()
			return rv
		}
		// What an operation that was interrupted left unpacked and has
		// the version it is to have needs no more than its last step.
		steps = append(steps, "xbps-reconfigure")
		for i, tool := range steps {
			args, n := install, len(plan.Install)
			switch tool {
			case "xbps-remove":
				args, n = remove, len(plan.Remove)
			case "xbps-reconfigure":
				args, n = append(e.toolArgs(tool, "--"), plan.Configure...), len(plan.Configure)
			}
			if n == 0 {
				continue
			}
			if rv := runTransaction(e, tool, args); rv != 0 {
				e.beforeMarks(rv)
				putBack()
				if e.partOfTheWay(cur, target, w, tool, rv, i > 0) {
					settled()
				}
				return rv
			}
		}
		// The marks, from the state as it is now: installing set some.
		now, _, err := e.snapshot()
		if err != nil {
			e.errorf("%v", err)
			return exitFailure
		}
		// A version taken from the repositories is the build they
		// have. Where that is not the one recorded, it is said: the
		// versions are back and the files of these are not.
		other := otherBuilds(now, plan.Install, plan.Builds)
		e.beforeMarks(exitOK)
		modes := history.MakePlan(now, target).Modes
		failed, asLifted := exitOK, false
		for _, m := range modeOrder {
			if rv := e.restoreMode(m, modes[m]); rv != 0 {
				failed = cmp.Or(failed, rv)
				if m != "auto" && m != "manual" {
					asLifted = true
				}
			}
		}
		// The names stay noted while one may still be without the mark
		// that was taken off it, and only then: what the note has is put
		// back by the next operation, on what was to have it no more too.
		if !asLifted {
			marksSet()
		}
		if failed != 0 {
			e.errorf("the versions are back; setting the marks failed with %d", failed)
			return failed
		}
		settled()
		if len(other) > 0 {
			return sayOtherBuilds(e, h, plan, other, w.had)
		}
		return exitOK
	})
}

// keepOnTheWay takes out of the plan of a way back from cur to target what
// cannot be removed on it, says so, and gives the target with it. That is
// a package that replaces one of the target: xbps-remove takes away what a
// package replaces along with it, whoever needs that. It can go only ahead
// of the installation of the other, when nothing needs it; removeFirst is
// whether it does. And it is a half removed package that one which stays
// needs, and what those that are left need themselves.
func (e *env) keepOnTheWay(h *xbps.Handle, cur, target history.State, plan *history.Plan) (_ history.State, removeFirst bool, rv int) {
	n := newNeeds(h, cur)
	left := map[string]string{} // and why
	for _, name := range plan.Remove {
		replaced, there := n.replacedBy(name, target)
		switch {
		case replaced == "":
		case there:
			left[name] = fmt.Sprintf("replaces %s, which xbps-remove would remove with it", replaced)
		default:
			removeFirst = true
		}
	}
	if removeFirst {
		var out both
		args := append(append([]string{"-n"}, e.toolArgs("xbps-remove", "--")...), plan.Remove...)
		rv := e.run("xbps-remove", args, &out)
		if unanswered(rv) {
			return nil, false, cmp.Or(stoppedStatus(), rv)
		}
		if rv != 0 || len(left) > 0 {
			removeFirst = false
			for _, name := range plan.Remove {
				if replaced, _ := n.replacedBy(name, target); replaced != "" && left[name] == "" {
					left[name] = fmt.Sprintf("replaces %s, which xbps-remove would remove with it, and cannot be removed before", replaced)
				}
			}
		}
	}
	for _, name := range plan.Remove {
		if cur[name].State != "half-removed" || target[name].State != "half-removed" {
			continue
		}
		stay := maps.Clone(target)
		maps.DeleteFunc(stay, func(o string, p history.Pkg) bool { return p.State == "half-removed" })
		if by := n.by(name, stay); len(by) > 0 && left[name] == "" {
			left[name] = "is half removed, and needed by " + by[0]
		}
	}
	if len(left) == 0 {
		return target, removeFirst, exitOK
	}
	for again := true; again; {
		again = false
		stay := history.State{}
		for name := range left {
			stay[name] = cur[name]
		}
		for _, name := range plan.Remove {
			if left[name] == "" {
				if by := n.by(name, stay); len(by) > 0 {
					left[name], again = "is needed by "+by[0], true
				}
			}
		}
	}
	target = maps.Clone(target)
	for _, name := range plan.Remove {
		if why := left[name]; why != "" {
			e.errorf("%s %s: left as it is", name, why)
			target[name] = cur[name]
		}
	}
	plan.Remove = slices.DeleteFunc(plan.Remove, func(name string) bool { return left[name] != "" })
	return target, false, exitOK
}

// partOfTheWay is called when a tool of the way from cur to target ended
// with rv, after an earlier one had done its part or not. The packages
// that are at the version they were to have get the marks that go with
// it: what goes the rest of the way later finds nothing to do for them,
// or takes them for installed since by somebody. It says whether all of
// those marks are set.
func (e *env) partOfTheWay(cur, target history.State, w wayTo, tool string, rv int, after bool) bool {
	now, _, err := e.snapshot()
	if err != nil {
		return false
	}
	is, want := history.State{}, history.State{}
	for name, p := range now {
		c, had := cur[name]
		if had && c.Pkgver == p.Pkgver && c.SameBuild(p) && c.State == p.State {
			continue
		}
		after = true
		if t, ok := target[name]; ok && t.Pkgver == p.Pkgver && t.SameBuild(p) {
			is[name], want[name] = p, t
		}
	}
	for name := range cur {
		if _, ok := now[name]; !ok {
			after = true
		}
	}
	if !after {
		return true
	}
	modes := history.MakePlan(is, want).Modes
	set := true
	for _, m := range modeOrder {
		set = e.restoreMode(m, modes[m]) == exitOK && set
	}
	recorded := ""
	if !e.opts.has("no-history") {
		recorded = "\nThe state as it is now is recorded; \"slxbps history\" shows it."
	}
	when := ""
	if !unanswered(rv) {
		// The same would stop it again.
		when = "When what " + tool + " says is put right, "
	}
	e.errorf("%s failed with %d: the packages are part of the way back.%s\n%s\"slxbps %s\" goes the rest of it.", tool, rv, recorded, when, w.rest)
	return set
}

// orderOfSteps says which tool of a way back runs first, with what
// install and remove have for them, and the status to end with when
// neither can. With removeFirst that has been asked of the removal, and it
// goes first.
func orderOfSteps(e *env, plan *history.Plan, install, remove []string, removeFirst bool) ([]string, int) {
	// Which goes first depends on the packages. Installing first
	// is refused when a package to be removed needs one of the
	// newer versions; removing first, when one of the newer
	// versions needs a package to be removed. A dry run of each
	// says which can be done.
	installFirst := []string{"xbps-install", "xbps-remove"}
	if len(plan.Install) == 0 || len(plan.Remove) == 0 {
		return installFirst, exitOK
	}
	probe := func(tool string, args []string) (string, int) {
		var out both
		rv := e.run(tool, append([]string{"-n"}, args...), &out)
		return out.String(), rv
	}
	msg, rv := probe("xbps-install", install)
	switch {
	case unanswered(rv):
		// Ended by a signal it has no answer: nothing was changed.
		return nil, rv
	case rv == 0 && !removeFirst:
		return installFirst, exitOK
	case rv == int(syscall.EBUSY):
		// While the xbps package has an update, XBPS installs
		// nothing else: removing first would leave the way back
		// half gone.
		e.errorf("the %[1]s package has an update, which XBPS installs before anything else, and the old versions cannot be installed until it is:\n"+
			"\"slxbps upgrade %[1]s\", then go back again. Nothing was changed.", cmp.Or(e.manager(), "xbps"))
		return nil, rv
	}
	if _, rv := probe("xbps-remove", remove); rv != 0 {
		if unanswered(rv) {
			return nil, rv
		}
		e.errorf("the old versions cannot be installed while the packages to remove are there,\n"+
			"and those cannot be removed while the present versions are:\n%s\nNothing was changed.",
			strings.TrimSpace(e.hide(msg)))
		return nil, exitFailure
	}
	return []string{"xbps-remove", "xbps-install"}, exitOK
}

// sayOtherBuilds says that a way back brought the versions of the plan
// and, of those in other, another build than the one that had names.
func sayOtherBuilds(e *env, h *xbps.Handle, plan *history.Plan, other []string, had string) int {
	hint := "Going back to a build needs a file of it, in the cache or kept by --repack."
	for _, pkgver := range other {
		if f := cachedPackage(h, pkgver); f != "" && buildOf(f) == plan.Builds[pkgver] && !e.opts.has("unverified") && readWhole(f) == nil {
			hint = "The cache has that build, without a signature that stands: --unverified takes it."
		}
	}
	e.errorf("the versions are back, but what was installed of these is another build than the one\n"+
		"%s:\n  %s\n%s", had, strings.Join(other, "\n  "), hint)
	return exitFailure
}

// marked are the packages of pkgvers that st has on hold, and those it
// has locked to their repository, by their names.
func marked(st history.State, pkgvers []string) (held, locked []string) {
	for _, pkgver := range pkgvers {
		name, _ := xbps.PkgName(pkgver)
		if st[name].Hold {
			held = append(held, name)
		}
		if st[name].Repolock {
			locked = append(locked, name)
		}
	}
	return held, locked
}

// otherBuilds are those of pkgvers that are installed now and are
// another build of that version than the one wanted, where that is
// known: a version taken from the repositories is the build they have.
func otherBuilds(now history.State, pkgvers []string, builds map[string]string) []string {
	var other []string
	for _, pkgver := range pkgvers {
		name, _ := xbps.PkgName(pkgver)
		if p := now[name]; p.Pkgver == pkgver && !p.SameBuild(history.Pkg{Build: builds[pkgver]}) {
			other = append(other, pkgver)
		}
	}
	return other
}
