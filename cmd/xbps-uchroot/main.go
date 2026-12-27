// xbps-uchroot runs a command chrooted into a directory, in new mount,
// IPC, UTS and PID namespaces, with /proc, /sys and /dev mounted and
// optionally the directory under an overlayfs. It is installed setuid
// root and drops to the invoking user before the command runs. Port of
// bin/xbps-uchroot.
//
// Upstream calls clone(2) like fork(2) with the namespace flags (and
// again without them if that fails), and the child sets up the mounts
// and execs the command while the parent waits. A Go program cannot
// fork without exec: only the calling thread would survive in the
// child, with the runtime's locks in whatever state the other threads
// left them. So the child re-execs the tool (syscall.ForkExec of
// /proc/self/exe with SysProcAttr.Cloneflags set to upstream's flags,
// then with none), and the new process runs upstream's child code from
// prctl() on, on a locked OS thread, because no_new_privs and the
// securebits belong to a thread and must belong to the one that execs
// the command. The parent passes the child the resolved directory and
// the overlayfs directory through a socketpair, whose peer credentials
// the child checks: a user cannot run the setuid tool as a "child" of
// his own making and so skip the namespaces.
//
// Everything that can be seen from outside is upstream's: the child is
// PID 1 of its namespace and execs the command; the parent waits,
// removes the overlayfs directory, and exits with the command's exit
// status, or 255 if it was killed. With -O, SIGINT, SIGTERM and SIGQUIT
// make the parent clean up and exit with the signal number.
package main

