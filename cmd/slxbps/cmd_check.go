package main

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// jsonConfFile is a configuration file that is not as its package
// has it: "changed", "missing", or "unreadable" when it could not be
// compared. New are the files XBPS left beside it, "<file>.new-
// <version>": what a later version of the package brought for a file
// that had been changed, to be merged by hand. A file that is as its
// package has it and still has such files beside it is listed too, as
// "unchanged".
type jsonConfFile struct {
	File    string   `json:"file"`
	Package string   `json:"package"`
	Pkgver  string   `json:"pkgver"`
	State   string   `json:"state"`
	New     []string `json:"new"`
}

// newVersion is what XBPS puts after ".new-": the version of the
// package, VERSION_REVISION, which has no "-" and one "_". A copy the
// admin made of such a file, ".new-1.0_1.bak", is not one of them.
var newVersion = regexp.MustCompile(`^[^-_/]+_[0-9]+$`)

// waitingNew lists the "<file>.new-<version>" files beside the
// configuration file at path, as paths of the root directory.
func waitingNew(path, file string) []string {
	out := []string{}
	ents, _ := os.ReadDir(filepath.Dir(path))
	prefix := filepath.Base(path) + ".new-"
	for _, de := range ents {
		if strings.HasPrefix(de.Name(), prefix) && de.Type().IsRegular() && newVersion.MatchString(strings.TrimPrefix(de.Name(), prefix)) {
			out = append(out, file+strings.TrimPrefix(de.Name(), filepath.Base(path)))
		}
	}
	return out
}

// checkConfFiles is check --conf-files: the configuration files of
// the packages named, or of all, that differ from what the package
// brought. XBPS keeps such a file through upgrades; this lists them.
func checkConfFiles(e *env, names []string) int {
	if e.opts.has("reinstall") || e.opts.has("dry-run") || e.opts.has("unverified") {
		e.errorf("check: --conf-files lists, and takes none of --reinstall, --dry-run and --unverified")
		return exitUsage
	}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	cur, _, err := e.snapshot()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	list := []jsonConfFile{}
	status := exitOK
	if len(names) == 0 {
		names = cur.Names()
	} else {
		if names, status = e.checkable(names); len(names) == 0 && !e.opts.has("json") {
			return status
		}
		sort.Strings(names)
	}
	for _, n := range names {
		filesd := h.PkgdbGetPkgFiles(n)
		if filesd == nil {
			// Its configuration files, which the package database says
			// it has, were not compared: that is not "as they were".
			if d := h.PkgdbGetPkg(n); d != nil && d.GetArray("conf_files").Len() > 0 {
				e.errorf("check: the list of files of %s cannot be read: its configuration files were not checked", n)
				status = exitFailure
			}
			continue
		}
		for fd := range listedFiles(filesd, "conf_files") {
			file := fd.Str("file")
			state := ""
			path := filepath.Join(h.Rootdir, file)
			// What is not a regular file is not read: a link would
			// be followed, a pipe waited on.
			if fi, err := os.Lstat(path); err == nil && !fi.Mode().IsRegular() {
				state = "changed"
			} else {
				switch rv := xbps.FileSHA256Check(path, fd.Str("sha256")); rv {
				case 0:
					state = "unchanged"
				case syscall.ERANGE:
					state = "changed"
				case syscall.ENOENT:
					state = "missing"
				default:
					state = "unreadable"
				}
			}
			waiting := waitingNew(path, file)
			if state == "unchanged" && len(waiting) == 0 {
				continue
			}
			list = append(list, jsonConfFile{file, n, cur[n].Pkgver, state, waiting})
		}
	}
	if e.opts.has("json") {
		return e.jsonFound(list, status)
	}
	if len(list) == 0 {
		if status == exitOK {
			e.printf("Every configuration file is as its package has it.\n")
		}
		return status
	}
	rows := make([][]string, 0, len(list))
	for _, c := range list {
		waiting := "-"
		if len(c.New) > 0 {
			waiting = strings.Join(c.New, " ")
		}
		rows = append(rows, []string{c.File, c.Package, c.State, waiting})
	}
	e.table([]string{"FILE", "PACKAGE", "STATE", "TO MERGE"}, rows)
	return status
}

