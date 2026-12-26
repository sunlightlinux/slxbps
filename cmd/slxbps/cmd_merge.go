package main

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"syscall"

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

// useNew puts the new version in place of the file at path, under
// root, and returns where yours is kept. Yours is linked first as
// FILE.old, or FILE.old.1, .2 and on when that is taken: nothing of the
// admin's is removed. The new version takes the mode and the owner of
// yours, which may keep secrets from others, and is then renamed over
// it, so that the file is never missing; the other new versions are
// removed.
func useNew(root string, c confMerge) (string, error) {
	path := filepath.Join(root, c.File)
	newest := filepath.Join(root, c.Newest)
	// Both were looked at before the question, and whoever may write in
	// their directory may have put a link there since: the new version is
	// opened as the file it is, and its mode and owner set through that.
	nf, err := os.OpenFile(newest, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", err
	}
	defer nf.Close()
	fi, err := nf.Stat()
	if err != nil || !fi.Mode().IsRegular() {
		return "", errors.New(c.Newest + " is not a regular file")
	}
	// A hard link is a regular file too, and the same one as a file
	// elsewhere, which would get the mode and the owner. XBPS writes the
	// new version as a file of one name.
	if st, ok := fi.Sys().(*syscall.Stat_t); !ok || st.Nlink != 1 {
		return "", errors.New(c.Newest + " is a hard link, the same file as one elsewhere")
	}
	kept := ""
	if fi, err := os.Lstat(path); err == nil {
		if !fi.Mode().IsRegular() {
			return "", errors.New("not a regular file any more")
		}
		for n := 0; ; n++ {
			kept = c.File + ".old"
			if n > 0 {
				kept += "." + strconv.Itoa(n)
			}
			err := os.Link(path, filepath.Join(root, kept))
			if err == nil {
				break
			}
			if !errors.Is(err, os.ErrExist) || n == 99 {
				return "", err
			}
		}
		if err := nf.Chmod(fi.Mode().Perm()); err != nil {
			return "", err
		}
		if st, ok := fi.Sys().(*syscall.Stat_t); ok {
			if err := nf.Chown(int(st.Uid), int(st.Gid)); err != nil {
				return "", err
			}
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	if err := os.Rename(newest, path); err != nil {
		return "", err
	}
	return kept, removeNew(root, c, c.Newest)
}

// removeNew removes the new versions of a file, but the one kept.
func removeNew(root string, c confMerge, keep string) error {
	for _, n := range c.New {
		if n == keep {
			continue
		}
		if err := os.Remove(filepath.Join(root, n)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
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
// its labels the paths on the system.
func (e *env) showConfDiff(root string, c confMerge) {
	cmd := exec.Command("diff", "-u", "--label", c.File, "--label", c.Newest, filepath.Join(root, c.File), filepath.Join(root, c.Newest))
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	var exit *exec.ExitError
	switch {
	case err == nil:
		e.printf("%s: the new version is the same as yours.\n", c.File)
	case errors.As(err, &exit) && exit.ExitCode() == 1:
		e.printf("%s", out.String())
	default:
		e.printf("%s: cannot be compared with %s here (%v): \"diff -u\" them by hand.\n", c.File, c.Newest, err)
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
		defer e.lock(h.Rootdir)()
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
		if !inRoot(e, filepath.Join(h.Rootdir, c.File)) {
			e.errorf("%s is out of the root directory, through a link: it is left as it is, with %s", c.File, strings.Join(c.New, " "))
			status = exitFailure
			continue
		}
		if fi, err := os.Lstat(filepath.Join(h.Rootdir, c.File)); err == nil && !fi.Mode().IsRegular() {
			e.errorf("%s is not a regular file: it is left as it is, with %s", c.File, strings.Join(c.New, " "))
			status = exitFailure
			continue
		}
		if !keep && !use {
			e.showConfDiff(h.Rootdir, c)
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
		var err error
		switch {
		case what == "k" && e.opts.has("dry-run"):
			e.printf("%s: yours would be kept, and %s removed.\n", c.File, strings.Join(c.New, " "))
		case what == "u" && e.opts.has("dry-run"):
			e.printf("%s: %s would take its place, yours kept as %s.old.\n", c.File, c.Newest, c.File)
		case what == "k":
			if err = removeNew(h.Rootdir, c, ""); err == nil {
				e.printf("%s: yours is kept; %s removed.\n", c.File, strings.Join(c.New, " "))
			}
		case what == "u":
			var kept string
			if kept, err = useNew(h.Rootdir, c); err == nil && kept != "" {
				e.printf("%s: the new version is in place; yours is %s.\n", c.File, kept)
			} else if err == nil {
				e.printf("%s: the new version is in place.\n", c.File)
			}
		case ask:
			e.printf("%s: both are left.\n", c.File)
		}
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
