package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sunlightlinux/slxbps/internal/history"
	"github.com/sunlightlinux/slxbps/internal/reponews"
	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

func init() {
	register(&command{
		reads: true,
		name:  "status", alias: "st", group: "Maintenance",
		summary: "Show the state of the system's packages at a glance",
		long: "Shows, in a few lines, what the other commands would be asked one by one:\n" +
			"how many packages are installed and how many of them on request, on hold,\n" +
			"not fully installed or orphans; the repositories in use, and of each\n" +
			"whether its index was fetched and is signed; how many packages an upgrade\n" +
			"would change, by the indexes as they were last fetched; what the cache\n" +
			"holds; the last operation of the history; and whether the last change\n" +
			"can be undone, that is whether the versions before it are still to be\n" +
			"had. It changes nothing and fetches nothing.",
		runs: "xbps-install -un, for the upgrades",
		json: true,
		run:  runStatus,
	})
}

type jsonStatus struct {
	Packages struct {
		Installed int `json:"installed"`
		Requested int `json:"requested"`
		Hold      int `json:"hold"`
		Repolock  int `json:"repolock"`
		Pending   int `json:"pending"`
		Orphans   int `json:"orphans"`
	} `json:"packages"`
	Repositories []jsonStatusRepo `json:"repositories"`
	// Upgrades is null when it could not be worked out.
	Upgrades  *int          `json:"upgrades"`
	Cache     jsonFiles     `json:"cache"`
	KeptFiles jsonFiles     `json:"kept_files"`
	History   jsonStatusLog `json:"history"`
	Settings  jsonSettings  `json:"settings"`
	// ToMerge counts the configuration files with a new version
	// that XBPS left beside them.
	ToMerge int `json:"to_merge"`
	// Keys counts the repository keys that were accepted, and those
	// of them whose file is not the key it is named for or cannot be
	// read ("list-keys" says which).
	Keys struct {
		Accepted int `json:"accepted"`
		Faulty   int `json:"faulty"`
		// Error is why the keys could not be listed, when they could
		// not: key_accepted of the repositories then says nothing.
		Error string `json:"error,omitempty"`
	} `json:"keys"`
	// NewsError is why the list of what came new to the repositories
	// cannot be read, when it cannot: nothing more is written to it
	// until it is put right, and only list-newest would say so.
	NewsError string `json:"news_error,omitempty"`
	// Restart is what needs-restart would say, counted; left out
	// for a root that is not this system's.
	Restart *restartState `json:"restart,omitempty"`
}

// jsonSettings is what etc/slxbps.conf says. Error is why it could
// not be read, when it could not: the operations that change
// packages refuse to start until that is put right.
type jsonSettings struct {
	Repack          bool `json:"repack"`
	HistoryKeep     int  `json:"history_keep"` // 0: every operation is kept
	DownloadRetries int  `json:"download_retries"`
	BandwidthLimit  int  `json:"bandwidth_limit"` // KB a second; 0: none
	// Exclude are the patterns of what no upgrade changes.
	Exclude []string `json:"exclude"`
	Error   string   `json:"error,omitempty"`
}

type jsonStatusRepo struct {
	URL string `json:"url"`
	// Indexed is false when the repository has no index here: it was
	// never fetched, or the directory has none.
	Indexed bool `json:"indexed"`
	Signed  bool `json:"signed"`
	// KeyAccepted says, of a signed one, that its key is among the
	// accepted ones: without that nothing of it is installed.
	KeyAccepted bool `json:"key_accepted"`
	// KeyState is the state list-keys gives that key, "ok" or why
	// nothing is installed for it; not there when it was not
	// accepted, or the keys cannot be listed.
	KeyState string `json:"key_state,omitempty"`
	Remote   bool   `json:"remote"`
	Packages int    `json:"packages"`
	// Dated is when a remote repository last changed its index, as
	// the server said when it was fetched (XBPS keeps that as the
	// time of the file): old, and the repository or the mirror is
	// no longer kept up, whatever "update-repo" fetches.
	Dated string `json:"dated,omitempty"`
}

