// xbps-uunshare runs a command chrooted into a directory, in new user,
// mount, IPC and UTS namespaces, as the invoking user. Port of
// bin/xbps-uunshare.
//
// Upstream calls unshare(CLONE_NEWUSER|...) in its own process, sets up
// the mounts and execs the command in place. A Go process has several
// threads from the start, and unshare(2) refuses CLONE_NEWUSER to a
// multithreaded process (EINVAL), so that cannot be done here, and
// raw syscalls on a locked thread do not help. Instead the tool re-execs
// itself with clone(2) flags CLONE_NEWUSER|CLONE_NEWNS|CLONE_NEWIPC|
// CLONE_NEWUTS (syscall.SysProcAttr.Cloneflags, not Unshareflags: the
// latter makes Go remount / recursively private, which upstream does
// not). The child is in the new namespaces from its first instruction
// and does what upstream does after unshare(): writes its own uid_map,
// setgroups and gid_map, bind mounts, moves the directory to / and
// chroots, then execs the command with execvp(). Upstream does this
// with the full capability set the creator of a user namespace has
// until it execs; across the re-exec the child keeps that set as
// ambient capabilities, which it clears just before the final exec, so
// the command starts with the same (empty) capabilities as upstream's.
//
// The parent only waits: it exits with the command's exit status, or
// dies by the signal that killed it. SIGINT and SIGQUIT, which a
// terminal sends to the whole process group and so to the command
// already, are caught and dropped; other terminating signals sent to
// the parent are forwarded to the child.
package main

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/sunlightlinux/slxbps/internal/cproc"
	"github.com/sunlightlinux/slxbps/internal/cstdio"
	"github.com/sunlightlinux/slxbps/internal/getopt"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// childEnv marks the re-executed child and carries the invoking user's
// uid and gid, which the child, unmapped in its new user namespace,
// cannot read itself. The child gives it back the value it had, if any,
// before the command runs.
const childEnv = "SLXBPS_UUNSHARE_CHILD"

// pathMax is PATH_MAX; upstream's buffers are PATH_MAX-1 bytes.
const pathMax = 4096

// errval is upstream's: die() exits with it when it is not 0.
var errval = 0

// die is die(): "ERROR " (no colon, unlike xbps-uchroot), the message
// and strerror(errno).
func die(e syscall.Errno, format string, a ...any) {
	fmt.Fprintf(os.Stderr, "ERROR "+format+" (%s)\n", append(a, cproc.Strerror(e))...)
	if errval != 0 {
		cstdio.Exit(errval)
	}
	cstdio.Exit(1)
}

func usage(p string, fail bool) {
	cstdio.Printf("Usage: %s [OPTIONS] [--] <dir> <cmd> [<cmdargs>]\n\n"+
		"OPTIONS\n"+
		" -b, --bind-rw <src:dest>  Bind mounts <src> into <dir>/<dest> (read-write)\n"+
		" -h, --help                Show usage\n"+
		" -V, --version             Show XBPS version\n", p)
	if fail {
		cstdio.Exit(1)
	}
	cstdio.Exit(0)
}

type bindmnt struct{ src, dest string }

// addBindmount is add_bindmount(): "src:dest", split at the first ':'.
func addBindmount(binds []bindmnt, bm string) []bindmnt {
	for i := 0; i < len(bm); i++ {
		if bm[i] == ':' {
			return append(binds, bindmnt{bm[:i], bm[i+1:]})
		}
	}
	die(syscall.EINVAL, "invalid argument for bindmount: %s", bm)
	return nil
}

// freshUserns reports whether this process is in a user namespace
// whose uid_map has not been written yet, as the re-executed child is
// when it starts; a process that merely inherited childEnv is not.
func freshUserns() bool {
	m, err := os.ReadFile("/proc/self/uid_map")
	return err == nil && len(m) == 0
}

// cpath is what snprintf() leaves of s in a buffer of PATH_MAX-1.
func cpath(s string) string {
	if len(s) > pathMax-2 {
		return s[:pathMax-2]
	}
	return s
}

