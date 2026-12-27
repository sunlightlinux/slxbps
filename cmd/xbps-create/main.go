// xbps-create makes a binary package out of a directory. Port of
// bin/xbps-create.
package main

import (
	"crypto/rand"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/sunlightlinux/slxbps/internal/ccrash"
	"github.com/sunlightlinux/slxbps/internal/cpath"
	"github.com/sunlightlinux/slxbps/internal/cstdio"
	"github.com/sunlightlinux/slxbps/internal/getopt"
	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

const progname = "xbps-create"

const pathMax = 4096

type entryType int

const (
	entryMetadata entryType = iota + 1
	entryLinks
	entryDirs
	entryFiles
	entryConfFiles
)

// xentry is struct xentry: one thing found under destdir.
type xentry struct {
	size      uint64
	typ       entryType
	file      string // "./usr/bin/foo"
	target    string
	hasTarget bool
	sha256    string
	inode     uint64
}

var (
	xentries  []*xentry
	instsize  uint64
	pkgPropsd *plist.Dict
	pkgFilesd *plist.Dict
	destdir   string
)

func usage(fail bool) {
	fmt.Fprintf(cstdio.Out,
		"Usage: %s [OPTIONS] -A <arch> -n <pkgver> -s \"<desc>\" destdir\n\n"+
			"OPTIONS\n"+
			" -A, --architecture   Package architecture (e.g: noarch, i686, etc)\n"+
			" -B, --built-with     Package builder string (e.g: xbps-src-30)\n"+
			" -C, --conflicts      Conflicts (blank separated list, e.g: 'foo>=2.0 blah<=2.0')\n"+
			" -c, --changelog      Changelog URL\n"+
			" -D, --dependencies   Dependencies (blank separated list, e.g: 'foo>=1.0_1 blah<2.1')\n"+
			" -F, --config-files   Configuration files (blank separated list,\n"+
			"                      e.g '/etc/foo.conf /etc/foo-blah.conf')\n"+
			" -H, --homepage       Homepage\n"+
			" -h, --help           Show usage\n"+
			" -l, --license        License\n"+
			" -M, --mutable-files  Mutable files list (blank separated list,\n"+
			"                      e.g: '/usr/lib/foo /usr/bin/blah')\n"+
			" -m, --maintainer     Maintainer\n"+
			" -n, --pkgver         Package name/version tuple (e.g `foo-1.0_1')\n"+
			" -P, --provides       Provides (blank separated list, e.g: 'foo-9999 blah-1.0')\n"+
			" -p, --preserve       Enable package preserve boolean\n"+
			" -q, --quiet          Work silently\n"+
			" -R, --replaces       Replaces (blank separated list, e.g: 'foo>=1.0 blah<2.0')\n"+
			" -r, --reverts        Reverts (blank separated list, e.g: '1.0_1 2.0_3')\n"+
			" -S, --long-desc      Long description (80 cols per line)\n"+
			" -s, --desc           Short description (max 80 characters)\n"+
			" -t, --tags           A list of tags/categories (blank separated list)\n"+
			" -V, --version        Show XBPS version\n"+
			" --alternatives       List of available alternatives this pkg provides\n"+
			"                      This expects a blank separated list of <name>:<symlink>:<target>, e.g\n"+
			"                      'vi:/usr/bin/vi:/usr/bin/vim foo:/usr/bin/foo:/usr/bin/blah'\n"+
			" --build-options      A string with the used build options\n"+
			" --compression        Compression format: none, gzip, bzip2, lz4, xz, zstd (default)\n"+
			" --shlib-provides     List of provided shared libraries (blank separated list,\n"+
			"                      e.g 'libfoo.so.1 libblah.so.2')\n"+
			" --shlib-requires     List of required shared libraries (blank separated list,\n"+
			"                      e.g 'libfoo.so.1 libblah.so.2')\n\n"+
			"NOTE:\n"+
			" At least three flags are required: architecture, pkgver and desc.\n\n"+
			"EXAMPLE:\n"+
			" $ %s -A noarch -n foo-1.0_1 -s \"foo pkg\" destdir\n",
		progname, progname)
	if fail {
		cstdio.Exit(1)
	}
	cstdio.Exit(0)
}

// die is die(): the message, and what errno says. Upstream always
// prints the colon, also when errno is 0.
func die(err error, format string, a ...any) {
	msg := ""
	if e := xbps.Errno(err); err != nil && e != 0 {
		msg = xbps.Strerror(e)
	}
	fmt.Fprintf(os.Stderr, "%s: ERROR: %s: %s\n", progname, fmt.Sprintf(format, a...), msg)
	cstdio.Exit(1)
}

func diex(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "%s: ERROR: %s\n", progname, fmt.Sprintf(format, a...))
	cstdio.Exit(1)
}