type jsonFiles struct {
	Packages int   `json:"packages"`
	Bytes    int64 `json:"bytes"`
}

type jsonStatusLog struct {
	Operations int            `json:"operations"`
	Last       *jsonOperation `json:"last"`
	// Unrecorded says the packages are not as the last operation
	// left them: something changed them without slxbps.
	Unrecorded bool `json:"unrecorded_changes"`
	// Undo is what "history --undo" would do, null when there is
	// nothing to undo.
	Undo *jsonUndo `json:"undo"`
}

// jsonUndo says where an undo would go and whether it can: Versions
// is the number of packages it would install, Missing those of them
// that are neither in a repository, nor in the cache with a signature
// that counts, nor among the kept files.
type jsonUndo struct {
	To       int `json:"to"`
	Versions int `json:"versions"`
	Missing  int `json:"missing"`
}

// countPackages counts the binary packages of a directory.
func countPackages(dir string) jsonFiles {
	var f jsonFiles
	ents, _ := os.ReadDir(dir)
	for _, de := range ents {
		if _, _, ok := cachedName(de.Name()); !ok {
			continue
		}
		if fi, err := os.Lstat(filepath.Join(dir, de.Name())); err == nil && fi.Mode().IsRegular() {
			f.Packages++
			f.Bytes += fi.Size()
		}
	}
	return f
}

// upgradesBeside starts upgrades and returns what waits for its answer.
// What xbps-install has to say is shown then, not in the middle of what
// this command says meanwhile. A signal to stop that comes before that
// is kept, so that what was held back is shown and no tool is left
// running: the command then ends by it, the third answer being the
// status for that, and otherwise 0.
func upgradesBeside(e *env) func() ([][]string, int, int) {
	var said bytes.Buffer
	beside := *e
	beside.stderr = &said
	beside.run = func(tool string, args []string, out io.Writer) int {
		// (One that is so already has what this one says as its end.)
		if a, ok := out.(*apart); ok {
			return e.run(tool, args, a)
		}
		return e.run(tool, args, &apart{out, &said})
	}
	release := keepStops()
	var lines [][]string
	var rv int
	done := make(chan struct{})
	go func() {
		defer close(done)
		lines, rv = upgrades(&beside)
	}()
	return func() ([][]string, int, int) {
		<-done
		io.WriteString(e.stderr, e.hide(said.String()))
		if s := release(); s != nil {
			return lines, rv, 128 + int(s.(syscall.Signal))
		}
		return lines, rv, 0
	}
}

func runStatus(e *env, _ []string) int {
	s, rv := statusOf(e)
	if rv != exitOK {
		return rv
	}
	if e.opts.has("json") {
		return e.jsonOut(s)
	}
	showStatus(e, s)
	return exitOK
}

