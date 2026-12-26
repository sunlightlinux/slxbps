package main

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

func init() {
	register(&command{
		name: "merge-conf", alias: "mc", group: "Maintenance", operand: "[FILE...]",
		summary: "Merge the new versions of configuration files that XBPS left beside them",
		long: "An update does not overwrite a configuration file that was changed: XBPS\n" +
			"keeps it, and writes the package's new version beside it, as\n" +
			"FILE.new-VERSION. This shows, for each such file or those named, what the\n" +
			"new version changes (diff -u), and asks what to do: keep yours and\n" +
			"remove the new one, use the new one and keep yours as FILE.old, or leave\n" +
			"both for later. With several new versions the newest is the one; the\n" +
			"older ones go with it.\n" +
			"\n" +
			"--keep and --use-new do that without asking, to all; without them and\n" +
			"with no terminal to ask on, the changes are only shown. The file is\n" +
			"replaced at once, never missing: FILE.old is made a link to yours first.\n" +
			"Run \"configure-pending -f PACKAGE\" afterwards when the package's service\n" +
			"or script reads the file only when configured.",
		flags: []flag{
			{"keep", 'k', "", "Keep your files, and remove their new versions"},
			{"use-new", 'u', "", "Use the new versions, keeping yours as FILE.old"},
		},
		json: true, dry: true,
		max: -1,
		run: runMergeConf,
	})
}

// confMerge is a configuration file with new versions beside it.
type confMerge struct {
	File    string   `json:"file"`
	Package string   `json:"package"`
	New     []string `json:"new"`
	// Newest is the new version that merging takes.
	Newest string `json:"newest"`
}

// pendingConf lists the configuration files of the packages named
// that have a new version waiting beside them, in the order of the
// packages and of their files.
func pendingConf(h *xbps.Handle, names []string) []confMerge {
	var list []confMerge
	for _, name := range names {
		if d := h.PkgdbGetPkg(name); d == nil || d.GetArray("conf_files").Len() == 0 {
			continue
		}
		filesd := h.PkgdbGetPkgFiles(name)
		if filesd == nil {
			continue
		}
		for _, o := range filesd.GetArray("conf_files").Items() {
			fd, _ := o.(*plist.Dict)
			if fd == nil {
				continue
			}
			file := fd.Str("file")
			// A path of the package database is written as it is: one
			// that would lead out of the root directory, or that two
			// packages both list, is not merged twice or at all.
			if !filepath.IsAbs(file) || filepath.Clean(file) != file || slices.ContainsFunc(list, func(c confMerge) bool { return c.File == file }) {
				continue
			}
			waiting := waitingNew(filepath.Join(h.Rootdir, file), file)
			if len(waiting) == 0 {
				continue
			}
			list = append(list, confMerge{File: file, Package: name, New: waiting, Newest: newestConf(file, waiting)})
		}
	}
	return list
}

// newestConf is, of the "FILE.new-VERSION" files, the one of the
// highest version, as XBPS compares them.
func newestConf(file string, news []string) string {
	sorted := slices.Clone(news)
	sort.SliceStable(sorted, func(i, j int) bool {
		return xbps.Cmpver(strings.TrimPrefix(sorted[i], file+".new-"), strings.TrimPrefix(sorted[j], file+".new-")) > 0
	})
	return sorted[0]
}

