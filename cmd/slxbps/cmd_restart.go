package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sys/unix"

	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

func init() {
	register(&command{
		name: "needs-restart", alias: "nr", group: "Queries",
		summary: "List the running programs that still use files an update replaced",
		long: "Lists the processes that still have open, mapped, a file that an update\n" +
			"or a removal took away: a library, or the program itself. They run the\n" +
			"old code until they are restarted; a service is restarted with the init\n" +
			"system (\"slinitctl restart NAME\"). The package that has the file now\n" +
			"is named, when one has it, and under slinit the service each process\n" +
			"belongs to (\"slinitctl whoami\").\n" +
			"\n" +
			"It also says when the kernel running has no modules installed any more:\n" +
			"its package was updated or removed, and only a reboot brings the new one.\n" +
			"\n" +
			"As root every process is looked at; as another user only that user's.\n" +
			"It looks at the system that runs it, so not with --rootdir. After an\n" +
			"operation that changed the packages of this system, on a terminal, a\n" +
			"line says how many processes it would list, when there are some.",
		json: true, reads: true,
		run: runNeedsRestart,
	})
}

// staleProc is a process that maps files that are gone.
type staleProc struct {
	PID     int      `json:"pid"`
	Command string   `json:"command"`
	UID     int      `json:"uid"`
	Files   []string `json:"files"`
	// Packages that have the files now, by the same path; a file no
	// package has is not among them.
	Packages []string `json:"packages"`
	// Service is the service of the init system the process belongs
	// to, when the init system says (slinit's "slinitctl whoami").
	Service string `json:"service,omitempty"`
}

// serviceOf names the service a process belongs to, as slinit says:
// "slinitctl whoami PID", a name. One process at a time: for a PID of
// no service it prints only an error, so with several the names could
// not be told apart. "" without slinitctl, or when it does not answer
// in time.
var serviceOf = func(pid int) string {
	path, err := exec.LookPath("slinitctl")
	if err != nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, path, "whoami", strconv.Itoa(pid)).Output()
	if err != nil {
		return ""
	}
	name := strings.TrimSpace(string(out))
	if strings.ContainsAny(name, " \n\t") {
		return ""
	}
	return name
}

// jsonRestart is needs-restart --json.
type jsonRestart struct {
	Processes []staleProc `json:"processes"`
	// Reboot says the modules of the running kernel are gone.
	Reboot bool   `json:"reboot"`
	Kernel string `json:"kernel"`
	// Partial says some processes could not be looked at: not root.
	Partial bool `json:"partial"`
}

// replaceable says whether a path is one a package could have put
// there, which an update replaces: the anonymous memory of memfd,
// shared memory and the files of users are not.
func replaceable(p string) bool {
	for _, dir := range []string{"/usr/", "/opt/", "/lib/", "/lib32/", "/lib64/", "/bin/", "/sbin/"} {
		if strings.HasPrefix(p, dir) {
			return true
		}
	}
	return false
}

// deletedMaps reads a /proc/PID/maps: the paths of the files mapped
// that are gone, which the kernel marks " (deleted)", each once, in
// the order seen. A line is "ADDR PERMS OFFSET DEV INODE   PATH", the
// path after the fifth field and the spaces that pad it; it may have
// spaces of its own.
func deletedMaps(data string) []string {
	var paths []string
	sc := bufio.NewScanner(strings.NewReader(data))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		l := sc.Text()
		for range 5 {
			l = strings.TrimLeft(l, " ")
			i := strings.IndexByte(l, ' ')
			if i < 0 {
				l = ""
				break
			}
			l = l[i:]
		}
		p, ok := strings.CutSuffix(strings.TrimLeft(l, " "), " (deleted)")
		if ok && replaceable(p) && !slices.Contains(paths, p) {
			paths = append(paths, p)
		}
	}
	return paths
}

