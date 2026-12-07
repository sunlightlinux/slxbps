package xbps

import (
	"crypto/rand"
	"os"
	"os/exec"
	"syscall"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// mkstemp is mkstemp(3): create, for this user only, a file whose name
// is template with its six X replaced.
func mkstemp(template string) (*os.File, error) {
	const letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	prefix := template[:len(template)-6]
	for {
		var b [6]byte
		rand.Read(b[:])
		for i := range b {
			b[i] = letters[int(b[i])%len(letters)]
		}
		f, err := os.OpenFile(prefix+string(b[:]), os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
		if err == nil || !os.IsExist(err) {
			return f, err
		}
	}
}

// fileExec is xbps_file_exec(): run argv and wait. Under a root
// directory other than /, when running as root and that root has a
// bin/sh, the command runs chrooted into it; otherwise it runs where
// the caller is. The working directory is expected to be the root
// directory already. It returns the exit status; the errno when the
// command cannot be run, as the status upstream's child exits with; -1
// when it was killed.
func (h *Handle) fileExec(argv ...string) int {
	cmd := &exec.Cmd{Path: argv[0], Args: argv, Stdin: os.Stdin, Stdout: os.Stdout, Stderr: os.Stderr}
	if h.Rootdir != "/" && os.Geteuid() == 0 && syscall.Access("bin/sh", 1 /* X_OK */) == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{Chroot: h.Rootdir}
		cmd.Dir = "/"
	}
	old := syscall.Umask(0o22)
	err := cmd.Run()
	syscall.Umask(old)
	if err == nil {
		return 0
	}
	if ee, ok := err.(*exec.ExitError); ok {
		// -1 when it was killed by a signal.
		return ee.ExitCode()
	}
	if e := errno(err); e != 0 {
		return int(e)
	}
	return -1
}

// PkgExecBuffer is xbps_pkg_exec_buffer(): run a package's INSTALL or
// REMOVE script, held in blob, with the arguments the scripts expect:
// action, package name, version, whether this is an update, "no", and
// the architecture. Like upstream it changes the working directory of
// the process to the root directory and leaves it there. Nothing is run
// when working for another architecture.
func (h *Handle) PkgExecBuffer(blob []byte, pkgver, action string, update bool) int {
	if h.TargetArch != "" {
		Dbgf("%s: not executing %s install/remove action.\n", pkgver, action)
		return 0
	}
	template := ".xbps-script-XXXXXX"
	if h.Rootdir == "/" {
		tmpdir := os.Getenv("TMPDIR")
		if _, ok := os.LookupEnv("TMPDIR"); !ok {
			tmpdir = "/tmp"
		}
		template = tmpdir + "/" + template
	}
	if err := os.Chdir(h.Rootdir); err != nil {
		return int(errno(err))
	}
	f, err := mkstemp(template)
	if err != nil {
		Dbgf("PkgExecBuffer: mkstemp %s\n", Strerror(errno(err)))
		return int(errno(err))
	}
	fpath := f.Name()
	defer os.Remove(fpath)
	if _, err := f.Write(blob); err != nil {
		Dbgf("PkgExecBuffer: write %s\n", Strerror(errno(err)))
		f.Close()
		return int(errno(err))
	}
	f.Chmod(0o750)
	syscall.Fdatasync(int(f.Fd()))
	f.Close()

	pkgname, _ := PkgName(pkgver)
	version, _ := PkgVersion(pkgver)
	upd := "no"
	if update {
		upd = "yes"
	}
	args := []string{fpath, action, pkgname, version, upd, "no", h.NativeArch}
	// The shell is looked for where the caller is, even when the
	// script will run chrooted.
	for _, sh := range []string{"/bin/sh", "/bin/dash", "/bin/bash"} {
		if syscall.Access(sh, 1) == nil {
			return h.fileExec(append([]string{sh}, args...)...)
		}
	}
	for _, bb := range []string{"/bin/busybox", "/bin/busybox.static"} {
		if syscall.Access(bb, 1) == nil {
			return h.fileExec(append([]string{bb, "sh"}, args...)...)
		}
	}
	return -1
}

// PkgExecScript is xbps_pkg_exec_script(): run the script stored in d
// under key script ("install-script" or "remove-script"), if any.
func (h *Handle) PkgExecScript(d *plist.Dict, script, action string, update bool) int {
	data, ok := d.Get(script).(plist.Data)
	if !ok {
		return 0
	}
	return h.PkgExecBuffer(data, d.Str("pkgver"), action, update)
}
