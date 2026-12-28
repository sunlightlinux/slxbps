// xbps-fbulk builds the packages of a void-packages tree with xbps-src,
// several at a time, each one after the packages it depends on. Port of
// bin/xbps-fbulk, itself derived from DragonFly's "fastbulk".
//
// It runs './xbps-src show-build-deps' for every package of srcpkgs and
// builds the dependency tree on the fly. A package without unbuilt
// dependencies is built at once; as builds complete, the packages that
// waited for them are added to the build order. Only one attempt is
// made to build any given package, no matter how many depend on it.
package main

import (
	"bufio"
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/internal/ccrash"
	"github.com/sunlightlinux/slxbps/internal/cpath"
	"github.com/sunlightlinux/slxbps/internal/cstdio"
	"github.com/sunlightlinux/slxbps/internal/getopt"
	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

const pathMax = 4096 // PATH_MAX

type status int

const (
	xwaiting status = iota // waiting for its dependencies
	xdepfail               // a dependency failed
	xbuild                 // in the build list
	xrun                   // being built
	xdone
)

// depn is struct depn.
type depn struct {
	dnext *depn
	item  *item
}

// item is struct item.
type item struct {
	status status
	bnext  *item  // BuildList/RunList next
	dbase  *depn  // packages depending on us
	pkgn   string // package name
	dcount int    // build completion for our dependencies
	xcode  int    // exit code from build
	pid    int    // running build
}

var (
	hashtab    = map[string]*item{}
	buildList  *item
	buildListP = &buildList
	runList    *item

	nParallel = 1
	verbose   bool
	nRunning  int
	nBuilt    uint32
	nFinished uint32
	nChecked  uint32
	nTotal    uint32
	logDir    string
)

func lookupItem(pkgn string) *item { return hashtab[pkgn] }

func addItem(pkgn string) *item {
	it := &item{status: xwaiting, pkgn: pkgn}
	hashtab[pkgn] = it
	return it
}

func usage(progname string, fail bool) {
	fmt.Fprintf(os.Stderr, "Usage: %s [OPTIONS] /path/to/void-packages [pkg pkg+N]\n\n"+
		"OPTIONS\n"+
		" -j, --jobs <N>       Number of parallel builds\n"+
		" -l, --logdir <path>  Path to store logs\n"+
		" -s, --system         System rebuild mode\n"+
		" -V, --verbose        Enable verbose mode\n"+
		" -v, --version        Show XBPS version\n"+
		" -h, --help           Show usage\n", progname)
	if fail {
		cstdio.Exit(1)
	}
	cstdio.Exit(0)
}

// addBuild adds the item to the build request list. It is called after
// all build dependencies have been satisfied for the item; runBuilds()
// picks items off the list to keep the parallel build pipeline full.
func addBuild(it *item) {
	*buildListP = it
	buildListP = &it.bnext
	it.status = xbuild
}

// appendLine is fopen(path, "a"), fprintf("%s\n"), fclose().
func appendLine(path, line string) {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o666)
	if err != nil {
		return
	}
	f.WriteString(line + "\n")
	f.Close()
}

// processCompletion processes the build completion for an item: its
// log goes where the exit status says, and the items that waited for it
// are built or, if it failed, fail with it.
func processCompletion(it *item) {
	// If XRUN we have to move the logfile to the correct directory.
	// (If XDEPFAIL the logfile is already in the correct directory).
	if it.status == xrun {
		logdir := "bad"
		switch it.xcode {
		case 0:
			logdir = "good"
		case 2:
			logdir = "skipped"
		}
		os.Rename(logDir+"/run/"+it.pkgn+".txt", logDir+"/"+logdir+"/"+it.pkgn+".txt")
	}

	// Process reverse dependencies for the item. It is done before them,
	// and not behind as upstream has it: in a loop of dependencies a
	// failure comes back to it. Upstream then fails an assertion
	// (doc/divergences.md).
	it.status = xdone
	for d := it.dbase; d != nil; d = d.dnext {
		xitem := d.item
		xitem.dcount--

		if xitem.status == xwaiting || xitem.status == xdepfail {
			// If our build went well add items dependent on us to
			// the build, otherwise fail the items dependent on us.
			if it.xcode == 0 {
				if xitem.dcount == 0 {
					if xitem.status == xwaiting {
						addBuild(xitem)
					} else {
						processCompletion(xitem)
					}
				}
			} else {
				xitem.xcode = it.xcode
				xitem.status = xdepfail
				appendLine(logDir+"/deps/"+xitem.pkgn+".txt", it.pkgn)
				processCompletion(xitem)
			}
		}
	}
	nFinished++

	cstdio.Printf("[%d/%d] Finished %s (PID: %d RET: %d)\n",
		nFinished, nTotal, it.pkgn, uint32(it.pid), it.xcode)
}