// staleProcs looks at every process of a proc file system: those that
// map files that are gone. A process that cannot be read, that ended
// or belongs to another user, is left out; partial says that happened
// for one that still runs.
func staleProcs(proc fs.FS) (list []staleProc, partial bool) {
	ents, err := fs.ReadDir(proc, ".")
	if err != nil {
		return nil, true
	}
	for _, ent := range ents {
		pid, err := strconv.Atoi(ent.Name())
		if err != nil || !ent.IsDir() {
			continue
		}
		maps, err := fs.ReadFile(proc, ent.Name()+"/maps")
		if err != nil {
			if os.IsPermission(err) {
				partial = true
			}
			continue
		}
		files := deletedMaps(string(maps))
		if len(files) == 0 {
			continue
		}
		p := staleProc{PID: pid, Files: files, UID: -1, Packages: []string{}}
		// The program by the name it was started with: comm, which
		// the kernel cuts to 15 bytes, when that is not there.
		if argv, err := fs.ReadFile(proc, ent.Name()+"/cmdline"); err == nil && len(argv) > 0 && argv[0] != 0 {
			// A program that rewrites its title puts it all in the
			// first: "sshd-session: root@pts/0".
			a0, _, _ := strings.Cut(string(argv), "\x00")
			a0, _, _ = strings.Cut(a0, " ")
			p.Command = strings.TrimSuffix(a0[strings.LastIndexByte(a0, '/')+1:], ":")
		} else if comm, err := fs.ReadFile(proc, ent.Name()+"/comm"); err == nil {
			p.Command = strings.TrimSpace(string(comm))
		}
		if st, err := fs.ReadFile(proc, ent.Name()+"/status"); err == nil {
			for _, l := range strings.Split(string(st), "\n") {
				if rest, ok := strings.CutPrefix(l, "Uid:"); ok {
					if f := strings.Fields(rest); len(f) > 0 {
						p.UID, _ = strconv.Atoi(f[0])
					}
				}
			}
		}
		list = append(list, p)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].PID < list[j].PID })
	return list, partial
}

// owners names, for each path wanted, the installed package whose
// file list has it: the one whose update put the file there anew.
func owners(h *xbps.Handle, want map[string]bool) map[string]string {
	found := map[string]string{}
	h.PkgdbForeach(func(_ *plist.Dict, name string, done *bool) int {
		filesd := h.PkgdbGetPkgFiles(name)
		if filesd == nil {
			return 0
		}
		for _, key := range []string{"files", "links", "conf_files"} {
			for _, o := range filesd.GetArray(key).Items() {
				if fd, _ := o.(*plist.Dict); fd != nil && want[fd.Str("file")] {
					found[fd.Str("file")] = name
				}
			}
		}
		*done = len(found) == len(want)
		return 0
	})
	return found
}

func runNeedsRestart(e *env, _ []string) int {
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	if fi, err := os.Stat(h.Rootdir); err != nil || !sameFile(fi, "/") {
		// Not a usage error: what it is asked is there, and cannot be
		// said of another root.
		e.errorf("needs-restart: it looks at the processes of this system, whose root is /, not %s", h.Rootdir)
		return exitFailure
	}
	procs, partial := staleProcs(os.DirFS("/proc"))
	want := map[string]bool{}
	for _, p := range procs {
		for _, f := range p.Files {
			want[f] = true
		}
	}
	if len(want) > 0 {
		h.PkgdbInit()
		own := owners(h, want)
		for i, p := range procs {
			for _, f := range p.Files {
				if n := own[f]; n != "" && !slices.Contains(p.Packages, n) {
					procs[i].Packages = append(procs[i].Packages, n)
				}
			}
			sort.Strings(procs[i].Packages)
		}
	}
	for i := range procs {
		procs[i].Service = serviceOf(procs[i].PID)
	}
	release := kernelRelease()
	r := jsonRestart{Processes: procs, Reboot: kernelGone(os.DirFS("/usr/lib/modules"), release), Kernel: release, Partial: partial}
	if r.Processes == nil {
		r.Processes = []staleProc{}
	}
	if e.opts.has("json") {
		return e.jsonOut(r)
	}
	e.showRestart(r)
	return exitOK
}

