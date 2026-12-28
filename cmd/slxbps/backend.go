package main

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/sunlightlinux/slxbps/internal/cproc"
	"github.com/sunlightlinux/slxbps/internal/term"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// executable is the path of this command; the tests replace it.
var executable = os.Executable

// toolPath finds an xbps-* tool: in SLXBPS_TOOLS when that is set, else
// beside this command, else in PATH. Beside this command comes before
// PATH so that an installed slxbps runs the tools it was installed
// with.
func toolPath(tool string) (string, error) {
	if dir := os.Getenv("SLXBPS_TOOLS"); dir != "" {
		p := filepath.Join(dir, tool)
		// Root runs what the variable names, and "sudo -E" keeps a
		// user's environment: a tool another user may replace is not
		// run as root. So in a user namespace too (a container), where
		// another user of it is as much another user.
		if asRoot() {
			if err := rootsAlone(p); err != nil {
				return "", notRoots{fmt.Errorf("SLXBPS_TOOLS: %v: not run as root", err)}
			}
		}
		return p, nil
	}
	if exe, err := executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
		p := filepath.Join(filepath.Dir(exe), tool)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			// In a directory all may write (/tmp), another user can
			// put a tool beside a slxbps that is root's. Where slxbps
			// itself is another user's to change, root runs what that
			// user has already.
			if asRoot() && rootsAlone(exe) == nil {
				if err := rootsAlone(p); err != nil {
					return "", notRoots{fmt.Errorf("%v: not run as root", err)}
				}
			}
			return p, nil
		}
	}
	return lookPath(tool)
}

// notRoots is why root does not run a program that was found: another
// user may change it.
type notRoots struct{ error }

// toolFault says why a tool is not run: it was not found, or it was and
// is refused, which is another thing to put right.
func toolFault(tool string, err error) string {
	if errors.As(err, &notRoots{}) {
		return fmt.Sprintf("%s was found and is refused: %v. SLXBPS_TOOLS=/usr/bin, or the directory of root's the tools are in, says which to run", tool, err)
	}
	return fmt.Sprintf("cannot find %s: %v", tool, err)
}

// lookPath finds a program in PATH, and as root only one that root
// alone may change: "su" and "sudo -E" keep a user's PATH. For the
// tools, and for whatever else slxbps runs by its name.
func lookPath(name string) (string, error) {
	p, err := exec.LookPath(name)
	if err == nil && asRoot() {
		if err := rootsAlone(p); err != nil {
			return "", notRoots{fmt.Errorf("PATH: %v: not run as root", err)}
		}
	}
	return p, err
}

// rootsAlone says whether path, and every directory on the way to it,
// may be changed by root alone: owned by root, and writable by nobody
// else but in a directory with the sticky bit (/tmp), where others
// cannot replace what root has. A symbolic link on the way is
// followed, and where it leads is asked the same, from /: a link of
// root's to a directory another user may write is no better than that
// directory.
func rootsAlone(path string) error {
	_, err := rootsPath(path)
	return err
}

// rootsPath is where path leads, its links followed, when root alone may
// change the way there, as rootsAlone has it.
func rootsPath(path string) (string, error) {
	// Not filepath.Abs, which cleans: see rootsWay.
	if !filepath.IsAbs(path) {
		wd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		path = wd + "/" + path
	}
	return rootsWay(path, 0)
}

// rootsWay is rootsAlone of the absolute path abs, and returns where it
// leads, its links followed; depth counts the links, as the kernel
// does, to stop a loop. The path is walked as the kernel walks it, not
// cleaned first: ".." after a link is the directory above where the
// link leads, not the one the link is in.
func rootsWay(abs string, depth int) (string, error) {
	if depth > 40 {
		return "", &os.PathError{Op: "stat", Path: abs, Err: syscall.ELOOP}
	}
	fi, err := os.Stat("/")
	if err != nil {
		return "", err
	}
	if !rootsOnly(fi) {
		return "", fmt.Errorf("/ may be changed by another user than root")
	}
	cur := "/"
	for _, part := range strings.Split(abs, "/") {
		if part == "" || part == "." {
			continue
		}
		if part == ".." {
			// Of what is left of the way with its links followed.
			cur = filepath.Dir(cur)
			continue
		}
		next := filepath.Join(cur, part)
		fi, err := os.Lstat(next)
		if err != nil {
			return "", err
		}
		if !rootsOnly(fi) {
			return "", fmt.Errorf("%s may be changed by another user than root", next)
		}
		if fi.Mode()&os.ModeSymlink == 0 {
			cur = next
			continue
		}
		target, err := os.Readlink(next)
		if err != nil {
			return "", err
		}
		if !filepath.IsAbs(target) {
			target = cur + "/" + target
		}
		if cur, err = rootsWay(target, depth+1); err != nil {
			return "", err
		}
	}
	return cur, nil
}