// waitRunning waits for a running build to finish and processes its
// completion. It returns the build, or nil if no builds are pending or
// if the child that ended is not a build: waitpid(0) also sees the
// shells that list dependencies.
func waitRunning(flags int) *item {
	if runList == nil {
		return nil
	}
	var ws syscall.WaitStatus
	pid, err := syscall.Wait4(0, &ws, flags, nil)
	for err != nil && flags == 0 {
		pid, err = syscall.Wait4(0, &ws, flags, nil)
	}
	if err != nil || pid <= 0 {
		return nil
	}
	// WEXITSTATUS(), whatever ended the build: one killed by a signal
	// has status 0 and counts as built.
	xcode := int(ws) >> 8 & 0xff
	itemp := &runList
	for *itemp != nil && (*itemp).pid != pid {
		itemp = &(*itemp).bnext
	}
	it := *itemp
	if it != nil {
		*itemp = it.bnext
		it.bnext = nil
		it.xcode = xcode
		nRunning--
		processCompletion(it)
	}
	return it
}

// startBuild is the fork() of runBuilds() and what its child does: in
// the tree, with the log as standard output and error and /dev/null as
// input, run "./xbps-src -E -N -t pkg <pkgn>". A child that cannot do
// that exits with status 99 upstream; here a child is made that does
// nothing else. It returns -1 if no child could be made at all.
func startBuild(bpath, logpath, pkgn string) int {
	files := []uintptr{0, 1, 2}
	if null, err := os.OpenFile("/dev/null", os.O_RDWR, 0); err == nil {
		defer null.Close()
		files[0] = null.Fd()
	}
	if log, err := os.OpenFile(logpath, os.O_RDWR|os.O_CREATE|os.O_TRUNC, 0o666); err == nil {
		defer log.Close()
		files[1], files[2] = log.Fd(), log.Fd()
	}
	attr := &syscall.ProcAttr{Dir: bpath, Env: os.Environ(), Files: files}
	pid, err := syscall.ForkExec("./xbps-src", []string{"./xbps-src", "-E", "-N", "-t", "pkg", pkgn}, attr)
	if err != nil {
		attr.Dir = ""
		pid, err = syscall.ForkExec("/bin/sh", []string{"sh", "-c", "exit 99"}, attr)
	}
	if err != nil {
		return -1
	}
	return pid
}

// runBuilds starts new builds from the build list and handles build
// completions, which can add new items to the build list. It maintains
// up to nParallel builds.
func runBuilds(bpath string) {
	for nRunning < nParallel && buildList != nil {
		it := buildList
		if buildList = it.bnext; buildList == nil {
			buildListP = &buildList
		}
		it.status = xrun
		// When [re]running a build remove any bad log from prior
		// attempts.
		os.Remove(logDir + "/bad/" + it.pkgn + ".txt")
		os.Remove(logDir + "/deps/" + it.pkgn + ".txt")
		os.Remove(logDir + "/skipped/" + it.pkgn + ".txt")
		logpath := logDir + "/run/" + it.pkgn + ".txt"

		it.pid = startBuild(bpath, logpath, it.pkgn)
		if it.pid < 0 {
			// fork() failed, log the problem and do completion
			// processing. (Upstream opens the log for it and
			// writes the message to stderr.)
			it.xcode = -98
			if f, err := os.OpenFile(logpath, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o666); err == nil {
				f.Close()
			}
			xbps.Errorf("xbps-fbulk: unable to fork/exec xbps-src\n")
			processCompletion(it)
		} else {
			// The child is running: add the item to the RunList.
			it.bnext = runList
			runList = it
			nRunning++
			nBuilt++
			cstdio.Printf("[%d/%d] Building %s (PID: %d)\n", nBuilt, nTotal, it.pkgn, it.pid)
		}
	}
	// Process any completed builds (non-blocking).
	for waitRunning(syscall.WNOHANG) != nil {
	}
}