// dieArchive is die_archive(). An archive without an error has no
// error string, which glibc prints as "(null)".
func dieArchive(ar *xbps.ArchiveWriter, format string, a ...any) {
	s, ok := ar.ErrorString()
	if !ok {
		s = "(null)"
	}
	fmt.Fprintf(os.Stderr, "%s: ERROR: %s: %s\n", progname, fmt.Sprintf(format, a...), s)
	cstdio.Exit(1)
}

// tokens is the strtok_r(s, " ") loop.
func tokens(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ' ' })
}

// processArray is process_array().
func processArray(key, val string, validate func(string) bool) {
	if val == "" {
		return
	}
	array := plist.NewArray()
	if !strings.Contains(val, " ") {
		if validate != nil && !validate(val) {
			diex("%s: invalid value: %s", key, val)
		}
		array.AddString(val)
	} else {
		for _, p := range tokens(val) {
			if validate != nil && !validate(p) {
				diex("%s: invalid value: %s", key, p)
			}
			array.AddString(p)
		}
	}
	pkgPropsd.Set(key, array)
}

// processOneAlternative is process_one_alternative().
func processOneAlternative(altgrname, val string) {
	d := pkgPropsd.GetDict("alternatives")
	if d == nil {
		d = plist.NewDict()
	}
	a := d.GetArray(altgrname)
	if a == nil {
		a = plist.NewArray()
	}
	i := strings.IndexByte(val, ':')
	if i < 0 {
		diex("invalid alternative")
	}
	a.AddString(val[i+1:])
	// A longer name does not fit a key, and the C library leaves the
	// group out: no xbps reads a package with such a key in it.
	if len(altgrname) <= plist.MaxKey {
		d.Set(altgrname, a)
	}
	pkgPropsd.Set("alternatives", d)
}

// processDictOfArrays is process_dict_of_arrays(). The name of the
// group is what strtok(3) finds: colons in front are skipped, while the
// value is everything after the first colon.
//
// Upstream 0.60.7 crashes on an alternative without a name or without a
// colon (a failed assertion, or a segmentation fault); this reports it
// instead, as upstream does after 0.60.7. See doc/divergences.md.
func processDictOfArrays(val string) {
	if val == "" {
		return
	}
	one := func(p string) {
		name := strings.TrimLeft(p, ":")
		if i := strings.IndexByte(name, ':'); i >= 0 {
			name = name[:i]
		}
		if name == "" {
			diex("invalid alternative")
		}
		processOneAlternative(name, p)
	}
	if !strings.Contains(val, " ") {
		one(val)
		return
	}
	for _, p := range tokens(val) {
		one(p)
	}
}

// processFile is process_file(): the contents of a regular file of
// destdir as a data object of props.plist.
func processFile(file, key string) {
	f, err := os.Open(file)
	if err != nil {
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		die(err, "lstat: %s", file)
	}
	if !st.Mode().IsRegular() {
		return
	}
	blob := make([]byte, st.Size())
	n := 0
	for n < len(blob) {
		m, err := f.Read(blob[n:])
		n += m
		if err != nil {
			break
		}
	}
	pkgPropsd.Set(key, plist.Data(blob))
}