// inUserNamespace says whether slxbps runs in a user namespace other
// than the system's: whose map of user ids is not the whole range
// mapped to itself. The tests replace it.
var inUserNamespace = func() bool {
	b, err := os.ReadFile("/proc/self/uid_map")
	if err != nil {
		return false
	}
	f := strings.Fields(string(b))
	return !(len(f) == 3 && f[0] == "0" && f[1] == "0" && f[2] == "4294967295")
}

// overflowUID is the owner a user namespace shows of a file whose owner
// it does not map: the system's root among them. The tests replace it.
var overflowUID = func() uint32 {
	b, err := os.ReadFile("/proc/sys/kernel/overflowuid")
	if err != nil {
		return 65534
	}
	n, err := strconv.ParseUint(strings.TrimSpace(string(b)), 10, 32)
	if err != nil {
		return 65534
	}
	return uint32(n)
}

// rootUID is root's; the tests make it theirs.
var rootUID uint32 = 0

// rootsOnly says whether a file, or what is in a directory, may be
// changed by root alone: it is root's, and nobody else may write it,
// but in a directory with the sticky bit (/tmp), where others cannot
// replace what root has. A symbolic link is root's if root owns it.
// In a user namespace, a file of an owner the namespace does not map
// is taken as root's: the system's root is such an owner, and the
// users of the namespace cannot change what is not theirs.
func rootsOnly(fi os.FileInfo) bool {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return false
	}
	if st.Uid != 0 && st.Uid != rootUID && !(inUserNamespace() && st.Uid == overflowUID()) {
		return false
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return true
	}
	sticky := fi.IsDir() && fi.Mode()&os.ModeSticky != 0
	return fi.Mode().Perm()&0o022 == 0 || sticky
}

// both, as the output of a tool, takes its standard error too: for a
// run made to find something out, whose complaints are not for the
// user.
type both struct{ bytes.Buffer }

// errOnly, as the output of a tool, takes its standard error and
// leaves its standard output where it goes: for a run whose
// complaints are read and then shown.
type errOnly struct{ bytes.Buffer }

// teeErr, as the output of a tool, passes its standard error on as it
// comes and keeps a copy: for a run whose complaints the user sees, and
// slxbps reads after to say more of them. Standard output goes where it
// goes; when that is where standard error goes too (a terminal, 2>&1),
// the copy has both, because they are passed on as one.
type teeErr struct{ bytes.Buffer }

// apart, as the output of a tool, takes its standard output and its
// standard error each by itself: for a run beside which this command
// goes on, and whose complaints are shown when their turn comes.
type apart struct {
	io.Writer
	err io.Writer
}

// live, as the output of a tool, has it write as to a terminal, for a
// run that takes its time: C, and the tools of slxbps as it does,
// writes to a pipe only when it has some kilobytes, and what was found
// would be shown long after.
type live struct{ io.Writer }

// toolsRunning counts the tools that run: a signal is theirs then.
var toolsRunning atomic.Int32

// toolOver is called when a tool has ended, or could not be started, and
// what it wrote is still to be passed on; the tests replace it.
var toolOver = func() {}

// passOnTime is how long what a tool wrote is still passed on when a
// signal has come after its end; the tests replace it.
var passOnTime = time.Second

// How the signals of notifyStop are taken and given up; the tests replace
// these.
var notifySignals, stopSignals = signal.Notify, signal.Stop