// showRestart prints what needs-restart found: a table of the
// processes, with the column of the services when the init system
// named any, and what to do.
func (e *env) showRestart(r jsonRestart) {
	services := slices.ContainsFunc(r.Processes, func(p staleProc) bool { return p.Service != "" })
	if len(r.Processes) > 0 {
		rows := make([][]string, 0, len(r.Processes))
		for _, p := range r.Processes {
			pkgs := strings.Join(p.Packages, ", ")
			if pkgs == "" {
				pkgs = "-"
			}
			who := strconv.Itoa(p.UID)
			if u, err := user.LookupId(who); err == nil {
				who = u.Username
			}
			row := []string{strconv.Itoa(p.PID), p.Command, who}
			if services {
				svc := p.Service
				if svc == "" {
					svc = "-"
				}
				row = append(row, svc)
			}
			rows = append(rows, append(row, pkgs, shortFiles(p.Files)))
		}
		header := []string{"PID", "COMMAND", "USER", "UPDATED", "FILES"}
		if services {
			header = []string{"PID", "COMMAND", "USER", "SERVICE", "UPDATED", "FILES"}
		}
		e.table(header, rows)
	}
	how := ""
	if services {
		how = " (\"slinitctl restart SERVICE\")"
	}
	switch n := len(r.Processes); {
	case n == 0 && !r.Reboot:
		e.printf("No running program uses a file that was replaced.\n")
	case n == 1:
		e.printf("\n1 process still runs the old code: restart it, or the service it belongs to%s.\n", how)
	case n > 1:
		e.printf("\n%d processes still run the old code: restart them, or the services they belong to%s.\n", n, how)
	}
	if r.Reboot {
		e.printf("The running kernel, %s, has no modules installed any more: reboot to run the one installed.\n", r.Kernel)
	}
	if r.Partial {
		e.printf("Only the processes of this user were looked at; as root, all of them are.\n")
	}
}

// kernelRelease is the release of the running kernel, uname -r.
func kernelRelease() string {
	var un unix.Utsname
	if unix.Uname(&un) != nil {
		return ""
	}
	return unix.ByteSliceToString(un.Release[:])
}

// restartState is what needs-restart would say, counted: for status
// and the note after an operation.
type restartState struct {
	// Processes is how many run files that are gone; nil when not
	// all of them could be read, as a user other than root: a count
	// of some would mislead.
	Processes *int `json:"processes"`
	Reboot    bool `json:"reboot"`
}

// stillRunning is the restartState of the system under rootdir, nil
// for a root that is not this system's: its processes are not ours.
var stillRunning = func(rootdir string) *restartState {
	if fi, err := os.Stat(rootdir); err != nil || !sameFile(fi, "/") {
		return nil
	}
	st := &restartState{Reboot: kernelGone(os.DirFS("/usr/lib/modules"), kernelRelease())}
	if procs, partial := staleProcs(os.DirFS("/proc")); !partial {
		n := len(procs)
		st.Processes = &n
	}
	return st
}

// restartNote tells, after an operation that changed packages, what
// needs-restart would list, in a line, when there is something.
func (e *env) restartNote(rootdir string) {
	st := stillRunning(rootdir)
	if st == nil {
		return
	}
	n, reboot := 0, st.Reboot
	if st.Processes != nil {
		n = *st.Processes
	}
	switch {
	case n == 1:
		e.printf("%s\n", e.paint(e.stdout, sgrFaint, "1 process still runs files that were replaced: \"slxbps needs-restart\" lists it."))
	case n > 1:
		e.printf("%s\n", e.paint(e.stdout, sgrFaint, fmt.Sprintf("%d processes still run files that were replaced: \"slxbps needs-restart\" lists them.", n)))
	}
	if reboot {
		e.printf("%s\n", e.paint(e.stdout, sgrFaint, "The modules of the running kernel are gone: reboot to run the kernel installed."))
	}
}

// kernelGone says whether the modules of the running kernel are gone
// while those of others are installed: its package was updated or
// removed. Where no kernel is installed, as in a container, which
// runs the kernel of its host, nothing is gone.
func kernelGone(modules fs.FS, release string) bool {
	ents, err := fs.ReadDir(modules, ".")
	if err != nil || release == "" || len(ents) == 0 {
		return false
	}
	_, err = fs.Stat(modules, release)
	return errors.Is(err, fs.ErrNotExist)
}

// shortFiles names the files of a process by their base names, the
// first three and how many more: the table is for reading.
func shortFiles(files []string) string {
	var names []string
	for i, f := range files {
		if i == 3 {
			names = append(names, "+"+strconv.Itoa(len(files)-3))
			break
		}
		names = append(names, f[strings.LastIndexByte(f, '/')+1:])
	}
	return strings.Join(names, " ")
}