// bindmount is bindmount(). Its chdir message names chrootdir, not dir,
// as upstream's does.
func bindmount(chrootdir, dir, dest string) {
	mountdir := cpath(chrootdir + "/" + dest)
	if err := syscall.Chdir(dir); err != nil {
		die(cproc.Errno(err), "chdir to %s", chrootdir)
	}
	if err := unix.Mount(".", mountdir, "", unix.MS_BIND|unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		die(cproc.Errno(err), "Failed to bind mount %s at %s", dir, mountdir)
	}
}

// writeFile is open(path, O_RDWR) and one write(), with upstream's
// message for each.
func writeFile(path, data string) {
	fd, err := syscall.Open(path, syscall.O_RDWR|syscall.O_CLOEXEC, 0)
	if err != nil {
		die(cproc.Errno(err), "failed to open %s rw", path)
	}
	if _, err := syscall.Write(fd, []byte(data)); err != nil {
		die(cproc.Errno(err), "failed to write to %s", path)
	}
	syscall.Close(fd)
}

func main() {
	argv0 := os.Args[0]
	uid, gid := os.Getuid(), os.Getgid()
	ids, child := cproc.Mark(childEnv)
	if child = child && freshUserns(); child {
		cproc.Unmark(childEnv)
		fmt.Sscanf(ids, "%d:%d", &uid, &gid)
	}
	if child {
		// The child: per-thread state (capabilities) must be that of
		// the thread that execs the command.
		runtime.LockOSThread()
	}

	p := getopt.New(os.Args, "b:hV", []getopt.Option{
		{Name: "bind-rw", HasArg: true, Val: 'b'},
		{Name: "version", Val: 'V'},
		{Name: "help", Val: 'h'},
	})
	if child {
		p.Err = io.Discard
	}
	var binds []bindmnt
	for {
		c, arg := p.Next()
		if c == -1 {
			break
		}
		switch c {
		case 'b':
			if arg == "" {
				break
			}
			binds = addBindmount(binds, arg)
		case 'V':
			cstdio.Printf("%s\n", xbps.Relver())
			cstdio.Exit(0)
		case 'h':
			usage(argv0, false)
		default:
			usage(argv0, true)
		}
	}
	args := p.Args()
	if len(args) < 2 {
		usage(argv0, true)
	}
	chrootdir, cmd, cmdargs := args[0], args[1], args[1:]

	// Never allow chrootdir == /
	if chrootdir == "/" {
		die(0, "/ is not allowed to be used as chrootdir")
	}
	// Make chrootdir absolute
	if chrootdir == "" || chrootdir[0] != '/' {
		buf := make([]byte, pathMax-1)
		n, err := unix.Getcwd(buf)
		if err != nil {
			die(cproc.Errno(err), "failed to get current directory")
		}
		chrootdir = string(buf[:n-1]) + "/" + chrootdir
	}

	if !child {
		parent(uid, gid)
	}

	// Setup uid/gid user mappings and restrict setgroups().
	writeFile("/proc/self/uid_map", fmt.Sprintf("%d %d 1\n", uid, uid))
	if fd, err := syscall.Open("/proc/self/setgroups", syscall.O_RDWR|syscall.O_CLOEXEC, 0); err == nil {
		if _, err := syscall.Write(fd, []byte("deny")); err != nil {
			die(cproc.Errno(err), "failed to write to /proc/self/setgroups")
		}
		syscall.Close(fd)
	}
	writeFile("/proc/self/gid_map", fmt.Sprintf("%d %d 1\n", gid, gid))

	bindmount(chrootdir, "/proc", "/proc")
	bindmount(chrootdir, "/sys", "/sys")
	bindmount(chrootdir, "/dev", "/dev")
	for _, b := range binds {
		bindmount(chrootdir, b.src, b.dest)
	}

	// move chrootdir to / and chroot to it
	if err := syscall.Chdir(chrootdir); err != nil {
		die(cproc.Errno(err), "chdir to %s", chrootdir)
	}
	if err := unix.Mount(".", ".", "", unix.MS_BIND|unix.MS_PRIVATE, ""); err != nil {
		die(cproc.Errno(err), "Failed to bind mount %s", chrootdir)
	}
	if err := unix.Mount(chrootdir, "/", "", unix.MS_MOVE, ""); err != nil {
		die(cproc.Errno(err), "Failed to move %s as rootfs", chrootdir)
	}
	if err := syscall.Chroot("."); err != nil {
		die(cproc.Errno(err), "Failed to chroot to %s", chrootdir)
	}
	// Drop what the re-exec carried over, so that the command gets
	// what it would get from upstream's execvp().
	// Clearing the inheritable set Go raised for them also clears the
	// ambient one.
	hdr := unix.CapUserHeader{Version: unix.LINUX_CAPABILITY_VERSION_3}
	var data [2]unix.CapUserData
	if unix.Capget(&hdr, &data[0]) == nil {
		data[0].Inheritable, data[1].Inheritable = 0, 0
		unix.Capset(&hdr, &data[0])
	}
	unix.Prctl(unix.PR_CAP_AMBIENT, unix.PR_CAP_AMBIENT_CLEAR_ALL, 0, 0, 0)
	e := cproc.Execvp(cmd, cmdargs)
	die(e, "Failed to execute command %s", cmd)
}