// filter makes of a place where the user sees the output of a tool one
// that shows it otherwise. flush is called when the output has ended.
type filter func(w io.Writer) (filtered io.Writer, flush func())

// runTool runs a tool with the terminal this command has, and returns
// its exit status: 128 plus the signal for one that a signal ended, as
// a shell reports it.
func runTool(tool string, args []string, out io.Writer) int {
	return runFiltered(tool, args, out, nil)
}

// runFiltered is runTool, with what the tool writes to the standard
// output and standard error of this command, now or later (apart), passed
// through f, when there is one. What this command reads itself is as the
// tool wrote it; of a teeErr, with a filter, that is both outputs where
// they are one terminal.
func runFiltered(tool string, args []string, out io.Writer, f filter) int {
	var stderr io.Writer = os.Stderr
	through := &passage{}
	if b, ok := out.(*apart); ok {
		out, stderr = b.Writer, b.err
		if f != nil {
			// What is held back is shown as well, later.
			var flush func()
			stderr, flush = f(stderr)
			through.flush = append(through.flush, flush)
		}
	}
	path, err := toolPath(tool)
	if err != nil {
		fmt.Fprintf(stderr, "slxbps: %s\n", toolFault(tool, err))
		return 127
	}
	cmd := exec.Command(path, args...)
	cmd.Args[0] = tool
	if cmd.Env, err = limited(tool, args, toolEnv(tool, args, os.Environ())); err != nil {
		fmt.Fprintf(stderr, "slxbps: %v\n", err)
		return exitFailure
	}
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	if out != nil {
		cmd.Stdout = out
	}
	cmd.Stderr = stderr
	if b, ok := out.(*both); ok {
		cmd.Stderr = b
	}
	if b, ok := out.(*errOnly); ok {
		cmd.Stdout, cmd.Stderr = os.Stdout, b
	}
	if err = connect(cmd, through, out, f); err == nil {
		err = through.ready()
	}
	if err != nil {
		through.finish()
		fmt.Fprintf(stderr, "slxbps: cannot run %s: %v\n", path, err)
		return 126
	}
	// A signal meant for the operation is the tool's to act on: it is in
	// the middle of a transaction and knows how to stop. This process
	// goes on, to wait for it, record what it did and clean up. Ctrl-C
	// on a terminal reaches the tool by itself; one sent to this
	// process alone is passed on.
	//
	// The signals are taken before the tool counts as running, and until
	// it does no more: in between, guarded has them too, and none is
	// left to nobody. One that comes when the tool is over is this
	// command's: it ends by it when what the tool wrote is passed on.
	sigs := make(chan os.Signal, 4)
	if s := startTool(sigs, tool, args); s != nil {
		through.finish()
		return 128 + int(s.(syscall.Signal))
	}
	// Ctrl-C ends the tool, and comes here too, as a hangup does, and
	// that more than once. It is then no more than the end of the tool,
	// which is still to be written down.
	var late, tools os.Signal
	toolsToo := 0
	take := func(s os.Signal) {
		if s == tools {
			toolsToo++
		} else {
			late = s
		}
	}
	defer func() {
		toolEnded(tools)
		toolsRunning.Add(-1)
		leaveStop(sigs)
		for len(sigs) > 0 {
			take(<-sigs)
		}
		if late != nil && toolsRunning.Load() == 0 {
			stopBy(late)
		}
	}()
	if f != nil {
		// What is passed on may have nowhere to go (| head): that is to
		// be an error here, not the end of this command.
		broken := make(chan os.Signal, 1)
		signal.Notify(broken, syscall.SIGPIPE)
		defer signal.Stop(broken)
	}
	// For every tool but xbps-query, which may as well end: also for one
	// that changes nothing this time (a dry run, a check), as that is not
	// told apart here. There is one for each output that is passed on:
	// without a filter that is only the standard error of a transaction.
	verbose := slices.ContainsFunc(args, func(a string) bool { return a == "-v" || a == "-d" })
	if tool != "xbps-query" {
		if err := through.keep(); err != nil && verbose {
			fmt.Fprintf(stderr, "slxbps: %s would not outlive this command, were it killed: %v\n", tool, err)
		}
	}
	winch := make(chan os.Signal, 1)
	if through.tty != nil {
		signal.Notify(winch, syscall.SIGWINCH)
		defer signal.Stop(winch)
	}
	limit, pidfd := relayFor(tool, args), -1
	if limit != nil {
		if limit.why != nil && verbose {
			fmt.Fprintf(stderr, "slxbps: the downloads of %s would stop with this command, were it killed: %v\n", tool, limit.why)
		}
		cmd.SysProcAttr = &syscall.SysProcAttr{PidFD: &pidfd}
	}
	err = cmd.Start()
	if pidfd >= 0 {
		limit.serves(pidfd)
		unix.Close(pidfd)
	}
	if mayAsk(tool, args) {
		through.unseen = func() { cmd.Process.Signal(syscall.SIGTERM) }
	}
	through.start()
	started := err == nil
	over, giveUp := make(chan struct{}), make(chan struct{})
	done, ended := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		over, winch := over, winch
		var enough <-chan time.Time
		isOver := func() {
			over, winch = nil, nil
			if started {
				tools = signalOf(cmd.ProcessState)
			}
		}
		for {
			select {
			case s := <-sigs:
				// From a terminal the whole foreground group has it
				// already, and the tool gets it twice: the tools
				// have no handlers, the first one ends them.
				if over != nil {
					if started && cmd.Process.Signal(s) == nil {
						break
					}
					<-over
					isOver()
				}
				if take(s); (late != nil || toolsToo > 1) && enough == nil {
					enough = time.After(passOnTime)
				}
			case <-over:
				isOver()
			case <-enough:
				// To pass on what the tool wrote takes as long as its
				// reader does, or a daemon that is waited for.
				// Somebody who asks again does not want that.
				late = cmp.Or(late, tools)
				close(giveUp)
			case s := <-winch:
				// The kernel told the tool when our terminal
				// changed, which was before its own did.
				term.CopySize(through.tty, through.like)
				if started {
					cmd.Process.Signal(s)
				}
			case <-done:
				return
			}
		}
	}()
	if started {
		err = cmd.Wait()
	}
	over <- struct{}{}
	toolOver()
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		through.finish()
	}()
	select {
	case <-finished:
	case <-giveUp:
		through.abandon()
	}
	close(done)
	<-ended
	var ee *exec.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &ee):
		if s := signalOf(ee.ProcessState); s != nil {
			return 128 + int(s.(syscall.Signal))
		}
		return ee.ExitCode()
	default:
		fmt.Fprintf(stderr, "slxbps: cannot run %s: %v\n", path, err)
		return 126
	}
}