func entryIsConfFile(file string) bool {
	for _, s := range pkgPropsd.GetArray("conf_files").Strings() {
		if s == file {
			return true
		}
	}
	return false
}

func realpath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}

// ftwCb is ftw_cb(). The working directory is destdir.
func ftwCb(fpath string, sb *unix.Stat_t) {
	switch fpath {
	case ".", "./INSTALL.msg", "./REMOVE.msg", "./props.plist", "./files.plist",
		"./flist", "./rdeps", "./shlib-provides", "./shlib-requires":
		// Metadata files generated by xbps-src.
		return
	}
	filep := fpath[1:]
	xe := &xentry{file: fpath}

	if fpath == "./INSTALL" || fpath == "./REMOVE" {
		xe.typ = entryMetadata
		xentries = append(xentries, xe)
		return
	}

	switch sb.Mode & unix.S_IFMT {
	case unix.S_IFLNK:
		xe.typ = entryLinks
		buf, err := os.Readlink(fpath)
		if err != nil || len(buf) >= pathMax {
			die(err, "readlink: %s", fpath)
		}
		xe.hasTarget = true
		switch {
		case strings.Contains(buf, "./"):
			p, err := realpath(fpath)
			if err != nil {
				// Points to a file that is not here, which might
				// be provided by another package: keep the target.
				xe.target = xbps.SanitizePath(buf)
				break
			}
			// Upstream resolves destdir from inside destdir, so
			// a relative one is not found (or names something
			// else).
			p2, err := realpath(destdir)
			if err != nil {
				die(err, "failed to sanitize destdir %s: %s", destdir, xbps.Strerror(xbps.Errno(err)))
			}
			// What follows destdir in the resolved path. Upstream
			// reads past the end of the string when the path is
			// the shorter one; nothing is there to keep.
			p3 := ""
			if len(p2) <= len(p) {
				p3 = p[len(p2):]
			}
			xe.target = xbps.SanitizePath(p3)
		case !strings.HasPrefix(buf, "/"):
			xe.target = xbps.SanitizePath(cpath.Dirname(filep) + "/" + buf)
		default:
			xe.target = xbps.SanitizePath(buf)
		}
	case unix.S_IFREG:
		// A hard link to a file already seen does not count twice.
		hlink := false
		if sb.Nlink > 1 {
			for _, xep := range xentries {
				if xep.inode == sb.Ino {
					hlink = true
					break
				}
			}
		}
		if !hlink {
			instsize += uint64(sb.Size)
		}
		if entryIsConfFile(filep) {
			xe.typ = entryConfFiles
		} else {
			xe.typ = entryFiles
		}
		sum, err := xbps.FileSHA256(fpath)
		if err != nil {
			die(err, "failed to process hash for: %s", fpath)
		}
		xe.sha256 = sum
		xe.inode = sb.Ino
		xe.size = uint64(sb.Size)
	case unix.S_IFDIR:
		xe.typ = entryDirs
	case unix.S_IFIFO:
		die(nil, "cannot package fifo %s", fpath)
	case unix.S_IFSOCK:
		die(nil, "cannot package socket %s", fpath)
	default:
		die(nil, "cannot package %s", fpath)
	}
	xentries = append(xentries, xe)
}

// walkDir is walk_dir(): the names of a directory from the last to the
// first, a directory's contents before the directory itself.
//
// Upstream sorts with alphasort(3), that is with the collation of the
// locale; this sorts by bytes, which is what the C, POSIX and C.UTF-8
// locales do.
func walkDir(path string) error {
	f, err := os.Open(path)
	if err != nil {
		die(err, "scandir")
	}
	names, err := f.Readdirnames(-1)
	f.Close()
	if err != nil {
		die(err, "scandir")
	}
	sort.Strings(names)
	for i := len(names) - 1; i >= 0; i-- {
		if len(path)+len(names[i])+1 >= pathMax-1 {
			return syscall.ENAMETOOLONG
		}
		tmpPath := path + "/" + names[i]
		var sb unix.Stat_t
		if err := unix.Lstat(tmpPath, &sb); err != nil {
			die(err, "lstat: %s", tmpPath)
		}
		if sb.Mode&unix.S_IFMT == unix.S_IFDIR {
			if err := walkDir(tmpPath); err != nil {
				return err
			}
		}
		ftwCb(tmpPath, &sb)
	}
	return nil
}