// parent is the part of main() up to unshare(): start the child in the
// new namespaces, wait for it and end as it ended.
func parent(uid, gid int) {
	// Every capability of the bounding set: those the creator of a
	// user namespace has in it, as far as they can be made ambient.
	var caps []uintptr
	for c := 0; c < 64; c++ {
		r, err := unix.PrctlRetInt(unix.PR_CAPBSET_READ, uintptr(c), 0, 0, 0)
		if err != nil {
			break
		}
		if r == 1 {
			caps = append(caps, uintptr(c))
		}
	}
	// Terminal signals reach the command through its process group.
	drop := make(chan os.Signal, 1)
	for _, s := range []os.Signal{syscall.SIGINT, syscall.SIGQUIT} {
		if !signal.Ignored(s) {
			signal.Notify(drop, s)
		}
	}
	fwd := make(chan os.Signal, 1)
	signal.Notify(fwd, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGUSR1,
		syscall.SIGUSR2, syscall.SIGALRM)

	attr := &syscall.ProcAttr{
		Env:   cproc.MarkEnv(childEnv, fmt.Sprintf("%d:%d", uid, gid)),
		Files: []uintptr{0, 1, 2},
		Sys: &syscall.SysProcAttr{
			Cloneflags: syscall.CLONE_NEWUSER | syscall.CLONE_NEWNS |
				syscall.CLONE_NEWIPC | syscall.CLONE_NEWUTS,
			AmbientCaps: caps,
		},
	}
	pid, err := syscall.ForkExec("/proc/self/exe", os.Args, attr)
	// A security module may let the user namespace be made and give
	// nothing in it a capability (Ubuntu's AppArmor, with
	// kernel.apparmor_restrict_unprivileged_userns=1): keeping them
	// across the re-exec is then refused, where upstream's unshare()
	// succeeds and its first write, of the uid_map, fails. Without
	// them the child gets as far as that write, and fails as upstream
	// does. A namespace that cannot be made at all is refused again,
	// with the same errno.
	if errno := cproc.Errno(err); len(caps) > 0 && (errno == syscall.EPERM || errno == syscall.EACCES) {
		attr.Sys.AmbientCaps = nil
		pid, err = syscall.ForkExec("/proc/self/exe", os.Args, attr)
	}
	if err != nil {
		errval = 99
		die(cproc.Errno(err), "failed to unshare from the current namespace")
	}
	go func() {
		for {
			select {
			case <-drop:
			case s := <-fwd:
				syscall.Kill(pid, s.(syscall.Signal))
			}
		}
	}()
	ws, err := cproc.Wait(pid)
	if err != nil {
		os.Exit(1)
	}
	cproc.DieLike(ws)
}