// signalOf is the signal that ended a process, or nil.
func signalOf(p *os.ProcessState) os.Signal {
	if ws, ok := p.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return ws.Signal()
	}
	return nil
}

// connect gives cmd the outputs that out and f ask for beyond what it
// has: those that are passed on, through r. Without a filter standard
// output stays what this command has, whatever becomes of this command:
// a transaction does not depend on it for that.
func connect(cmd *exec.Cmd, r *passage, out io.Writer, f filter) error {
	var copied io.Writer // of the standard error, and what is one with it
	if b, ok := out.(*teeErr); ok {
		cmd.Stdout, copied = os.Stdout, b
	}
	// What the user sees of it: through the filter.
	shown := func(w *os.File, copied io.Writer) hop {
		h := hop{to: w, copy: copied, place: w}
		if f != nil {
			var flush func()
			h.to, flush = f(w)
			h.filtered = true
			r.flush = append(r.flush, flush)
		}
		return h
	}
	if l, ok := out.(live); ok {
		// Without a terminal (no /dev/pts in a chroot) it is a pipe.
		end, err := r.add(hop{to: l.Writer}, true)
		if err != nil {
			end, err = r.add(hop{to: l.Writer}, false)
		}
		if err != nil {
			return err
		}
		cmd.Stdout = end
	}
	if f == nil {
		if copied == nil || cmd.Stderr != os.Stderr {
			return nil
		}
		end, err := r.add(shown(os.Stderr, copied), false)
		if err != nil {
			return err
		}
		cmd.Stderr = end
		return nil
	}
	stdout, stderr := cmd.Stdout == os.Stdout, cmd.Stderr == os.Stderr
	if stderr && !stdout && cmd.Stdout == os.Stderr {
		// It was given one place for both, and gets one.
		h := shown(os.Stderr, copied)
		end, err := r.add(h, term.IsTTY(os.Stderr))
		if err != nil {
			end, err = r.add(h, false)
		}
		if err != nil {
			return err
		}
		cmd.Stdout, cmd.Stderr = end, end
		return nil
	}
	// To one terminal the tool writes in one stream, as it would there.
	// Elsewhere it holds its standard output back until it has a block of
	// it: in one stream an error would come out in the middle of a line,
	// and not be found by what reads it here. The order of the two in a
	// file is then no more certain than without a filter.
	terminal := term.IsTTY(os.Stdout)
	together := stdout && stderr && terminal && onePlace(os.Stdout, os.Stderr)
	if stdout {
		h := shown(os.Stdout, nil)
		if together {
			h.copy = copied
		}
		end, err := r.add(h, terminal)
		if err != nil {
			end, err = r.add(h, false)
		}
		if err != nil {
			return err
		}
		cmd.Stdout = end
		if together {
			cmd.Stderr = end
			return nil
		}
	}
	if stderr {
		end, err := r.add(shown(os.Stderr, copied), false)
		if err != nil {
			return err
		}
		cmd.Stderr = end
	}
	return nil
}