// statusOf finds out what status shows, and prints none of it: only, on
// standard error, what could not be found out. rv is exitOK when s is
// to be shown.
func statusOf(e *env) (s jsonStatus, rv int) {
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return s, exitFailure
	}
	cur, _, err := e.snapshot()
	if err != nil {
		e.errorf("%v", err)
		return s, exitFailure
	}
	for _, p := range cur {
		if p.State != "installed" {
			s.Packages.Pending++
			continue
		}
		s.Packages.Installed++
		if !p.Auto {
			s.Packages.Requested++
		}
		if p.Hold {
			s.Packages.Hold++
		}
		if p.Repolock {
			s.Packages.Repolock++
		}
	}
	s.Restart = stillRunning(h.Rootdir)
	// xbps-install reads the indexes to say what an upgrade would do,
	// and so does this command to say what the repositories have: both
	// at once. It starts after the look at what is running, not to be
	// seen there.
	joinUpgrades := func() ([][]string, int, int) { return nil, 0, 0 }
	if len(h.Repositories) > 0 {
		joinUpgrades = upgradesBeside(e)
	}
	if rv := h.PkgdbInit(); rv == 0 {
		s.Packages.Orphans = h.FindPkgOrphans(nil).Len()
		s.ToMerge = len(pendingConf(h, cur.Names()))
	}

	// RpoolForeach drops from the list what it cannot open.
	uris := append([]string{}, h.Repositories...)
	h.RpoolForeach(func(*xbps.Repo, *bool) int { return 0 })
	s.Repositories = []jsonStatusRepo{}
	keyState := map[string]string{}
	if _, err := reponews.News(h.Rootdir); err != nil {
		s.NewsError = err.Error()
	}
	keys, err := acceptedKeys(h)
	if err != nil {
		s.Keys.Error = err.Error()
	} else {
		for _, k := range keys {
			s.Keys.Accepted++
			if k.State != "ok" {
				s.Keys.Faulty++
			}
			keyState[k.Fingerprint] = k.State
		}
	}
	for _, uri := range uris {
		jr := jsonStatusRepo{URL: redactURL(uri), Remote: xbps.IsRemote(uri)}
		if r := h.RpoolGetRepo(uri); r != nil {
			jr.Indexed, jr.Signed, jr.Packages = true, r.IsSigned, r.Idx.Len()
			if fi, err := os.Stat(repodataPath(h, uri)); err == nil && jr.Remote {
				jr.Dated = fi.ModTime().UTC().Format(time.RFC3339)
			}
			if declared, ok := r.Idxmeta.Get("public-key").(plist.Data); ok && r.IsSigned {
				jr.KeyState = keyState[xbps.Pubkey2fp(declared)]
				jr.KeyAccepted = jr.KeyState == "ok"
			}
		}
		s.Repositories = append(s.Repositories, jr)
	}

	lines, rv, stop := joinUpgrades()
	if stop != 0 {
		return s, stop
	}
	if len(uris) > 0 {
		if rv == 0 {
			// A package on hold is in the dry run too, as one the
			// upgrade leaves as it is.
			n := 0
			for _, l := range lines {
				if l[1] != "hold" {
					n++
				}
			}
			s.Upgrades = &n
		}
	}
	s.Cache = countPackages(h.Cachedir)
	s.KeptFiles = countPackages(keptDir(h))

	st := history.Open(h.Rootdir)
	ids, err := st.IDs()
	if err != nil {
		e.errorf("history: %v", err)
		return s, exitFailure
	}
	s.History.Operations = len(ids)
	for i := len(ids) - 1; i >= 0; i-- {
		en, err := st.Load(ids[i])
		if err != nil {
			continue
		}
		prev, known := previousState(st, ids, i, en)
		op := jsonOp(en, prev, known)
		s.History.Last = &op
		s.History.Unrecorded = !en.State.Equal(cur)
		break
	}
	if en, err := undoTarget(st, cur, nil); err != nil {
		e.errorf("history: %v", err)
	} else if en != nil {
		s.History.Undo = undoStatus(h, cur, en)
	}
	s.Settings.Exclude = []string{}
	if set, err := readSettings(h.Rootdir); err != nil {
		s.Settings.Error = err.Error()
	} else {
		s.Settings.Repack, s.Settings.HistoryKeep, s.Settings.DownloadRetries = set.Repack, set.HistoryKeep, set.DownloadRetries
		s.Settings.BandwidthLimit = set.BandwidthLimit
		s.Settings.Exclude = append(s.Settings.Exclude, set.Exclude...)
	}
	return s, exitOK
}

// undoStatus says what an undo to the entry en would take, and whether
// each version is to be had.
func undoStatus(h *xbps.Handle, cur history.State, en *history.Entry) *jsonUndo {
	u := jsonUndo{To: en.ID}
	plan := history.MakePlan(cur, en.State)
	for _, pkgver := range plan.Install {
		u.Versions++
		// As a takeback looks for them: a file of another
		// build than the recorded one is not that version.
		build := plan.Builds[pkgver]
		usable := func(file string) bool {
			return file != "" && (build == "" || buildOf(file) == build)
		}
		d, _ := h.RpoolGetPkg(pkgver)
		if build != "" && repoHasInstalledBuild(h, pkgver, build) {
			d = nil
		}
		file := cachedPackage(h, pkgver)
		if (d == nil || d.Str("pkgver") != pkgver) && keptPackage(h, pkgver, build) == "" &&
			(!usable(file) || !signedByTrustedKey(h, file)) {
			u.Missing++
		}
	}
	return &u
}