// addDepn adds a reverse dependency: item waits for xitem. The caller
// checks dcount after it is through adding dependencies.
func addDepn(it, xitem *item) {
	xitem.dbase = &depn{item: it, dnext: xitem.dbase}
	if xitem.status == xdone {
		if xitem.xcode != 0 {
			// If the dependency has failed, the item failed too.
			it.xcode = xitem.xcode
			it.status = xdepfail
			appendLine(logDir+"/deps/"+it.pkgn+".txt", xitem.pkgn)
			nBuilt++
		}
	} else {
		it.dcount++
	}
}

// fgets is fgets() into a buffer of size bytes, as a C string: a line
// with its newline, cut after size-1 bytes and at a NUL byte.
func fgets(r *bufio.Reader, size int) ([]byte, bool) {
	var buf []byte
	for len(buf) < size-1 {
		c, err := r.ReadByte()
		if err != nil {
			break
		}
		buf = append(buf, c)
		if c == '\n' {
			break
		}
	}
	if len(buf) == 0 {
		return nil, false
	}
	if i := bytes.IndexByte(buf, 0); i >= 0 {
		buf = buf[:i]
	}
	return buf, true
}

// snprintf cuts s as snprintf() into a buffer does when told size.
func snprintf(s string, size int) string {
	if len(s) > size-1 {
		return s[:size-1]
	}
	return s
}

// orderedDepends runs 'xbps-src show-build-deps' for a package, and for
// every dependency not seen before, recursively. What the command
// prints is read line by line: one that names a directory of srcpkgs
// with a template is a dependency, anything else is ignored (virtual
// packages, -32bit packages, messages).
func orderedDepends(bpath, pkgn string) *item {
	it := addItem(pkgn)
	// Retrieve and process dependencies recursively. Note that
	// addDepn() can modify item's status.
	nChecked++
	cstdio.Printf("[%d] Checking %s\n", nChecked, it.pkgn)

	cmd := snprintf(bpath+"/xbps-src show-build-deps "+pkgn+" 2>&1", pathMax-1)
	c := exec.Command("/bin/sh", "-c", "--", cmd)
	c.Args[0] = "sh"
	c.Stdin = os.Stdin
	c.Stderr = os.Stderr
	if out, err := c.StdoutPipe(); err == nil && c.Start() == nil {
		r := bufio.NewReader(out)
		for {
			line, ok := fgets(r, 1024)
			if !ok {
				break
			}
			// ignore xbps-src messages
			if bytes.HasPrefix(line, []byte("=>")) {
				continue
			}
			buf := strings.TrimSuffix(string(line), "\n")

			var st syscall.Stat_t
			dpath := snprintf(bpath+"/srcpkgs/"+buf+"/template", pathMax-1)
			if syscall.Stat(dpath, &st) != nil {
				// Ignore unexistent dependencies: if the package
				// has invalid ones, xbps-src catches them at build
				// time.
				continue
			}
			if verbose {
				cstdio.Printf("%s: depends on %s\n", pkgn, buf)
			}
			xitem := lookupItem(buf)
			if xitem == nil {
				xitem = orderedDepends(bpath, buf)
			}
			addDepn(it, xitem)
		}
		out.Close()
		c.Wait()
	}
	nTotal++
	// If the item has no dependencies left either add it to the build
	// list or do completion processing (i.e. if some of the
	// dependencies failed).
	if it.dcount == 0 {
		switch it.status {
		case xwaiting:
			addBuild(it)
		case xdepfail:
			processCompletion(it)
		}
	} else if verbose {
		cstdio.Printf("Deferred package: %s\n", it.pkgn)
	}
	runBuilds(bpath)
	return it
}