// notifyStop relays to c the signals that ask a run to stop. A hangup
// or an interrupt that this command was started to ignore (nohup, a
// background job of a script) is left alone: relayed, it would be at
// its default action in the tools, and end them. Only for SIGHUP and
// SIGINT does the Go runtime keep what it was started with; SIGQUIT
// and SIGTERM are never seen as ignored here.
//
// leaveStop ends that.
func notifyStop(c chan<- os.Signal) {
	for _, s := range []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT} {
		if !signal.Ignored(s) {
			notifySignals(c, s)
		}
	}
	stopsTaken.Add(1)
}

// stopsTaken counts who has the signals of notifyStop. One that comes
// at the edge of that ends the command: it is not lost.
var stopsTaken atomic.Int32

func leaveStop(c chan<- os.Signal) {
	stopsTaken.Add(-1)
	stopSignals(c)
}

// quitAsC has SIGQUIT, which is Ctrl-\, end this command as it ends the
// tools, when nobody else takes it: by the signal, without the dump of
// the goroutines that the Go runtime prints.
func quitAsC() {
	c := make(chan os.Signal, 1)
	signal.Notify(c, syscall.SIGQUIT)
	go func() {
		for range c {
			if stopsTaken.Load() == 0 {
				cproc.DieBySignal(syscall.SIGQUIT)
			}
		}
	}()
}

// toolEnv is the environment a tool runs in: this command's, without
// the passphrase of a signing key (XBPS_PASSPHRASE) for every run but
// that of xbps-rindex with a key to sign with. No other tool reads it,
// and the tools hand their environment on to the scripts of the
// packages they install, configure and remove.
func toolEnv(tool string, args, env []string) []string {
	if tool == "xbps-rindex" && slices.Contains(args, "--privkey") {
		return env
	}
	return slices.DeleteFunc(slices.Clone(env), func(v string) bool { return strings.HasPrefix(v, "XBPS_PASSPHRASE=") })
}

// Which of the common options each tool takes.
var toolTakes = map[string]string{
	"xbps-install":     "rCcRdvyniM",
	"xbps-remove":      "rCcdvyn",
	"xbps-query":       "rCcRdviM",
	"xbps-pkgdb":       "rCdv",
	"xbps-reconfigure": "rCdv",
	"xbps-rindex":      "dv",
	// It has -R too, but --repository=URL there empties the list of the
	// installed alternatives rather than adding to it.
	"xbps-alternatives": "rCdv",
	// -c is its graph configuration, -R a mode with no URL.
	"xbps-dgraph": "rCdM",
}