// processXentry is process_xentry(): the array of files.plist for one
// type, in the order of the directory tree.
func processXentry(typ entryType, key string, mutableFiles string) {
	a := plist.NewArray()
	found := false
	mutable := tokens(mutableFiles)
	for i := len(xentries) - 1; i >= 0; i-- {
		xe := xentries[i]
		if xe.typ != typ {
			continue
		}
		found = true
		d := plist.NewDict()
		p := xe.file[1:]
		for _, tok := range mutable {
			if tok == p {
				d.SetBool("mutable", true)
				break
			}
		}
		d.SetString("file", p)
		if xe.hasTarget {
			d.SetString("target", xe.target)
		}
		if xe.sha256 != "" {
			d.SetString("sha256", xe.sha256)
		}
		if xe.size != 0 {
			d.Set("size", plist.Uint(xe.size))
		}
		a.Add(d)
	}
	if found {
		pkgFilesd.Set(key, a)
	}
}

// processDestdir is process_destdir().
func processDestdir(mutableFiles string) {
	if err := walkDir("."); err != nil {
		die(err, "failed to process destdir files (nftw)")
	}
	processXentry(entryFiles, "files", mutableFiles)
	processXentry(entryConfFiles, "conf_files", "")
	processXentry(entryLinks, "links", "")
	processXentry(entryDirs, "dirs", "")
}

// writeEntry is write_entry().
func writeEntry(ar *xbps.ArchiveWriter, entry *xbps.ArchiveEntry) {
	target := entry.Pathname
	if ar.WriteHeader(entry) != xbps.ArchiveOK {
		dieArchive(ar, "archive_write_header: %s", target)
	}
	// Only regular files can have data.
	if entry.Filetype != xbps.AEIFREG || entry.Size == 0 {
		return
	}
	name := entry.SourcePath
	f, err := os.Open(name)
	if err != nil {
		die(err, "cannot open: %s", name)
	}
	buf := make([]byte, 65536)
	for {
		n, err := f.Read(buf)
		if n > 0 {
			if w, _ := ar.Write(buf[:n]); w != n {
				dieArchive(ar, "archive_write_data: %s", target)
			}
		}
		if err != nil {
			if err != io.EOF {
				die(err, "cannot open: %s", name)
			}
			break
		}
	}
	f.Close()
}

// processEntryFile is process_entry_file().
func processEntryFile(ar *xbps.ArchiveWriter, resolver *xbps.ArchiveLinkResolver, xe *xentry, filematch string) {
	if filematch != "" && xe.file != filematch {
		return
	}
	path := xbps.PathJoin(destdir, xe.file)
	if len(path) >= pathMax {
		die(syscall.ENOBUFS, "xbps_path_join")
	}
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		die(err, "lstat: %s", xe.file)
	}

	// What belongs to whoever builds the package belongs to root in
	// it. The names are compared after the numbers were changed, so
	// they are set only for a build by root.
	euid, egid := uint32(os.Geteuid()), uint32(os.Getegid())
	if st.Uid == euid {
		st.Uid = 0
	}
	if st.Gid == egid {
		st.Gid = 0
	}
	entry := &xbps.ArchiveEntry{
		Pathname:   xe.file,
		Filetype:   st.Mode & unix.S_IFMT,
		Perm:       st.Mode & 07777,
		UID:        int64(st.Uid),
		GID:        int64(st.Gid),
		Size:       st.Size,
		Mtime:      int64(st.Mtim.Sec),
		MtimeNsec:  int64(st.Mtim.Nsec),
		Dev:        uint64(st.Dev),
		Ino:        st.Ino,
		Nlink:      uint64(st.Nlink),
		RdevMajor:  int64(unix.Major(uint64(st.Rdev))),
		RdevMinor:  int64(unix.Minor(uint64(st.Rdev))),
		SourcePath: path,
	}
	if st.Uid == euid {
		entry.Uname = "root"
	}
	if st.Gid == egid {
		entry.Gname = "root"
	}
	if entry.Filetype == xbps.AEIFLNK {
		buf, err := os.Readlink(path)
		if err != nil || len(buf) >= pathMax {
			die(err, "readlink: %s", xe.file)
		}
		entry.Symlink = buf
	}
	resolver.Linkify(entry)
	writeEntry(ar, entry)
}