// strtol is (int)strtol(s, NULL, 0).
func strtol(s string) int {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] >= '\t' && s[i] <= '\r') {
		i++
	}
	neg := false
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	base := uint64(10)
	if i+1 < len(s) && s[i] == '0' && s[i+1]|0x20 == 'x' && i+2 < len(s) && digit(s[i+2]) < 16 {
		base = 16
		i += 2
	} else if i < len(s) && s[i] == '0' {
		base = 8
	}
	// The magnitude, capped where a long overflows.
	const limit = uint64(1) << 63
	var n uint64
	for ; i < len(s) && uint64(digit(s[i])) < base; i++ {
		if d := uint64(digit(s[i])); n > (limit-d)/base {
			n = limit
		} else {
			n = n*base + d
		}
	}
	v := int64(n) // LONG_MIN when n is the limit
	switch {
	case neg:
		v = -v
	case n == limit:
		v = 1<<63 - 1
	}
	return int(int32(v))
}

func digit(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c|0x20 >= 'a' && c|0x20 <= 'z':
		return int(c|0x20-'a') + 10
	}
	return 99
}

// nprocs is sysconf(_SC_NPROCESSORS_ONLN): the processors that are
// online, which glibc reads from sysfs, not those this process may run
// on.
func nprocs() int {
	b, err := os.ReadFile("/sys/devices/system/cpu/online")
	if err != nil {
		return runtime.NumCPU()
	}
	n := 0
	for _, r := range strings.Split(strings.TrimSpace(string(b)), ",") {
		lo, hi, isRange := strings.Cut(r, "-")
		a := strtol(lo)
		z := a
		if isRange {
			z = strtol(hi)
		}
		if z >= a {
			n += z - a + 1
		}
	}
	if n < 1 {
		return runtime.NumCPU()
	}
	return n
}

// strerror is strerror() of what the package database walk returns: an
// errno, or a negated one.
func strerror(rv int) string {
	if rv < 0 {
		return fmt.Sprintf("Unknown error %d", rv)
	}
	return xbps.Strerror(syscall.Errno(rv))
}