import (
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/sunlightlinux/slxbps/internal/ccrash"
	paths "github.com/sunlightlinux/slxbps/internal/cpath"
	"github.com/sunlightlinux/slxbps/internal/cproc"
	"github.com/sunlightlinux/slxbps/internal/cstdio"
	"github.com/sunlightlinux/slxbps/internal/getopt"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// childEnv marks the re-executed child and names the descriptor of its
// end of the socketpair. The child gives it back the value it had, if
// any, before the command runs.
const childEnv = "SLXBPS_UCHROOT_FD"

// pathMax is PATH_MAX; upstream's buffers are PATH_MAX-1 bytes.
const pathMax = 4096

const (
	secbitNoroot       = 1 << 0
	secbitNorootLocked = 1 << 1
)

type bindmnt struct {
	src, dest string
	ro        bool
}

var (
	tmpdir string
	// tmpdirFd is the directory mkdtemp() made, held open from then
	// on: tmpdir is a name in a directory that is the caller's, and
	// may be another thing by the time it is used again.
	tmpdirFd         = -1
	overlayfsOnTmpfs bool
	bindmntQueue     []bindmnt
)

func usage(p string, fail bool) {
	cstdio.Printf("Usage: %s [OPTIONS] [--] <dir> <cmd> [<cmdargs>]\n\n"+
		"-B, --bind-ro <src:dest> Bind mounts <src> into <dir>/<dest> (read-only)\n"+
		"-b, --bind-rw <src:dest> Bind mounts <src> into <dir>/<dest> (read-write)\n"+
		"-O, --overlayfs          Creates a tempdir and mounts <dir> read-only via overlayfs\n"+
		"-t, --tmpfs              Creates a tempdir and mounts <dir> on tmpfs (for use with -O)\n"+
		"-o, --options <opts>     Options to be passed to the tmpfs mount (for use with -t)\n"+
		"-V, --version            Show XBPS version\n"+
		"-h, --help               Show usage\n", p)
	if fail {
		cstdio.Exit(1)
	}
	cstdio.Exit(0)
}

// die is die(): "ERROR: ", the message and strerror(errno).
func die(e syscall.Errno, format string, a ...any) {
	fmt.Fprintf(os.Stderr, "ERROR: "+format+" (%s)\n", append(a, cproc.Strerror(e))...)
	cstdio.Exit(1)
}

// ftwCb is ftw_cb(): remove one entry, report a failure and go on. The
// entry is name in the directory dirfd; fpath is what upstream calls
// it.
func ftwCb(dirfd int, name, fpath string, st *unix.Stat_t) int {
	flags := 0
	if st.Mode&syscall.S_IFMT == syscall.S_IFDIR {
		flags = unix.AT_REMOVEDIR
	}
	if err := unix.Unlinkat(dirfd, name, flags); err != nil {
		xbps.Errorf("Failed to remove %s: %s\n", fpath, cproc.Strerror(cproc.Errno(err)))
	}
	return 0
}

// walkDir is walk_dir(): depth first, the entries of a directory in
// reverse alphasort() order (strcmp: the tool never sets a locale). It
// returns -1 and the errno when the directory cannot be read or a path
// gets too long; an entry that cannot be lstat()ed ends the walk of its
// directory quietly.
//
// Upstream walks by path, as root, a tree that belongs to the caller:
// a directory that is replaced by a symbolic link between its lstat()
// and its scandir() has the files of the link's target removed. Here
// the directory is fd, which the walk closes, every entry is reached
// from the descriptor of its directory and a symbolic link is never
// followed; path is only what the messages say. A directory that
// became something else is a directory that cannot be read.
func walkDir(fd int, path string, fn func(int, string, string, *unix.Stat_t) int) (int, syscall.Errno) {
	f := os.NewFile(uintptr(fd), path)
	defer f.Close()
	names, err := f.Readdirnames(-1)
	if err != nil {
		return -1, cproc.Errno(err)
	}
	sort.Strings(names)
	rv := 0
	for i := len(names) - 1; i >= 0; i-- {
		p := names[i]
		if len(path)+len(p)+1 >= pathMax-1 {
			return -1, syscall.ENAMETOOLONG
		}
		tmpPath := path + "/" + p
		var st unix.Stat_t
		if unix.Fstatat(fd, p, &st, unix.AT_SYMLINK_NOFOLLOW) != nil {
			break
		}
		if st.Mode&syscall.S_IFMT == syscall.S_IFDIR {
			sub, err := unix.Openat(fd, p, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
			if err != nil {
				return -1, cproc.Errno(err)
			}
			if r, e := walkDir(sub, tmpPath, fn); r < 0 {
				return -1, e
			}
		}
		rv = fn(fd, p, tmpPath, &st)
		if rv != 0 {
			break
		}
	}
	return rv, 0
}

// cleanupOverlayfs is cleanup_overlayfs(). What is emptied is the
// directory that was made, wherever it is now; what is removed is its
// name, if that still is a directory.
func cleanupOverlayfs() {
	if tmpdir == "" {
		return
	}
	if !overlayfsOnTmpfs {
		// recursively remove the temporary dir
		// A descriptor of its own, to read from the first entry.
		r, e := -1, syscall.EBADF
		if fd, err := unix.Openat(tmpdirFd, ".", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0); err != nil {
			e = cproc.Errno(err)
		} else {
			r, e = walkDir(fd, tmpdir, ftwCb)
		}
		if r != 0 {
			xbps.Errorf("Failed to remove directory tree %s: %s\n", tmpdir, cproc.Strerror(e))
			cstdio.Exit(1)
		}
	}
	syscall.Rmdir(tmpdir)
}

// addBindmount is add_bindmount(): "src:dest", split at the first ':'.
func addBindmount(bm string, ro bool) {
	i := strings.IndexByte(bm, ':')
	if i < 0 {
		die(syscall.EINVAL, "invalid argument for bindmount: %s", bm)
	}
	bindmntQueue = append(bindmntQueue, bindmnt{bm[:i], bm[i+1:], ro})
}

// cpath is what snprintf() leaves of s in a buffer of PATH_MAX-1.
func cpath(s string) string {
	if len(s) > pathMax-2 {
		return s[:pathMax-2]
	}
	return s
}

// bindmount is bindmount().
func bindmount(chrootdir, dir, dest string) {
	mountdir := cpath(chrootdir + dest)
	if err := syscall.Chdir(dir); err != nil {
		die(cproc.Errno(err), "Couldn't chdir to %s", dir)
	}
	if err := unix.Mount(".", mountdir, "", unix.MS_BIND|unix.MS_PRIVATE, ""); err != nil {
		die(cproc.Errno(err), "Failed to bind mount %s at %s", dir, mountdir)
	}
}

// remountRdonly is remount_rdonly().
func remountRdonly(chrootdir, dir, dest string, ro bool) {
	if !ro {
		return
	}
	mountdir := cpath(chrootdir + dest)
	if err := syscall.Chdir(dir); err != nil {
		die(cproc.Errno(err), "Couldn't chdir to %s", dir)
	}
	if err := unix.Mount(".", mountdir, "", unix.MS_REMOUNT|unix.MS_BIND|unix.MS_RDONLY, ""); err != nil {
		die(cproc.Errno(err), "Failed to remount read-only %s at %s", dir, mountdir)
	}
}

// setupOverlayfs is setup_overlayfs(), and the chown() of the temporary
// directory that upstream's main() does before it.
//
// Upstream names everything by path, as root: the temporary directory
// is a name in a directory of the caller's, and already the caller's
// own when its three directories are made and given away, so a name
// can be a symbolic link to somewhere else by the time chown() gets to
// it. Here the directory is opened once, without following a link, and
// must be the one the tool made (dev and ino are those of the
// descriptor the parent holds); what is made in it is made from there,
// and it stays root's until that is done.
func setupOverlayfs(chrootdir string, ruid, rgid int, tmpfs bool, tmpfsOpts string, dev, ino uint64) string {
	const flags = unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	var st unix.Stat_t
	t, err := unix.Open(tmpdir, flags, 0)
	if err == nil {
		if err = unix.Fstat(t, &st); err == nil && (uint64(st.Dev) != dev || st.Ino != ino) {
			err = syscall.ESTALE
		}
	}
	if err == nil {
		err = unix.Fchdir(t)
	}
	if err != nil {
		die(cproc.Errno(err), "failed to open tmpdir %s", tmpdir)
	}
	if tmpfs {
		// Create a temporary directory on tmpfs for overlayfs storage.
		if err := unix.Mount("tmpfs", ".", "tmpfs", 0, tmpfsOpts); err != nil {
			die(cproc.Errno(err), "failed to mount tmpfs on %s", tmpdir)
		}
		// Into it: the name leads there now, or is not the
		// directory it was.
		t2, err := unix.Open(tmpdir, flags, 0)
		if err == nil {
			if err = unix.Fstat(t2, &st); err == nil && uint64(st.Dev) == dev {
				err = syscall.ESTALE
			}
		}
		if err == nil {
			err = unix.Fchdir(t2)
		}
		if err != nil {
			die(cproc.Errno(err), "failed to mount tmpfs on %s", tmpdir)
		}
		unix.Close(t2)
	}
	// Create the upper/work dirs to setup overlayfs.
	upperdir := tmpdir + "/upperdir"
	if err := syscall.Mkdir("upperdir", 0755); err != nil {
		die(cproc.Errno(err), "failed to create upperdir (%s)", upperdir)
	}
	workdir := tmpdir + "/workdir"
	if err := syscall.Mkdir("workdir", 0755); err != nil {
		die(cproc.Errno(err), "failed to create workdir (%s)", workdir)
	}
	newchrootdir := tmpdir + "/masterdir"
	if err := syscall.Mkdir("masterdir", 0755); err != nil {
		die(cproc.Errno(err), "failed to create newchrootdir (%s)", newchrootdir)
	}
	mopts := fmt.Sprintf("upperdir=%s,lowerdir=%s,workdir=%s", upperdir, chrootdir, workdir)
	if err := unix.Mount(chrootdir, "masterdir", "overlay", 0, mopts); err != nil {
		die(cproc.Errno(err), "failed to mount overlayfs on %s", newchrootdir)
	}
	if err := syscall.Lchown("upperdir", ruid, rgid); err != nil {
		die(cproc.Errno(err), "chown upperdir %s", upperdir)
	}
	if err := syscall.Lchown("workdir", ruid, rgid); err != nil {
		die(cproc.Errno(err), "chown workdir %s", workdir)
	}
	if err := syscall.Lchown("masterdir", ruid, rgid); err != nil {
		die(cproc.Errno(err), "chown newchrootdir %s", newchrootdir)
	}
	if err := unix.Fchown(t, ruid, rgid); err != nil {
		die(cproc.Errno(err), "chown tmpdir %s", tmpdir)
	}
	unix.Close(t)
	return newchrootdir
}

// mkdtemp is mkdtemp(3) of glibc for a template ending in ten X's.
func mkdtemp(prefix string) (string, error) {
	const letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	var rnd [10]byte
	for try := 0; try < 62*62*62; try++ {
		f, err := os.Open("/dev/urandom")
		if err == nil {
			_, err = io.ReadFull(f, rnd[:])
			f.Close()
		}
		if err != nil {
			return "", err
		}
		b := []byte(prefix)
		for _, r := range rnd {
			b = append(b, letters[int(r)%len(letters)])
		}
		err = syscall.Mkdir(string(b), 0700)
		if err == syscall.EEXIST {
			continue
		}
		if err != nil {
			return string(b), err
		}
		tmpdirFd, err = openOwnDir(string(b))
		return string(b), err
	}
	return "", syscall.EEXIST
}

// openOwnDir opens a directory this process has just made, by its
// name: not through a symbolic link, and not another directory that
// was moved there since, which would not be this process's.
func openOwnDir(path string) (int, error) {
	fd, err := unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		unix.Close(fd)
		return -1, err
	}
	if int(st.Uid) != os.Geteuid() {
		unix.Close(fd)
		return -1, syscall.EPERM
	}
	return fd, nil
}

// nsFlags are the namespaces upstream's clone(2) asks for.
const nsFlags = syscall.CLONE_NEWNS | syscall.CLONE_NEWIPC |
	syscall.CLONE_NEWUTS | syscall.CLONE_NEWPID

// namespacesRefused says whether a child in new namespaces cannot be
// made here. It tries: the child it asks for has nothing to execute,
// so ENOENT means it was made and anything else that it was not.
func namespacesRefused() bool {
	_, err := syscall.ForkExec("", []string{""}, &syscall.ProcAttr{
		Sys: &syscall.SysProcAttr{Cloneflags: nsFlags},
	})
	return err != syscall.ENOENT
}

// childFd returns the descriptor named by childEnv if this process is
// the child that startChild made. The tool is setuid root and the
// variable is the caller's to set: a caller who could pass for the
// child would have the mounts made, as root, in his own namespaces.
//
// The descriptor has to be a socket made by a process with this
// process's effective uid. That alone proves little, a socket connected
// to any daemon of root's has root as its peer, so one of two things
// the kernel says must hold as well. Either this process is PID 1 of
// its PID namespace, where only a privileged process can put a setuid
// program that keeps its privileges. Or the socket's maker is the
// parent and new namespaces are refused here: then the child is the
// plain one of upstream's fallback, and running it does what the tool
// would do for this caller anyway.
func childFd() (int, bool) {
	v, ok := cproc.Mark(childEnv)
	if !ok {
		return 0, false
	}
	fd, err := strconv.Atoi(v)
	if err != nil || fd < 3 {
		return 0, false
	}
	cred, err := unix.GetsockoptUcred(fd, unix.SOL_SOCKET, unix.SO_PEERCRED)
	if err != nil || int(cred.Uid) != os.Geteuid() {
		return 0, false
	}
	if os.Getpid() != 1 && (int(cred.Pid) != os.Getppid() || !namespacesRefused()) {
		return 0, false
	}
	syscall.CloseOnExec(fd)
	cproc.Unmark(childEnv)
	return fd, true
}

// startChild is the clone(2) of upstream's main(): the tool again, in
// new namespaces if it can be, else in the caller's. The descriptors
// the caller passed stay where they are; the child's end of the
// socketpair is added at its own number.
func startChild(fd int) (int, error) {
	files := make([]uintptr, fd+1)
	for i := 0; i < fd; i++ {
		flags, err := unix.FcntlInt(uintptr(i), unix.F_GETFD, 0)
		if err != nil || flags&unix.FD_CLOEXEC != 0 {
			files[i] = ^uintptr(0) // closed in the child
		} else {
			files[i] = uintptr(i)
		}
	}
	files[fd] = uintptr(fd)
	attr := &syscall.ProcAttr{
		Env:   cproc.MarkEnv(childEnv, strconv.Itoa(fd)),
		Files: files,
		Sys: &syscall.SysProcAttr{
			Cloneflags: nsFlags,
		},
	}
	pid, err := syscall.ForkExec("/proc/self/exe", os.Args, attr)
	if err != nil {
		attr.Sys.Cloneflags = 0
		pid, err = syscall.ForkExec("/proc/self/exe", os.Args, attr)
	}
	return pid, err
}

// handoff is what the parent tells its child: the directory, resolved,
// and with -O the temporary directory and which one it is, as the
// device and inode numbers of the descriptor fd.
func handoff(chrootdir, tmpdir string, fd int) []byte {
	var st unix.Stat_t
	if fd >= 0 {
		unix.Fstat(fd, &st)
	}
	return []byte(chrootdir + "\x00" + tmpdir + "\x00" +
		strconv.FormatUint(uint64(st.Dev), 10) + "\x00" + strconv.FormatUint(st.Ino, 10) + "\x00")
}

// parseHandoff reads what handoff wrote. The parent may have died
// before it wrote anything, or all of it: a message that is not whole
// is not acted on, since an empty directory name would have the mounts
// made on /proc, /sys and /dev of the namespace and the caller's bind
// mounts wherever he said, from /.
func parseHandoff(msg []byte) (chrootdir, tmpdir string, dev, ino uint64, ok bool) {
	p := strings.Split(string(msg), "\x00")
	if len(p) != 5 || p[4] != "" || !strings.HasPrefix(p[0], "/") || p[0] == "/" {
		return "", "", 0, 0, false
	}
	if p[1] != "" && !strings.HasPrefix(p[1], "/") {
		return "", "", 0, 0, false
	}
	dev, err1 := strconv.ParseUint(p[2], 10, 64)
	ino, err2 := strconv.ParseUint(p[3], 10, 64)
	if err1 != nil || err2 != nil {
		return "", "", 0, 0, false
	}
	return p[0], p[1], dev, ino, true
}

func main() {
	ccrash.Panics()
	argv0 := os.Args[0]
	cproc.SecureEnv()
	fd, child := childFd()
	if child {
		runtime.LockOSThread()
	}

	p := getopt.New(os.Args, "Oto:B:b:Vh", []getopt.Option{
		{Name: "overlayfs", Val: 'O'},
		{Name: "tmpfs", Val: 't'},
		{Name: "options", HasArg: true, Val: 'o'},
		{Name: "bind-rw", HasArg: true, Val: 'B'},
		{Name: "bind-ro", HasArg: true, Val: 'b'},
		{Name: "version", Val: 'V'},
		{Name: "help", Val: 'h'},
	})
	if child {
		p.Err = io.Discard
	}
	overlayfs := false
	tmpfsOpts := ""
	for {
		c, arg := p.Next()
		if c == -1 {
			break
		}
		switch c {
		case 'O':
			overlayfs = true
		case 't':
			overlayfsOnTmpfs = true
		case 'o':
			tmpfsOpts = arg
		case 'B':
			if arg == "" {
				break
			}
			addBindmount(arg, true)
		case 'b':
			if arg == "" {
				break
			}
			addBindmount(arg, false)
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
	cmd, cmdargs := args[1], args[1:]

	ruid, _, _ := unix.Getresuid()
	rgid, _, _ := unix.Getresgid()
	if rgid == 0 {
		rgid = ruid
	}

	if child {
		runChild(fd, cmd, cmdargs, ruid, rgid, overlayfs, tmpfsOpts)
	}

	// Make chrootdir absolute
	chrootdir, errno, e := paths.RealpathErrno(args[0])
	if e != 0 {
		die(e, "realpath rootdir")
	}
	// Never allow chrootdir == /
	if chrootdir == "/" {
		die(errno, "/ is not allowed to be used as chrootdir")
	}

	if overlayfs {
		var err error
		if tmpdir, err = mkdtemp(chrootdir + "."); err != nil {
			die(cproc.Errno(err), "failed to create tmpdir directory")
		}
		// Register a signal handler to clean up temporary masterdir.
		// sighandler_cleanup()
		sigc := make(chan os.Signal, 1)
		signal.Notify(sigc, syscall.SIGINT, syscall.SIGTERM, syscall.SIGQUIT)
		go func() {
			s := (<-sigc).(syscall.Signal)
			cleanupOverlayfs()
			os.Exit(int(s))
		}()
		cproc.CDefaults(syscall.SIGQUIT)
	} else {
		cproc.CDefaults()
	}

	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM|syscall.SOCK_CLOEXEC, 0)
	if err != nil {
		die(cproc.Errno(err), "clone")
	}
	child1, err := startChild(fds[1])
	syscall.Close(fds[1])
	if err != nil {
		die(cproc.Errno(err), "clone")
	}
	syscall.Write(fds[0], handoff(chrootdir, tmpdir, tmpdirFd))
	syscall.Close(fds[0])

	// Wait until the child terminates
	ws, err := cproc.Wait(child1)
	if err != nil {
		die(cproc.Errno(err), "waitpid")
	}
	cleanupOverlayfs()
	if !ws.Exited() {
		os.Exit(255)
	}
	os.Exit(ws.ExitStatus())
}

// runChild is the child of upstream's main(), from prctl() to execvp().
func runChild(fd int, cmd string, cmdargs []string, ruid, rgid int, overlayfs bool, tmpfsOpts string) {
	f := os.NewFile(uintptr(fd), "")
	msg, _ := io.ReadAll(f)
	f.Close()
	root, td, dev, ino, ok := parseHandoff(msg)
	if !ok {
		die(syscall.EPROTO, "clone")
	}
	tmpdir = td

	// Restrict privileges on the child.
	//
	// Upstream's prctl(PR_SET_NO_NEW_PRIVS, 1) passes no arguments 3 to
	// 5, which the kernel requires to be 0; what the registers hold
	// there is not, the call fails with EINVAL, which upstream lets
	// pass, and the command runs with no_new_privs clear (NoNewPrivs: 0
	// in its /proc/self/status, with Void's xbps 0.60.7). So it is not
	// set here either: setuid programs in the chroot work as they do
	// under upstream.
	if err := unix.Prctl(unix.PR_SET_SECUREBITS, secbitNoroot|secbitNorootLocked, 0, 0, 0); err != nil {
		die(cproc.Errno(err), "prctl PR_SET_SECUREBITS")
	}
	// mount as private, systemd mounts it as shared by default
	if err := unix.Mount("", "/", "none", unix.MS_PRIVATE|unix.MS_REC, ""); err != nil {
		die(cproc.Errno(err), "Failed to mount / private")
	}
	// setup our overlayfs if set
	if overlayfs {
		root = setupOverlayfs(root, ruid, rgid, overlayfsOnTmpfs, tmpfsOpts, dev, ino)
	}
	// mount /proc
	mountdir := cpath(root + "/proc")
	if unix.Mount("proc", mountdir, "proc", unix.MS_MGC_VAL|unix.MS_PRIVATE|unix.MS_RDONLY, "") != nil {
		// try bind mount
		addBindmount("/proc:/proc", true)
	}
	// bind mount /sys, /dev (ro) and /dev/shm (rw)
	addBindmount("/sys:/sys", true)
	addBindmount("/dev:/dev", true)
	addBindmount("/dev/shm:/dev/shm", false)

	// bind mount all specified mnts
	for _, b := range bindmntQueue {
		bindmount(root, b.src, b.dest)
	}
	// remount bind mounts as read-only if set
	for _, b := range bindmntQueue {
		remountRdonly(root, b.src, b.dest, b.ro)
	}

	// move chrootdir to / and chroot to it
	if err := syscall.Chdir(root); err != nil {
		die(cproc.Errno(err), "Failed to chdir to %s", root)
	}
	if err := unix.Mount("devpts", "./dev/pts", "devpts", unix.MS_NOSUID|unix.MS_NOEXEC,
		"newinstance,ptmxmode=0666,mode=620"); err != nil {
		die(cproc.Errno(err), "Failed to mount /dev/pts")
	}
	if err := unix.Mount(".", ".", "", unix.MS_BIND|unix.MS_PRIVATE, ""); err != nil {
		die(cproc.Errno(err), "Failed to bind mount %s", root)
	}
	unix.Mount(root, "/", "", unix.MS_MOVE, "")
	if err := syscall.Chroot("."); err != nil {
		die(cproc.Errno(err), "Failed to chroot to %s", root)
	}

	// Switch back to the gid/uid of invoking process
	if err := syscall.Setgid(rgid); err != nil {
		die(cproc.Errno(err), "setgid child")
	}
	if err := syscall.Setuid(ruid); err != nil {
		die(cproc.Errno(err), "setuid child")
	}
	e := cproc.Execvp(cmd, cmdargs)
	die(e, "Failed to execute command %s", cmd)
}