// processArchive is process_archive().
func processArchive(ar *xbps.ArchiveWriter, resolver *xbps.ArchiveLinkResolver, pkgver string, quiet bool) {
	// The scripts first, in the order the walk found them.
	for _, xe := range xentries {
		processEntryFile(ar, resolver, xe, "./INSTALL")
		processEntryFile(ar, resolver, xe, "./REMOVE")
	}
	pkgPropsd.Set("installed_size", plist.Uint(instsize))

	xbps.ArchiveAppendBuf(ar, plist.Externalize(pkgPropsd), "./props.plist", 0644, "root", "root")
	xbps.ArchiveAppendBuf(ar, plist.Externalize(pkgFilesd), "./files.plist", 0644, "root", "root")

	for _, xe := range xentries {
		if xe.typ == entryMetadata || xe.typ == entryDirs {
			continue
		}
		if !quiet {
			cstdio.Printf("%s: adding `%s' ...\n", pkgver, xe.file)
			cstdio.Flush()
		}
		processEntryFile(ar, resolver, xe, "")
	}
}

// localeUTF8 says whether setlocale(LC_ALL, "") gives a locale whose
// character set is UTF-8. Every category takes its locale from LC_ALL,
// its own variable or LANG; if one of them names a locale that is not
// installed, setlocale fails and the program stays in the C locale.
// Character sets other than UTF-8 are taken as C's, where libarchive
// translates nothing but ASCII.
func localeUTF8() bool {
	exists := func(name string) (ok, utf8 bool) {
		if name == "" || name == "C" || name == "POSIX" {
			return true, false
		}
		if strings.Contains(name, "/") {
			return false, false
		}
		base, _, _ := strings.Cut(name, "@")
		lang, codeset, _ := strings.Cut(base, ".")
		utf8 = strings.ToLower(strings.ReplaceAll(codeset, "-", "")) == "utf8"
		if lang == "C" && utf8 {
			return true, true // built into glibc
		}
		for _, p := range []string{"/usr/lib/locale/" + name, "/usr/lib/locale/" + lang + ".utf8", "/usr/lib/locale/locale-archive"} {
			if _, err := os.Stat(p); err == nil {
				return true, utf8
			}
		}
		return false, false
	}
	all, lang := os.Getenv("LC_ALL"), os.Getenv("LANG")
	ctype := false
	for _, cat := range []string{"LC_CTYPE", "LC_NUMERIC", "LC_TIME", "LC_COLLATE", "LC_MONETARY",
		"LC_MESSAGES", "LC_PAPER", "LC_NAME", "LC_ADDRESS", "LC_TELEPHONE", "LC_MEASUREMENT",
		"LC_IDENTIFICATION"} {
		name := all
		if name == "" {
			name = os.Getenv(cat)
		}
		if name == "" {
			name = lang
		}
		ok, utf8 := exists(name)
		if !ok {
			return false
		}
		if cat == "LC_CTYPE" {
			ctype = utf8
		}
	}
	return ctype
}

// mkstemp is mkstemp(3): the last six X of the template are replaced.
func mkstemp(template string) (*os.File, string, error) {
	const letters = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	prefix := template[:len(template)-6]
	for try := 0; ; try++ {
		var r [6]byte
		if _, err := rand.Read(r[:]); err != nil {
			return nil, "", err
		}
		for i := range r {
			r[i] = letters[int(r[i])%len(letters)]
		}
		name := prefix + string(r[:])
		f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
		if err == nil {
			return f, name, nil
		}
		if !os.IsExist(err) || try > 10000 {
			return nil, name, err
		}
	}
}