// toolLetter has the letter the tools give an option that this command
// has under its long name alone, its letter being a command's here.
var toolLetter = map[string]byte{"ignore-conf-repos": 'i', "memory-sync": 'M'}

// toolArgs starts the arguments of a tool with the options this
// command was given that the tool takes, followed by more.
func (e *env) toolArgs(tool string, more ...string) []string {
	takes := toolTakes[tool]
	has := func(c byte) bool {
		for i := 0; i < len(takes); i++ {
			if takes[i] == c {
				return true
			}
		}
		return false
	}
	// xbps-query takes a --repository as the request to look in the
	// repositories and not at what is installed: it gets them only
	// where that is what is asked.
	repos := tool != "xbps-query" ||
		slices.ContainsFunc(toolOptions(more), func(m string) bool { return strings.HasPrefix(m, "-R") })
	var args []string
	for _, f := range globalFlags {
		// An option that has no letter here has the tool's.
		if c := toolLetter[f.long]; c != 0 {
			f.short = c
		}
		if f.short == 0 || !has(f.short) || !e.opts.has(f.long) {
			continue
		}
		if f.long == "repository" && !repos {
			continue
		}
		switch {
		case f.arg == "":
			args = append(args, "-"+string(f.short))
		case f.long == "repository":
			for _, v := range e.opts[f.long] {
				args = append(args, "--repository="+v)
			}
		default:
			args = append(args, "-"+string(f.short), e.opts.last(f.long, ""))
		}
	}
	return append(args, more...)
}

// toolOptions are the options among the arguments of a tool: what is
// ahead of the "--" that slxbps puts before the names it was given, one
// of which may look like an option.
func toolOptions(args []string) []string {
	if i := slices.Index(args, "--"); i >= 0 {
		return args[:i]
	}
	return args
}

// withoutSync are the arguments of a run of xbps-install without the
// option to fetch the indexes first: for a dry run, which fetches none.
func withoutSync(args []string) []string {
	options := toolOptions(args)
	rest := slices.DeleteFunc(slices.Clone(options), func(a string) bool { return a == "-S" })
	return append(rest, args[len(options):]...)
}

// fetchIndexes fetches the repository indexes and does nothing else.
// What the tool prints goes to out, as run has it.
func (e *env) fetchIndexes(out io.Writer) int {
	return e.run("xbps-install", e.toolArgs("xbps-install", "-S"), out)
}

// noRepositories says so, when there is none to ask: XBPS then finds
// nothing to do and says nothing, which reads as "all is up to date".
func (e *env) noRepositories() bool {
	h, err := e.handle()
	if err != nil || len(h.Repositories) > 0 {
		return false
	}
	e.errorf("no repository is enabled: see \"slxbps list-repo\"; \"slxbps add-repo NAME URL\" adds one")
	return true
}

// dryRunFetchesNothing says, for a dry run that was to fetch the
// repository indexes first, that it does not: xbps-install leaves -S
// aside in a dry run, and what is shown is what the indexes had when
// they were last fetched.
func (e *env) dryRunFetchesNothing() {
	if e.opts.has("dry-run") {
		e.errorf("a dry run fetches nothing: this is what the repository indexes had when they were last fetched (\"slxbps update-repo\" fetches them)")
	}
}

// handle opens the configuration this command was pointed at, for what
// it reads itself: the package database, the directories.
func (e *env) handle() (*xbps.Handle, error) {
	h := &xbps.Handle{
		Rootdir:  e.opts.last("rootdir", ""),
		Confdir:  e.opts.last("config", ""),
		Cachedir: e.opts.last("cachedir", ""),
	}
	// As the tools are told: what this command reads itself, it
	// reads of the same repositories.
	if e.opts.has("ignore-conf-repos") {
		h.Flags |= xbps.FlagIgnoreConfRepos
	}
	if e.opts.has("memory-sync") {
		h.Flags |= xbps.FlagReposMemsync
	}
	for _, r := range e.opts["repository"] {
		h.RepoStore(r)
	}
	if rv := h.Init(); rv != 0 {
		return nil, fmt.Errorf("cannot read the configuration: %s", xbps.Strerror(rv))
	}
	return h, nil
}