// showStatus prints s, a line for each thing there is to say.
func showStatus(e *env, s jsonStatus) {
	p := s.Packages
	e.printf("Packages:      %d installed, %d of them on request", p.Installed, p.Requested)
	if p.Hold > 0 {
		e.printf("; %d on hold", p.Hold)
	}
	if p.Repolock > 0 {
		e.printf("; %d kept to their repository", p.Repolock)
	}
	e.printf("\n")
	if p.Pending > 0 {
		e.printf("Pending:       %d not fully installed or removed (\"slxbps list-pending\", \"slxbps configure-pending\")\n", p.Pending)
	}
	if p.Orphans > 0 {
		e.printf("Orphans:       %d, dependencies that nothing needs any more (\"slxbps remove-orphans\")\n", p.Orphans)
	}
	if s.ToMerge > 0 {
		e.printf("To merge:      %s with a new version beside %s (\"slxbps merge-conf\")\n",
			plural(s.ToMerge, "configuration file"), map[bool]string{true: "it", false: "them"}[s.ToMerge == 1])
	}
	switch {
	case len(s.Repositories) == 0:
		e.printf("Repositories:  none enabled (\"slxbps add-repo NAME URL\")\n")
	default:
		e.printf("Repositories:  %d in use\n", len(s.Repositories))
		for _, r := range s.Repositories {
			e.sayf("  %s: %s\n", r.URL, r.text(s.Keys.Error == ""))
		}
		switch {
		case s.Upgrades == nil:
			e.printf("Upgrades:      could not be worked out (\"slxbps list-upgrades\" says why)\n")
		case *s.Upgrades == 0:
			e.printf("Upgrades:      none, by the indexes as they were last fetched\n")
		default:
			e.printf("Upgrades:      %s would change (\"slxbps list-upgrades\")\n", plural(*s.Upgrades, "package"))
		}
	}
	if s.Keys.Error != "" {
		e.sayf("Keys:          cannot be listed: %s\n", s.Keys.Error)
	}
	if r := s.Restart; r != nil && (r.Processes != nil && *r.Processes > 0 || r.Reboot) {
		var what []string
		if r.Processes != nil && *r.Processes > 0 {
			n := "1 process"
			if *r.Processes > 1 {
				n = strconv.Itoa(*r.Processes) + " processes"
			}
			what = append(what, n+" still running files that were replaced")
		}
		if r.Reboot {
			what = append(what, "a reboot, the running kernel's modules are gone")
		}
		e.printf("Restart:       %s (\"slxbps needs-restart\")\n", strings.Join(what, "; "))
	}
	if s.NewsError != "" {
		e.sayf("News:          what came new to the repositories is no longer written down: %s (removing the file starts the list anew)\n", s.NewsError)
	}
	if s.Keys.Faulty > 0 {
		e.printf("Keys:          %d of the %s accepted %s not the key its file is named for, too short, or cannot be read (\"slxbps list-keys\")\n",
			s.Keys.Faulty, plural(s.Keys.Accepted, "repository key"), map[bool]string{true: "is", false: "are"}[s.Keys.Faulty == 1])
	}
	e.printf("Cache:         %s, %s", plural(s.Cache.Packages, "package"), size(s.Cache.Bytes))
	if s.KeptFiles.Packages > 0 {
		e.printf("; %s kept for going back, %s", plural(s.KeptFiles.Packages, "package file"), size(s.KeptFiles.Bytes))
	}
	e.printf("\n")
	switch {
	case s.Settings.Error != "":
		e.sayf("Settings:      %s\n               (what changes the packages does not start until that is put right)\n", s.Settings.Error)
	case s.Settings.Repack || s.Settings.HistoryKeep > 0 || s.Settings.DownloadRetries > 0 || s.Settings.BandwidthLimit > 0 || len(s.Settings.Exclude) > 0:
		var what []string
		if s.Settings.Repack {
			what = append(what, "versions about to be replaced or removed are repacked first (repack=true)")
		}
		if n := s.Settings.HistoryKeep; n > 0 {
			what = append(what, fmt.Sprintf("the history keeps its newest %s (history-keep=%d)", plural(n, "operation"), n))
		}
		if n := s.Settings.DownloadRetries; n > 0 {
			what = append(what, fmt.Sprintf("a run a download stopped is tried again %s (download-retries=%d)", plural(n, "time"), n))
		}
		if n := s.Settings.BandwidthLimit; n > 0 {
			what = append(what, fmt.Sprintf("downloads take no more than %d KB a second (bandwidth-limit=%d)", n, n))
		}
		if x := s.Settings.Exclude; len(x) > 0 {
			what = append(what, fmt.Sprintf("upgrades leave out the packages that match %s (exclude)", strings.Join(x, " ")))
		}
		e.printf("Settings:      %s\n", strings.Join(what, "\n               "))
	}
	switch l := s.History.Last; {
	case s.History.Operations == 0:
		e.printf("History:       nothing recorded yet\n")
	case l == nil:
		e.printf("History:       %s, none of which can be read\n", plural(s.History.Operations, "operation"))
	default:
		e.printf("History:       %s; the last is %d, %s", plural(s.History.Operations, "operation"), l.ID, l.Type)
		if l.Status != 0 {
			e.printf(" (failed with %d)", l.Status)
		}
		if s.History.Unrecorded {
			e.printf("; the packages have changed since, outside slxbps")
		}
		e.printf("\n")
	}
	switch u := s.History.Undo; {
	case u == nil:
	case u.Missing == 0:
		e.printf("Undo:          back to operation %d; every version it needs is at hand\n", u.To)
	default:
		e.printf("Undo:          not as things are: %d of the %s operation %d had %s nowhere (\"slxbps -n history --undo\")\n",
			u.Missing, plural(u.Versions, "version"), u.To, map[bool]string{true: "is", false: "are"}[u.Missing == 1])
	}
}