// failedCheck reads what xbps-pkgdb wrote and returns the names of
// the packages whose files failed its check: missing, or not what the
// package had. Those are the faults that installing again puts right;
// an unmet dependency or a wrong alternative is not one.
func failedCheck(out string) []string {
	seen := map[string]bool{}
	var names []string
	for _, l := range strings.Split(out, "\n") {
		rest, ok := strings.CutPrefix(l, "ERROR: ")
		if !ok {
			continue
		}
		name, what, ok := strings.Cut(rest, ": ")
		if !ok || (what != "files check FAILED." && what != "conf files check FAILED.") {
			continue
		}
		if !seen[name] {
			seen[name] = true
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// checkable is, of the names given to check, what xbps-pkgdb is to
// check: the installed packages by their names, which is what a list of
// files is found by, and not by the pkgver, the pattern or the virtual
// package they were given as; each once, however many of these stand for
// it. The others are said, and are the status: the tool says of them that they are not installed
// among its output, and ends with 0.
func (e *env) checkable(pkgs []string) (names []string, status int) {
	// A root without a package database has no package: xbps-pkgdb makes
	// one, and ends with 0.
	h, err := e.database()
	if err != nil {
		// The tool says what is wrong with the package database.
		return pkgs, exitOK
	}
	for _, p := range pkgs {
		d := h.PkgdbGetPkg(p)
		if d == nil {
			d = providerOf(h, p)
		}
		if d == nil {
			status = e.notInstalled(p)
		} else if name := d.Str("pkgname"); !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names, status
}

// jsonFault is one thing the check of the packages found: Kind says
// what, File, Dependency or Group of what, where there is such a one,
// and Message is the line of xbps-pkgdb. Whether the check failed is the
// tool's to say, by its status: it goes on past some of what it writes.
type jsonFault struct {
	Package    string `json:"package"`
	Pkgver     string `json:"pkgver"`
	Kind       string `json:"kind"`
	File       string `json:"file,omitempty"`
	Dependency string `json:"dependency,omitempty"`
	Group      string `json:"group,omitempty"`
	Message    string `json:"message"`
}

// faultKinds are the messages of the checks of xbps-pkgdb, after the
// name of the package, and what each is about. One that is none of them
// is "other".
var faultKinds = []struct {
	kind string
	re   *regexp.Regexp
}{
	{"missing", regexp.MustCompile(`^unexistent file (?P<file>.*)$`)},
	{"changed", regexp.MustCompile(`^hash mismatch for (?P<file>.*)\.$`)},
	{"unreadable", regexp.MustCompile("^can't check `(?P<file>.*)' \\(.*\\)$")},
	{"link", regexp.MustCompile(`^(?:broken|modified) symlink (?P<file>.*?) (?:\(target: .*|points to .*)$`)},
	{"link", regexp.MustCompile("^`(?P<file>.*)' symlink with empty target object!$")},
	{"dependency", regexp.MustCompile(`^dependency not satisfied: (?P<dependency>.*)$`)},
	{"alternative", regexp.MustCompile(`^alternatives group (?P<group>\S+) symlink .*$`)},
	{"metadata", regexp.MustCompile(`^(?:cannot read .*, ignoring\.\.\.|unexistent metafile, .*|metadata file has been modified!)$`)},
}

// parseFaults reads what xbps-pkgdb wrote of the packages that pkgver
// has, by name; the lines it does not take are given back. "NAME: files
// check FAILED." sums up the lines before it, and is no fault of its
// own.
//
// A missing file is "unexistent file /usr/x." and a missing
// configuration file "unexistent file /etc/x", without the full stop. The
// first kind comes before the summary of the files, the second after it
// or with none: a name that ends in a full stop of its own keeps it. A
// summary is of the lines since the one before it, of that package.
func parseFaults(out string, pkgver map[string]string) (faults []jsonFault, rest []string) {
	faults = []jsonFault{}
	summed := map[string]int{} // how many of the faults are, by package
	for _, l := range strings.Split(out, "\n") {
		name, message, _ := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(l, "WARNING: "), "ERROR: "), ": ")
		if message == "" || pkgver[name] == "" {
			if l != "" {
				rest = append(rest, l)
			}
			continue
		}
		if message == "files check FAILED." {
			for i := summed[name]; i < len(faults); i++ {
				if f := &faults[i]; f.Package == name && f.Kind == "missing" {
					f.File = strings.TrimSuffix(f.File, ".")
				}
			}
			summed[name] = len(faults)
			continue
		}
		if message == "conf files check FAILED." {
			summed[name] = len(faults)
			continue
		}
		f := jsonFault{Package: name, Pkgver: pkgver[name], Kind: "other", Message: message}
		for _, k := range faultKinds {
			if m := k.re.FindStringSubmatch(message); m != nil {
				f.Kind = k.kind
				for i, what := range k.re.SubexpNames() {
					switch what {
					case "file":
						f.File = m[i]
					case "dependency":
						f.Dependency = m[i]
					case "group":
						f.Group = m[i]
					}
				}
				break
			}
		}
		faults = append(faults, f)
	}
	sort.SliceStable(faults, func(i, j int) bool { return faults[i].Package < faults[j].Package })
	return faults, rest
}

// jsonCheck is check --json: what xbps-pkgdb, run with args, finds
// wrong, as a list. The status is the tool's.
func jsonCheck(e *env, args []string) int {
	h, err := e.database()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	pkgver := map[string]string{}
	h.PkgdbForeach(func(d *plist.Dict, name string, _ *bool) int {
		pkgver[name] = d.Str("pkgver")
		return 0
	})
	var out both
	rv := e.run("xbps-pkgdb", args, &out)
	faults, rest := parseFaults(out.String(), pkgver)
	for _, l := range rest {
		if !strings.HasPrefix(l, "Checking ") {
			if isTerminal(e.stderr) {
				l = plain(l)
			}
			io.WriteString(e.stderr, e.hide(l+"\n"))
		}
	}
	if jrv := e.jsonOut(faults); jrv != exitOK {
		return jrv
	}
	return rv
}

// checkReinstall is check --reinstall: the check, then the packages
// whose files failed it installed again as they are recorded, version
// and build, and checked again.
func checkReinstall(e *env, pkgs []string) int {
	check := func(names []string) (string, int) {
		args := e.toolArgs("xbps-pkgdb", "-a")
		if len(names) > 0 {
			args = append(e.toolArgs("xbps-pkgdb", "--"), names...)
		}
		// What the check complains of is read, and shown where it
		// would have been written; the rest goes where it goes.
		var out errOnly
		rv := e.run("xbps-pkgdb", args, &out)
		io.WriteString(e.stderr, e.hide(out.String()))
		return out.String(), rv
	}
	// What is installed again is what the check found and the state
	// read after it: both under the lock, so that no operation that
	// was under way puts another version there in between.
	if !e.opts.has("dry-run") {
		unlock, rv := e.lockForChange()
		if rv != exitOK {
			return rv
		}
		defer unlock()
	}
	names, status := e.checkable(pkgs)
	if len(names) == 0 && len(pkgs) > 0 {
		return status
	}
	out, rv := check(names)
	if rv == exitOK {
		rv = status
	}
	failed := failedCheck(out)
	if len(failed) == 0 || stopped() != nil {
		// Nothing that installing again would put right; the status
		// is the check's.
		return rv
	}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	cur, _, err := e.snapshot()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	var pkgvers []string
	builds := map[string]string{}
	for _, name := range failed {
		p, ok := cur[name]
		if !ok {
			continue
		}
		pkgvers = append(pkgvers, p.Pkgver)
		if p.Build != "" {
			builds[p.Pkgver] = p.Build
		}
	}
	if len(pkgvers) == 0 {
		return rv
	}
	src := findSources(e, h, pkgvers, builds, false)
	if rv := stoppedStatus(); rv != exitOK {
		return rv
	}
	if len(src.missing) > 0 {
		e.errorf("these versions are neither in the repositories nor in the cache (%s), and cannot be installed again:\n  %s\nNothing was changed.",
			h.Cachedir, strings.Join(src.missing, "\n  "))
		return exitFailure
	}
	if len(src.damaged) > 0 {
		return src.refuseDamaged(e)
	}
	if len(src.unsigned) > 0 {
		return src.refuseUnsigned(e)
	}
	e.printf("To be installed again:\n  %s\n", strings.Join(pkgvers, "\n  "))
	if e.opts.has("dry-run") {
		src.sayAvailable(e, len(pkgvers))
		e.printf("Nothing was changed.\n")
		return rv
	}
	if !confirm(e, "Do you want to install them again?") {
		e.printf("Nothing was changed.\n")
		return rv
	}
	return e.recorded("check", func() int {
		// The packages are answered for above; the tools need not ask.
		e.opts["yes"] = []string{""}
		install, clean, rv := src.installArgs(e, pkgvers)
		defer clean()
		if rv != exitOK {
			return rv
		}
		// As for going back: XBPS does not install over a package
		// on hold or locked to its repository. The marks come off
		// for the run and are put back whatever comes of it.
		held, locked := marked(cur, pkgvers)
		putBack, _, rv := liftMarks(e, h.Rootdir, held, locked)
		if rv != 0 {
			return rv
		}
		irv := runTransaction(e, "xbps-install", install)
		e.beforeMarks(irv)
		hrv, lrv := putBack()
		switch {
		case irv != 0:
			return irv
		case hrv != 0 || lrv != 0:
			e.errorf("the packages are installed again; putting their marks back failed")
			return exitFailure
		}
		// Whether that put them right, and what else the check had
		// to say: the status is that of the whole check, again.
		if _, rv = check(names); rv == exitOK {
			rv = status
		}
		// A version that came from the repositories is the build
		// they have; where that is another than the one that was
		// installed, the files are whole and are not those.
		now, _, err := e.snapshot()
		if err != nil {
			e.errorf("%v", err)
			return exitFailure
		}
		if other := otherBuilds(now, pkgvers, builds); len(other) > 0 {
			e.errorf("installed again, but the repositories had another build of these than the one that was installed:\n  %s\n"+
				"The history has the change (\"slxbps history\").", strings.Join(other, "\n  "))
			if rv == 0 {
				rv = exitFailure
			}
		}
		return rv
	})
}

// jsonCached is a package file of the cache, and whether it is what a
// repository gave: "verified" when it has a signature made with the
// accepted key of a configured repository, which stands for every
// byte of it; "matches" when it has none that stands and is, by its
// SHA-256, the file an index names; "failed" when it has a signature
// and that does not stand, whatever an index says: XBPS would refuse
// it; "unknown" when it has no signature and no index names that
// version, so there is nothing to hold it against; "unreadable".
type jsonCached struct {
	File       string `json:"file"`
	Pkgver     string `json:"pkgver"`
	State      string `json:"state"`
	Repository string `json:"repository"` // whose key or index vouched for it
	Size       int64  `json:"size"`
}

// checkCache holds every package file of the cache against the
// signatures beside them and the indexes of the repositories.
func checkCache(e *env) int {
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	entries, err := os.ReadDir(h.Cachedir)
	if err != nil && !os.IsNotExist(err) {
		e.errorf("check: %v", err)
		return exitFailure
	}
	var repos []*xbps.Repo
	h.RpoolForeach(func(r *xbps.Repo, _ *bool) int {
		repos = append(repos, r)
		return 0
	})
	list := []jsonCached{}
	count := map[string]int{}
	var failed int
	for _, en := range entries {
		path := filepath.Join(h.Cachedir, en.Name())
		pkgver, ok := xbps.BinpkgPkgver(path)
		fi, err := os.Lstat(path)
		if !ok || err != nil || !fi.Mode().IsRegular() {
			continue
		}
		c := jsonCached{File: path, Pkgver: pkgver, State: "unknown", Size: fi.Size()}
		digest, err := packageDigest(path)
		if err != nil {
			e.errorf("check: %v", err)
			c.State = "unreadable"
		} else {
			_, serr := os.Stat(path + ".sig2")
			if serr == nil {
				c.State = "failed"
			}
			name, _ := xbps.PkgName(pkgver)
			for _, r := range repos {
				if serr == nil && r.IsSigned && r.VerifySignature(path+".sig2", &digest) {
					c.State, c.Repository = "verified", redactURL(r.URI)
					break
				}
				// A file with a signature is held against that alone:
				// what an index says of its bytes does not make up
				// for a signature XBPS would refuse it by.
				if d, _ := r.Idx.Get(name).(*plist.Dict); serr != nil && d != nil && c.Repository == "" &&
					d.Str("pkgver") == pkgver && strings.EqualFold(d.Str("filename-sha256"), hex.EncodeToString(digest[:])) {
					c.State, c.Repository = "matches", redactURL(r.URI)
				}
			}
		}
		count[c.State]++
		if c.State == "failed" || c.State == "unreadable" {
			failed++
		}
		list = append(list, c)
	}
	rv := exitOK
	if failed > 0 {
		rv = exitFailure
	}
	if e.opts.has("json") {
		if jrv := e.jsonOut(list); jrv != exitOK {
			return jrv
		}
		return rv
	}
	var rows [][]string
	for _, c := range list {
		if c.State != "verified" && c.State != "matches" || e.opts.has("verbose") {
			by := c.Repository
			if by == "" {
				by = "-"
			}
			rows = append(rows, []string{filepath.Base(c.File), c.State, by})
		}
	}
	if len(rows) > 0 {
		e.table([]string{"FILE", "STATE", "VOUCHED FOR BY"}, rows)
		e.printf("\n")
	}
	e.printf("%s in %s: %d verified by signature, %d as an index names them, %d that nothing vouches for, %d failed\n",
		plural(len(list), "package file"), h.Cachedir, count["verified"], count["matches"], count["unknown"], failed)
	if count["failed"] > 0 {
		e.printf("A file that failed has a signature that no accepted key of a configured repository made of it: the file or the signature is damaged or was changed, or they are of a repository no longer in use. XBPS does not install from such a file.\n")
	}
	return rv
}

// fileDigest is the SHA-256 of a file.
func fileDigest(path string) (digest [sha256.Size]byte, err error) {
	f, err := os.Open(path)
	if err != nil {
		return digest, err
	}
	defer f.Close()
	s := sha256.New()
	if _, err := io.Copy(s, f); err != nil {
		return digest, err
	}
	s.Sum(digest[:0])
	return digest, nil
}