// confDir opens the directory of a configuration file under the root
// directory, for what is then done to the file to be done in it: the
// links on the way are followed now, once, and none may lead out of the
// root directory. Looked at before the question and walked again after
// it, the way could be one that whoever may write in a directory of it
// has since turned elsewhere.
func confDir(rootdir, file string) (*os.File, error) {
	dir := filepath.Dir(file)
	if real, err := filepath.EvalSymlinks(rootdir); err == nil && real == "/" {
		return os.Open(filepath.Join(rootdir, dir))
	}
	root, err := os.OpenRoot(rootdir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return root.Open(filepath.Join(".", dir))
}

// useNew puts the new version in place of the file c, in its directory
// dir, and returns where yours is kept. Yours is linked first as
// FILE.old, or FILE.old.1, .2 and on when that is taken: nothing of the
// admin's is removed. The new version takes the mode and the owner of
// yours, which may keep secrets from others, and is then renamed over
// it, so that the file is never missing; the other new versions are
// removed.
func useNew(dir *os.File, c confMerge) (string, error) {
	d, name, newest := int(dir.Fd()), filepath.Base(c.File), filepath.Base(c.Newest)
	// Both were looked at before the question, and whoever may write in
	// their directory may have put a link there since: the new version is
	// opened as the file it is, and its mode and owner set through that.
	fd, err := unix.Openat(d, newest, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return "", &os.PathError{Op: "open", Path: c.Newest, Err: err}
	}
	nf := os.NewFile(uintptr(fd), c.Newest)
	defer nf.Close()
	fi, err := nf.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return "", errors.New(c.Newest + " is not a regular file")
	}
	// A hard link is a regular file too, and the same one as a file
	// elsewhere, which would get the mode and the owner. XBPS writes the
	// new version as a file of one name.
	if st, ok := fi.Sys().(*syscall.Stat_t); !ok || st.Nlink != 1 {
		return "", errors.New(c.Newest + " is a hard link, the same file as one elsewhere, and is left as it is: copy it over yours by hand to use it")
	}
	kept := ""
	var st unix.Stat_t
	if err := unix.Fstatat(d, name, &st, unix.AT_SYMLINK_NOFOLLOW); err == nil {
		if st.Mode&unix.S_IFMT != unix.S_IFREG {
			return "", errors.New("not a regular file any more")
		}
		// Read before yours gets its second name: what fails from here
		// on takes that name away again.
		acl, err := accessACL(d, name, &st)
		if err != nil {
			return "", err
		}
		for n := 0; ; n++ {
			kept = c.File + ".old"
			if n > 0 {
				kept += "." + strconv.Itoa(n)
			}
			err := unix.Linkat(d, name, d, filepath.Base(kept), 0)
			if err == nil {
				break
			}
			if !errors.Is(err, os.ErrExist) || n == 99 {
				return "", &os.LinkError{Op: "link", Old: c.File, New: kept, Err: err}
			}
		}
		// Nothing is in place yet: a merge that stops here leaves the two
		// files, and not a FILE.old more for each time it is tried.
		undo := func(err error) (string, error) {
			unix.Unlinkat(d, filepath.Base(kept), 0)
			return "", err
		}
		// The new version may have a list of its own, from a default one
		// of the directory: when yours has none, the mode says who reads
		// it, and a list would let in whom the mode keeps out.
		if acl == nil {
			if err := unix.Fremovexattr(fd, aclAccess); err != nil && err != unix.ENODATA && err != unix.ENOTSUP && err != unix.EOPNOTSUPP {
				return undo(fmt.Errorf("the access list (ACL) of %s cannot be removed: %w", c.Newest, err))
			}
		}
		// With a list to come, the group's bits of yours are its mask and
		// not the group's: the new version is not opened to the group in
		// the meantime, or for good when the list cannot be set. Setting
		// the list sets those bits.
		mode := os.FileMode(st.Mode & 0o777)
		if acl != nil {
			mode &^= 0o070
		}
		if err := nf.Chmod(mode); err != nil {
			return undo(err)
		}
		if err := nf.Chown(int(st.Uid), int(st.Gid)); err != nil {
			return undo(err)
		}
		// With an access list the group's bits of the mode are its mask,
		// the most a named user or group may have, and not what the
		// file's group has: the mode alone would open the new version to
		// a group that yours was closed to. The list goes with it.
		if acl != nil {
			if err := setACL(fd, acl); err != nil {
				return undo(fmt.Errorf("its access list (ACL) cannot be given to %s: %w", c.Newest, err))
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", &os.PathError{Op: "lstat", Path: c.File, Err: err}
	}
	if err := unix.Renameat(d, newest, d, name); err != nil {
		if kept != "" {
			unix.Unlinkat(d, filepath.Base(kept), 0)
		}
		return "", &os.LinkError{Op: "rename", Old: c.Newest, New: c.File, Err: err}
	}
	return kept, removeNew(dir, c, c.Newest)
}

// aclAccess is the extended attribute that holds the access list of a
// file.
const aclAccess = "system.posix_acl_access"

// setACL gives the open file fd an access list; the tests replace it.
var setACL = func(fd int, acl []byte) error { return unix.Fsetxattr(fd, aclAccess, acl, 0) }

// accessACL returns the access list (ACL) of the file name in the
// directory d, as the kernel keeps it, or nil when it has none. The
// file must still be the one st was read of.
func accessACL(d int, name string, st *unix.Stat_t) ([]byte, error) {
	fd, err := unix.Openat(d, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, err
	}
	defer unix.Close(fd)
	var now unix.Stat_t
	if err := unix.Fstat(fd, &now); err != nil || now.Dev != st.Dev || now.Ino != st.Ino {
		return nil, errors.New("not the file it was any more")
	}
	for size := 1024; ; size *= 4 {
		buf := make([]byte, size)
		n, err := unix.Fgetxattr(fd, aclAccess, buf)
		switch {
		case err == nil:
			return buf[:n], nil
		case err == unix.ERANGE && size < 1<<20:
			continue
		case err == unix.ENODATA || err == unix.ENOTSUP || err == unix.EOPNOTSUPP:
			return nil, nil
		}
		return nil, fmt.Errorf("reading its access list (ACL): %w", err)
	}
}

// removeNew removes the new versions of a file, in its directory dir,
// but the one kept.
func removeNew(dir *os.File, c confMerge, keep string) error {
	for _, n := range c.New {
		if n == keep {
			continue
		}
		if err := unix.Unlinkat(int(dir.Fd()), filepath.Base(n), 0); err != nil && !errors.Is(err, os.ErrNotExist) {
			return &os.PathError{Op: "remove", Path: n, Err: err}
		}
	}
	return nil
}

// stdinTerminal says whether questions can be asked; tests replace it.
var stdinTerminal = func(r io.Reader) bool {
	f, ok := r.(*os.File)
	return ok && isTerminal(f)
}

// showConfDiff prints what the new version changes, as diff -u does,
// its labels the paths on the system. The two files are opened here,
// in their directory dir, as the regular files they were listed as,
// and diff reads those: a pipe put in the place of one since would
// have it wait for a writer that never comes.
func (e *env) showConfDiff(root string, dir *os.File, c confMerge) {
	cannot := func(why any) {
		e.printf("%s: cannot be compared with %s here (%v): \"diff -u\" them by hand.\n", c.File, c.Newest, why)
	}
	diff, err := lookPath("diff")
	if err != nil {
		cannot(err)
		return
	}
	var files []*os.File
	for _, name := range []string{c.File, c.Newest} {
		fd, err := unix.Openat(int(dir.Fd()), filepath.Base(name), unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
		if err != nil {
			cannot(&os.PathError{Op: "open", Path: name, Err: err})
			return
		}
		f := os.NewFile(uintptr(fd), name)
		defer f.Close()
		if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
			cannot(name + " is not a regular file")
			return
		}
		files = append(files, f)
	}
	// The descriptors by their names in /dev/fd; where that is not
	// there (no /proc), the paths, as diff would be given them by hand.
	yours, newer := "/dev/fd/3", "/dev/fd/4"
	if _, err := os.Stat("/dev/fd/" + strconv.Itoa(int(files[0].Fd()))); err != nil {
		yours, newer = filepath.Join(root, c.File), filepath.Join(root, c.Newest)
	}
	cmd := exec.Command(diff, "-u", "--label", c.File, "--label", c.Newest, yours, newer)
	cmd.ExtraFiles = files
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err = cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		e.printf("%s: the new version is the same as yours.\n", c.File)
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		text := out.String()
		// The files are somebody's text: on a terminal, their control
		// characters but the tab are shown, not obeyed.
		if isTerminal(e.stdout) {
			lines := strings.Split(text, "\n")
			for i := range lines {
				lines[i] = plain(lines[i])
			}
			text = strings.Join(lines, "\n")
		}
		e.printf("%s", text)
	default:
		cannot(err)
	}
}

func runMergeConf(e *env, files []string) int {
	keep, use := e.opts.has("keep"), e.opts.has("use-new")
	if keep && use {
		e.errorf("merge-conf: --keep or --use-new, not both")
		return exitUsage
	}
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	// What changes files takes the lock before it looks at them.
	if (keep || use || stdinTerminal(e.stdin)) && !e.opts.has("dry-run") && !e.opts.has("json") {
		unlock, rv := e.lock(h.Rootdir)
		if rv != exitOK {
			return rv
		}
		defer unlock()
	}
	cur, _, err := e.snapshot()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	list := pendingConf(h, cur.Names())
	if len(files) > 0 {
		var named []confMerge
		for _, f := range files {
			i := slices.IndexFunc(list, func(c confMerge) bool { return c.File == filepath.Clean(f) })
			if i < 0 {
				e.errorf("merge-conf: %s has no new version waiting (\"slxbps check --conf-files\" lists the files that have)", f)
				return int(syscall.ENOENT)
			}
			if !slices.ContainsFunc(named, func(c confMerge) bool { return c.File == list[i].File }) {
				named = append(named, list[i])
			}
		}
		list = named
	}
	if e.opts.has("json") {
		if keep || use {
			e.errorf("merge-conf: --json lists, and takes neither --keep nor --use-new")
			return exitUsage
		}
		if list == nil {
			list = []confMerge{}
		}
		return e.jsonOut(list)
	}
	if len(list) == 0 {
		e.printf("No configuration file has a new version waiting.\n")
		return exitOK
	}
	ask := !keep && !use && stdinTerminal(e.stdin) && !e.opts.has("dry-run")
	if (keep || use || ask) && !e.opts.has("dry-run") {
		if rv := e.writable(filepath.Join(h.Rootdir, filepath.Dir(list[0].File))); rv != exitOK {
			return rv
		}
	}
	in := bufio.NewReader(e.stdin)
	status := exitOK
	for i, c := range list {
		if i > 0 {
			e.printf("\n")
		}
		// The directory is opened before the question and what the answer
		// asks for is done in it, whatever its path leads to by then.
		dir, err := confDir(h.Rootdir, c.File)
		if err != nil {
			// A directory on the way that this user may not read is not
			// a link out of the root directory.
			if _, serr := os.Stat(filepath.Join(h.Rootdir, filepath.Dir(c.File))); serr == nil && !errors.Is(err, os.ErrPermission) {
				e.errorf("%s is out of the root directory, through a link: it is left as it is, with %s", c.File, strings.Join(c.New, " "))
			} else {
				e.errorf("%s: %v", c.File, err)
			}
			status = exitFailure
			continue
		}
		var st unix.Stat_t
		if err := unix.Fstatat(int(dir.Fd()), filepath.Base(c.File), &st, unix.AT_SYMLINK_NOFOLLOW); err == nil && st.Mode&unix.S_IFMT != unix.S_IFREG {
			e.errorf("%s is not a regular file: it is left as it is, with %s", c.File, strings.Join(c.New, " "))
			status = exitFailure
			dir.Close()
			continue
		}
		if !keep && !use {
			e.showConfDiff(h.Rootdir, dir, c)
		}
		what := ""
		switch {
		case keep:
			what = "k"
		case use:
			what = "u"
		case ask:
			for {
				e.printf("%s: keep yours (k), use the new one (u), or leave both (l)? [l] ", c.File)
				line, err := in.ReadString('\n')
				what = strings.ToLower(strings.TrimSpace(line))
				if what == "k" || what == "u" || what == "l" || what == "" || err != nil {
					break
				}
			}
		}
		err = nil
		switch {
		case what == "k" && e.opts.has("dry-run"):
			e.printf("%s: yours would be kept, and %s removed.\n", c.File, strings.Join(c.New, " "))
		case what == "u" && e.opts.has("dry-run"):
			e.printf("%s: %s would take its place, yours kept as %s.old.\n", c.File, c.Newest, c.File)
		case what == "k":
			if err = removeNew(dir, c, ""); err == nil {
				e.printf("%s: yours is kept; %s removed.\n", c.File, strings.Join(c.New, " "))
			}
		case what == "u":
			var kept string
			if kept, err = useNew(dir, c); err == nil && kept != "" {
				e.printf("%s: the new version is in place; yours is %s.\n", c.File, kept)
			} else if err == nil {
				e.printf("%s: the new version is in place.\n", c.File)
			}
		case ask:
			e.printf("%s: both are left.\n", c.File)
		}
		dir.Close()
		if err != nil {
			e.errorf("%s: %v", c.File, err)
			status = exitFailure
		}
	}
	if !keep && !use && !ask {
		e.printf("\nNothing was changed: \"slxbps merge-conf --keep\" or \"--use-new\", with the files named or not, does it; on a terminal each is asked.\n")
	}
	return status
}