// text is the line of a repository. keysKnown says that the accepted
// keys could be listed: KeyAccepted says nothing otherwise.
func (r jsonStatusRepo) text(keysKnown bool) string {
	var what string
	switch {
	case !r.Indexed && r.Remote:
		what = "its index was never fetched (\"slxbps update-repo\")"
	case !r.Indexed:
		what = "no index there"
	// Of a local repository XBPS asks no signature.
	case r.Signed && r.Remote && r.KeyState == "too-short":
		what = plural(r.Packages, "package") + ", signed with a key that is TOO SHORT: nothing can be installed from it (\"slxbps list-keys\")"
	case r.Signed && r.Remote && !r.KeyAccepted && keysKnown:
		what = plural(r.Packages, "package") + ", signed with a key that is NOT ACCEPTED: nothing can be installed from it (\"slxbps update-repo\" asks)"
	case r.Signed:
		what = plural(r.Packages, "package") + ", signed"
	case r.Remote:
		what = plural(r.Packages, "package") + ", NOT SIGNED: nothing can be installed from it"
	default:
		what = plural(r.Packages, "package") + ", local and unsigned"
	}
	if t, err := time.Parse(time.RFC3339, r.Dated); err == nil {
		what += ", index of " + t.Local().Format("2006-01-02 15:04")
	}
	return what
}

func plural(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return strconv.Itoa(n) + " " + what + "s"
}

// redactURL hides a password in a URL, as the history does: u is one
// URL, or a line that ends with one.
func redactURL(u string) string { return redact([]string{u})[0] }