func main() {
	ccrash.LikeC()
	p := getopt.New(os.Args, "A:B:C:c:D:F:G:H:hl:M:m:n:P:pqr:R:S:s:t:V", []getopt.Option{
		{Name: "alternatives", HasArg: true, Val: '4'},
		{Name: "architecture", HasArg: true, Val: 'A'},
		{Name: "build-options", HasArg: true, Val: '2'},
		{Name: "built-with", HasArg: true, Val: 'B'},
		{Name: "changelog", HasArg: true, Val: 'c'},
		{Name: "compression", HasArg: true, Val: '3'},
		{Name: "config-files", HasArg: true, Val: 'F'},
		{Name: "conflicts", HasArg: true, Val: 'C'},
		{Name: "dependencies", HasArg: true, Val: 'D'},
		{Name: "desc", HasArg: true, Val: 's'},
		{Name: "help", Val: 'h'},
		{Name: "homepage", HasArg: true, Val: 'H'},
		{Name: "license", HasArg: true, Val: 'l'},
		{Name: "long-desc", HasArg: true, Val: 'S'},
		{Name: "maintainer", HasArg: true, Val: 'm'},
		{Name: "mutable-files", HasArg: true, Val: 'M'},
		{Name: "pkgver", HasArg: true, Val: 'n'},
		{Name: "preserve", Val: 'p'},
		{Name: "provides", HasArg: true, Val: 'P'},
		{Name: "quiet", Val: 'q'},
		{Name: "replaces", HasArg: true, Val: 'R'},
		{Name: "reverts", HasArg: true, Val: 'r'},
		{Name: "shlib-provides", HasArg: true, Val: '0'},
		{Name: "shlib-requires", HasArg: true, Val: '1'},
		{Name: "source-revisions", HasArg: true, Val: 'G'},
		{Name: "sourcepkg", HasArg: true, Val: '5'},
		{Name: "tags", HasArg: true, Val: 't'},
		{Name: "version", Val: 'V'},
	})
	// An empty argument is no argument, so "" is "not given" for all
	// of these.
	var (
		arch, bwith, conflicts, changelog, deps, configFiles, srcrevs string
		homepage, license, mutableFiles, maint, pkgver, provides      string
		replaces, reverts, ldesc, desc, tags, shlibProvides           string
		shlibRequires, buildopts, compression, alternatives           string
		sourcepkg                                                     string
		quiet, preserve                                               bool
	)
	for {
		c, arg := p.Next()
		if c == -1 {
			break
		}
		switch c {
		case 'A':
			arch = arg
		case 'B':
			bwith = arg
		case 'C':
			conflicts = arg
		case 'c':
			changelog = arg
		case 'D':
			deps = arg
		case 'F':
			configFiles = arg
		case 'G':
			srcrevs = arg
		case 'h':
			usage(false)
		case 'H':
			homepage = arg
		case 'l':
			license = arg
		case 'M':
			mutableFiles = arg
		case 'm':
			maint = arg
		case 'n':
			pkgver = arg
		case 'P':
			provides = arg
		case 'p':
			preserve = true
		case 'q':
			quiet = true
		case 'R':
			replaces = arg
		case 'r':
			reverts = arg
		case 'S':
			ldesc = arg
		case 's':
			desc = arg
		case 't':
			tags = arg
		case 'V':
			cstdio.Printf("%s\n", xbps.Relver())
			cstdio.Exit(0)
		case '0':
			shlibProvides = arg
		case '1':
			shlibRequires = arg
		case '2':
			buildopts = arg
		case '3':
			compression = arg
		case '4':
			alternatives = arg
		case '5':
			sourcepkg = arg
		default:
			usage(true)
		}
	}
	args := p.Args()
	if len(args) == 0 {
		usage(true)
	}
	destdir = args[0]

	if pkgver == "" {
		diex("pkgver not set!")
	} else if desc == "" {
		diex("short description not set!")
	} else if arch == "" {
		diex("architecture not set!")
	}

	pkgname, ok := xbps.PkgName(pkgver)
	if !ok {
		diex("invalid pkgver! got `%s' expected `foo-1.0_1'", pkgver)
	}
	version, ok := xbps.PkgVersion(pkgver)
	if !ok {
		diex("invalid pkgver! got `%s' expected `foo-1.0_1'", pkgver)
	}

	st, err := os.Stat(destdir)
	if err != nil {
		die(err, "stat: %s", destdir)
	}
	if !st.IsDir() {
		diex("destdir `%s' is not a directory!", destdir)
	}

	// props.plist
	pkgPropsd = plist.NewDict()
	pkgPropsd.SetString("architecture", arch)
	pkgPropsd.SetString("pkgname", pkgname)
	pkgPropsd.SetString("version", version)
	pkgPropsd.SetString("pkgver", pkgver)
	pkgPropsd.SetString("short_desc", desc)
	for _, o := range []struct{ key, val string }{
		{"homepage", homepage},
		{"license", license},
		{"maintainer", maint},
		{"long_desc", ldesc},
		{"packaged-with", bwith},
		{"source-revisions", srcrevs},
		{"sourcepkg", sourcepkg},
		{"tags", tags},
		{"build-options", buildopts},
		{"changelog", changelog},
	} {
		if o.val != "" {
			pkgPropsd.SetString(o.key, o.val)
		}
	}
	if preserve {
		pkgPropsd.SetBool("preserve", true)
	}

	processArray("run_depends", deps, nil)
	processArray("conf_files", configFiles, nil)
	processArray("conflicts", conflicts, nil)
	processArray("provides", provides, xbps.IsPkgver)
	processArray("replaces", replaces, nil)
	processArray("reverts", reverts, nil)
	processArray("shlib-provides", shlibProvides, nil)
	processArray("shlib-requires", shlibRequires, nil)
	processDictOfArrays(alternatives)

	cwd, err := os.Getwd()
	if err != nil {
		die(err, "getcwd")
	}
	if err := os.Chdir(destdir); err != nil {
		die(err, "chdir: %s", destdir)
	}

	processFile("INSTALL.msg", "install-msg")
	processFile("REMOVE.msg", "remove-msg")

	// files.plist
	pkgFilesd = plist.NewDict()
	processDestdir(mutableFiles)

	if err := os.Chdir(cwd); err != nil {
		die(err, "chdir: %s", cwd)
	}

	// The archive is written to a temporary file, which is left
	// behind by every failure from here on, as upstream's is.
	pkgFile, tname, err := mkstemp(".xbps-pkg-XXXXXXXXX")
	if err != nil {
		die(err, "mkstemp")
	}
	ar, err := xbps.NewArchiveWriter(pkgFile, compression)
	if err != nil {
		diex("unknown compression format %s", compression)
	}
	ar.LocaleUTF8 = localeUTF8()
	resolver := xbps.NewArchiveLinkResolver()

	processArchive(ar, resolver, pkgver, quiet)

	if ar.Close() != xbps.ArchiveOK {
		dieArchive(ar, "archive_write_close: %s", tname)
	}

	// Flush to storage, set the permissions and rename: for whoever
	// looks, the package appears whole.
	binpkg := pkgver + "." + arch + ".xbps"
	unix.Fdatasync(int(pkgFile.Fd()))
	myumask := unix.Umask(0)
	unix.Umask(myumask)
	if err := unix.Fchmod(int(pkgFile.Fd()), uint32(0666&^myumask)); err != nil {
		die(err, "fchmod: %s", tname)
	}
	pkgFile.Close()
	if err := unix.Rename(tname, binpkg); err != nil {
		die(err, "rename: %s to %s", tname, binpkg)
	}
	if !quiet {
		cstdio.Printf("%s: binary package created successfully (%s)\n", pkgver, binpkg)
	}
	cstdio.Exit(0)
}