func main() {
	ccrash.LikeC()
	progname := os.Args[0]
	p := getopt.New(os.Args, "hj:l:svV", []getopt.Option{
		{Name: "system", Val: 's'},
		{Name: "jobs", HasArg: true, Val: 'j'},
		{Name: "logdir", HasArg: true, Val: 'l'},
		{Name: "verbose", Val: 'v'},
		{Name: "version", Val: 'V'},
		{Name: "help", Val: 'h'},
	})
	rebuildSystem := false
	hasLogDir := false
	for {
		c, arg := p.Next()
		if c == -1 {
			break
		}
		switch c {
		case 'h':
			usage(progname, false)
		case 's':
			rebuildSystem = true
		case 'j':
			nParallel = strtol(arg)
		case 'v':
			// The usage has -V for this and -v for the version;
			// the code has them the other way round.
			verbose = true
		case 'l':
			logDir, hasLogDir = arg, true
		case 'V':
			cstdio.Printf("%s\n", xbps.Relver())
			cstdio.Exit(0)
		default:
			usage(progname, true)
		}
	}
	args := p.Args()
	if len(args) < 1 {
		usage(progname, true)
	}

	// Limit nParallel to max cores: upstream's design does not work
	// when it is higher.
	if ncores := nprocs(); nParallel > ncores {
		nParallel = ncores
	}

	// Check masterdir is properly initialized.
	bpath, err := cpath.Realpath(args[0])
	if err != nil {
		xbps.Errorf("failed to initialize masterdir: %s\n", xbps.Strerror(xbps.Errno(err)))
		cstdio.Exit(1)
	}
	rpath := bpath + "/srcpkgs"
	if syscall.Access(bpath+"/masterdir/.xbps_chroot_init", 4 /* R_OK */) != nil {
		xbps.Errorf("%s/masterdir wasn't initialized, run binary-bootstrap first.\n", bpath)
		cstdio.Exit(1)
	}

	// Create Logdirs.
	tmp := logDir
	if !hasLogDir {
		cwd, err := syscall.Getwd()
		if err != nil {
			xbps.Errorf("failed to get current directory: %s\n", xbps.Strerror(xbps.Errno(err)))
			cstdio.Exit(1)
		}
		tmp = fmt.Sprintf("%s/fbulk-log.%d", cwd, os.Getpid())
	}
	if rv := xbps.Mkpath(tmp, 0o755); rv != 0 {
		xbps.Errorf("failed to create %s logdir: %s\n", tmp, xbps.Strerror(rv))
		cstdio.Exit(1)
	}
	logDir, _ = cpath.Realpath(tmp)
	for _, d := range []string{"good", "bad", "run", "deps", "skipped"} {
		tmp = logDir + "/" + d
		if rv := xbps.Mkpath(tmp, 0o755); rv != 0 {
			xbps.Errorf("failed to create %s logdir: %s\n", tmp, xbps.Strerror(rv))
			cstdio.Exit(1)
		}
	}

	if rebuildSystem {
		// Only rebuild packages that were installed manually. They
		// are taken in the order of the package database; upstream
		// collects them with several threads, in no order.
		var h xbps.Handle
		if rv := h.Init(); rv != 0 {
			xbps.Errorf("failed to initialize libxbps: %s", xbps.Strerror(rv))
			cstdio.Exit(1)
		}
		var names []string
		rv := h.PkgdbForeach(func(pkgd *plist.Dict, _ string, _ *bool) int {
			if auto, _ := pkgd.GetBool("automatic-install"); auto {
				return 0
			}
			pkgname, ok := pkgd.GetString("pkgname")
			if !ok {
				return int(syscall.EINVAL)
			}
			names = append(names, pkgname)
			return 0
		})
		if rv != 0 {
			xbps.Errorf("xbps_pkgdb_foreach_cb_multi: %s", strerror(rv))
			cstdio.Exit(1)
		}
		for _, pkgname := range names {
			if lookupItem(pkgname) == nil {
				orderedDepends(bpath, pkgname)
			}
		}
		h.End()
	} else {
		// Generate dependency tree.
		if err := os.Chdir(rpath); err != nil {
			xbps.Errorf("failed to chdir to %s: %s\n", rpath, xbps.Strerror(xbps.Errno(err)))
			cstdio.Exit(1)
		}
		var names []string
		if dir, err := os.Open(rpath); err == nil {
			names, _ = dir.Readdirnames(-1)
			dir.Close()
		}
		for _, name := range names {
			if name[0] == '.' {
				continue
			}
			var st syscall.Stat_t
			if syscall.Lstat(name, &st) != nil || st.Mode&syscall.S_IFMT != syscall.S_IFDIR {
				continue
			}
			// process all pkgs, or only those given as arguments
			found := len(args) == 1
			for _, a := range args[1:] {
				if a == name {
					found = true
					break
				}
			}
			if !found {
				continue
			}
			xpath := snprintf(name+"/template", pathMax-1)
			if syscall.Stat(xpath, &st) == nil && lookupItem(name) == nil {
				orderedDepends(bpath, name)
			}
		}
	}

	// Wait for all current builds to finish running, keep the pipeline
	// full until both the BuildList and RunList have been exhausted.
	//
	// Upstream's loop is "while (waitRunning(0) != NULL) runBuilds()",
	// which ends too early when the last running builds are collected
	// by the non-blocking wait at the end of runBuilds() and their
	// completion puts new items on the build list: nothing runs, so the
	// blocking wait returns NULL, and what was just made ready is never
	// built. Whether that happens is a matter of microseconds. Here the
	// loop ends when nothing runs and nothing can be started.
	for {
		runBuilds(bpath)
		if runList == nil {
			if buildList == nil || nParallel < 1 {
				break
			}
			continue
		}
		waitRunning(0)
	}
	cstdio.Exit(0)
}
