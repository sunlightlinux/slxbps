package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

func init() {
	register(&command{
		name: "repack", group: "Maintenance", operand: "PACKAGE...",
		summary: "Make package files of installed packages, to go back to them later",
		long: "Makes, for each installed package named, a package file of the version\n" +
			"that is installed, out of its files as they are on the system, and keeps\n" +
			"it where \"history --takeback\" and \"--undo\" look when neither a repository\n" +
			"nor the cache has that version any more. --repack, given to upgrade,\n" +
			"install, remove, autoremove or remove-orphans, does it for what that\n" +
			"operation is about to replace or remove.\n" +
			"\n" +
			"A package is made only when it is the one that was installed: every file\n" +
			"must have the contents the package database has recorded, and every link\n" +
			"lead where the package had it. One with a missing or changed file, a\n" +
			"changed configuration file among them, is refused: the original is gone,\n" +
			"and a package made of the change would pass it for the original. Nothing\n" +
			"is made where that build is there already: a kept file of it, or the\n" +
			"file that was installed, in the cache with a signature that counts.\n" +
			"\n" +
			"The files are not signed; they are readable by root only, and taken on\n" +
			"the word of the package database they were made from.",
		min: 1, max: -1,
		run: runRepack,
	})
}

func runRepack(e *env, names []string) int {
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	// Before the database is read: what is repacked is what is
	// installed once no other slxbps is at work.
	unlock, lrv := e.lock(h.Rootdir)
	if lrv != exitOK {
		return lrv
	}
	defer unlock()
	if rv := h.PkgdbInit(); rv != 0 {
		e.errorf("cannot read the package database: %s", xbps.Strerror(rv))
		return exitFailure
	}
	for _, n := range names {
		if h.PkgdbGetPkg(n) == nil {
			e.errorf("repack: %s is not installed; nothing was made", n)
			return int(syscall.ENOENT)
		}
	}
	rv := exitOK
	for _, n := range names {
		file, made, err := repack(h, n)
		switch {
		case err != nil:
			e.errorf("%s: not repacked: %v", n, err)
			rv = exitFailure
		case made:
			e.printf("%s: made %s\n", n, file)
		default:
			e.printf("%s: %s is there already\n", n, file)
		}
	}
	return rv
}

// repackBefore makes package files of the installed versions that the
// run of tool, xbps-install or xbps-remove, with args is about to
// replace or remove, where
// there is nothing to go back to them with. It is told by the dry run
// of that command, whose status it returns. A package that cannot be
// repacked is said and the others go on: the upgrade is what was asked
// for. The caller holds the lock.
func repackBefore(e *env, tool string, args []string) int {
	// What the dry run complains of, the run itself will say.
	var both both
	if rv := e.run(tool, append([]string{"-n"}, args...), &both); rv != 0 {
		return rv
	}
	out := both.String()
	h, err := e.handle()
	if err != nil {
		return exitOK
	}
	if rv := h.PkgdbInit(); rv != 0 {
		return exitOK
	}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) < 4 {
			continue
		}
		// A line is "pkgver action ...": the version that will be
		// there, or the one removed. Whatever the action is called
		// (a forced downgrade is a "reinstall"), the installed
		// version goes when it is removed or is another one; and a
		// reinstallation of the version itself may bring another
		// build of it.
		name, ok := xbps.PkgName(f[0])
		if !ok {
			continue
		}
		// "hold" has the version of the repositories, as "update"
		// has, of a package that stays as it is: xbps_transaction_
		// store() is given the repository's dictionary for both.
		d := h.PkgdbGetPkg(name)
		if d == nil || f[1] == "hold" || (f[1] != "remove" && f[1] != "reinstall" && d.Str("pkgver") == f[0]) {
			continue
		}
		repackSaying(e, h, name)
	}
	return exitOK
}

// repackSaying repacks an installed package that is about to go, and
// says what came of it: the operation goes on either way.
func repackSaying(e *env, h *xbps.Handle, name string) {
	switch file, made, err := repack(h, name); {
	case err != nil:
		e.errorf("%s: not repacked: %v", name, err)
	case made:
		e.printf("Kept %s\n", filepath.Base(file))
	}
}

// repackPrefix begins the name of a package file being made.
const repackPrefix = ".repack-"

// pkgdbOnly are the keys an entry of the package database has that
// the package's own properties do not: what the repository index adds
// (the file's hash and size), what the installation adds, the scripts,
// which the package carries as files, and the user's marks.
var pkgdbOnly = []string{
	"automatic-install", "filename-sha256", "filename-size", "hold",
	"install-date", "install-script", "metafile-sha256", "remove-script",
	"repolock", "repository", "state",
}

// repack makes the package file of the installed package pkg, a name
// or what else the package database finds a package by, in the
// directory of kept files, and returns its path. made is false when
// a file to go back with was there already; that one is returned.
func repack(h *xbps.Handle, pkg string) (file string, made bool, err error) {
	d := h.PkgdbGetPkg(pkg)
	if d == nil {
		return "", false, errors.New("not installed")
	}
	pkgver, arch := d.Str("pkgver"), d.Str("architecture")
	version, ok := xbps.PkgVersion(pkgver)
	name, ok2 := xbps.PkgName(pkgver)
	if !ok || !ok2 || !plainName(name) ||
		strings.ContainsAny(pkgver, "/\x00") || (arch != h.Arch() && arch != "noarch") {
		return "", false, fmt.Errorf("the package database has it as %q for %q", pkgver, arch)
	}
	if state, _ := d.GetString("state"); state != "installed" {
		return "", false, fmt.Errorf("it is not fully installed (%s)", state)
	}

	// The list of files as it was unpacked: the database has its hash.
	var filesd *plist.Dict
	var rawFiles []byte
	metafile := filepath.Join(h.Metadir, "."+name+"-files.plist")
	switch want, has := d.GetString("metafile-sha256"); {
	case has:
		if rawFiles, err = os.ReadFile(metafile); err != nil {
			return "", false, err
		}
		if sum := sha256.Sum256(rawFiles); hex.EncodeToString(sum[:]) != want {
			return "", false, errors.New("its list of files is not the one that was installed")
		}
		if filesd, err = plist.InternalizeDict(rawFiles); err != nil {
			return "", false, fmt.Errorf("its list of files cannot be read: %v", err)
		}
	default:
		// A package without files has no list.
		if _, err := os.Lstat(metafile); err == nil {
			return "", false, errors.New("the package database has no hash of its list of files")
		}
		filesd = plist.NewDict()
		rawFiles = plist.Externalize(filesd)
	}

	// A file that is there serves only if it is this build: a version
	// may have been built again and installed over itself. The signed
	// package of the cache must be the very file that was unpacked;
	// a kept one that, or one with this list of files, as an earlier
	// repack of this installation has.
	unpacked := d.Str("filename-sha256")
	if cached := cachedPackage(h, pkgver); cached != "" && unpacked != "" &&
		xbps.FileSHA256Check(cached, unpacked) == 0 && signedByTrustedKey(h, cached) {
		return cached, false, nil
	}
	if kept := keptPackage(h, pkgver, ""); kept != "" && unpacked != "" && xbps.FileSHA256Check(kept, unpacked) == 0 {
		return kept, false, nil
	}
	sum := sha256.Sum256(plist.Externalize(filesd))
	if kept := keptPackage(h, pkgver, hex.EncodeToString(sum[:])); kept != "" {
		return kept, false, nil
	}

	props := d.Copy()
	for _, k := range pkgdbOnly {
		props.Remove(k)
	}
	props.SetString("pkgname", name)
	props.SetString("version", version)

	dir := keptDir(h)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", false, err
	}
	// What an interrupted repack left: only the holder of the lock
	// makes these, and the caller holds it. Mode 0600 from the start:
	// a package may have files that not everybody may read.
	clearStale(dir, repackPrefix)
	out, err := os.CreateTemp(dir, repackPrefix+"*")
	if err != nil {
		return "", false, err
	}
	tmp := out.Name()
	defer func() {
		if !made {
			os.Remove(tmp)
		}
	}()
	err = writePackage(h, out, d, props, rawFiles, filesd)
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return "", false, err
	}
	// Read back: what was written is that package.
	back, err := xbps.ArchiveFetchPlist(tmp, "/props.plist")
	if err != nil || back.Str("pkgver") != pkgver || back.Str("architecture") != arch {
		return "", false, errors.New("the file made cannot be read back as that package")
	}
	// A file of another build under this name makes room and stays.
	file = filepath.Join(dir, pkgver+"."+arch+".xbps")
	setAside(file)
	if err := os.Rename(tmp, file); err != nil {
		return "", false, err
	}
	return file, true, nil
}

// writePackage writes the binary package: the scripts, the properties,
// the list of files, then the files and links of the list, read from
// the root directory. Each regular file is hashed as it is written
// and must be what the list says, unless the package calls it mutable.
func writePackage(h *xbps.Handle, out *os.File, d, props *plist.Dict, rawFiles []byte, filesd *plist.Dict) error {
	ar, err := xbps.NewArchiveWriter(out, "zstd")
	if err != nil {
		return err
	}
	// File names are bytes, whatever the locale of this run: one that
	// is UTF-8 is written as it is, as the package had it.
	ar.LocaleUTF8 = true
	fail := func(what string) error {
		if s, ok := ar.ErrorString(); ok {
			return fmt.Errorf("%s: %s", what, s)
		}
		return fmt.Errorf("%s: cannot be written", what)
	}
	meta := func(name string, buf []byte, mode uint32) error {
		if rv := xbps.ArchiveAppendBuf(ar, buf, name, mode, "root", "root"); rv != 0 {
			return fail(name)
		}
		return nil
	}
	for _, s := range [][2]string{{"install-script", "./INSTALL"}, {"remove-script", "./REMOVE"}} {
		if data, ok := d.Get(s[0]).(plist.Data); ok {
			if err := meta(s[1], data, 0o750); err != nil {
				return err
			}
		}
	}
	if err := meta("./props.plist", plist.Externalize(props), 0o644); err != nil {
		return err
	}
	if err := meta("./files.plist", rawFiles, 0o644); err != nil {
		return err
	}

	resolver := xbps.NewArchiveLinkResolver()
	buf := make([]byte, 64<<10)
	for _, kind := range []string{"files", "conf_files", "links"} {
		arr := filesd.GetArray(kind)
		for i := 0; i < arr.Len(); i++ {
			fd, _ := arr.Get(i).(*plist.Dict)
			if fd == nil {
				return fmt.Errorf("its list of files has an entry that is no dictionary")
			}
			name := fd.Str("file")
			if !strings.HasPrefix(name, "/") || filepath.Clean(name) != name {
				return fmt.Errorf("its list of files has the path %q", name)
			}
			path := filepath.Join(h.Rootdir, name)
			var st unix.Stat_t
			var f *os.File
			if kind == "links" {
				if err := unix.Lstat(path, &st); err != nil {
					return fmt.Errorf("%s: %v", name, err)
				}
			} else {
				// What is opened is what is looked at: not a link,
				// and not something put there since that would
				// keep the open waiting.
				fd, err := unix.Open(path, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
				if err == unix.ELOOP {
					return fmt.Errorf("%s: is no longer a regular file", name)
				}
				if err != nil {
					return fmt.Errorf("%s: %v", name, err)
				}
				f = os.NewFile(uintptr(fd), path)
				if err := unix.Fstat(fd, &st); err != nil {
					f.Close()
					return fmt.Errorf("%s: %v", name, err)
				}
			}
			entry := &xbps.ArchiveEntry{
				Pathname:  "." + name,
				Filetype:  st.Mode & unix.S_IFMT,
				Perm:      st.Mode & 0o7777,
				UID:       int64(st.Uid),
				GID:       int64(st.Gid),
				Size:      st.Size,
				Mtime:     int64(st.Mtim.Sec),
				MtimeNsec: int64(st.Mtim.Nsec),
				Dev:       uint64(st.Dev),
				Ino:       st.Ino,
				Nlink:     uint64(st.Nlink),
			}
			if kind == "links" {
				if entry.Filetype != xbps.AEIFLNK {
					return fmt.Errorf("%s: is no longer a symbolic link", name)
				}
				if entry.Symlink, err = os.Readlink(path); err != nil {
					return fmt.Errorf("%s: %v", name, err)
				}
				// As xbps-pkgdb compares them.
				if tgt := fd.Str("target"); tgt != "" {
					if now, ok := h.SymlinkTarget(path, tgt); !ok || now != tgt {
						return fmt.Errorf("%s: the link does not lead where the package had it (%s)", name, tgt)
					}
				}
				entry.Size = 0
				if ar.WriteHeader(entry) != xbps.ArchiveOK {
					return fail(name)
				}
				continue
			}
			if entry.Filetype != xbps.AEIFREG {
				f.Close()
				return fmt.Errorf("%s: is no longer a regular file", name)
			}
			// A file with several names is written once; the others
			// are links to it and have no data, but are still checked.
			resolver.Linkify(entry)
			if ar.WriteHeader(entry) != xbps.ArchiveOK {
				f.Close()
				return fail(name)
			}
			sum := sha256.New()
			var n int64
			for {
				r, rerr := f.Read(buf)
				if r > 0 {
					sum.Write(buf[:r])
					n += int64(r)
					if entry.Hardlink == "" {
						if n > st.Size {
							f.Close()
							return fmt.Errorf("%s: changed while it was read", name)
						}
						if w, _ := ar.Write(buf[:r]); w != r {
							f.Close()
							return fail(name)
						}
					}
				}
				if rerr == io.EOF {
					break
				}
				if rerr != nil {
					f.Close()
					return fmt.Errorf("%s: %v", name, rerr)
				}
			}
			f.Close()
			if n != st.Size {
				return fmt.Errorf("%s: changed while it was read", name)
			}
			mutable, _ := fd.GetBool("mutable")
			if want := fd.Str("sha256"); !mutable && hex.EncodeToString(sum.Sum(nil)) != want {
				if kind == "conf_files" {
					return fmt.Errorf("%s: the configuration file was changed since the installation", name)
				}
				return fmt.Errorf("%s: is not the file that was installed", name)
			}
		}
	}
	if ar.Close() != xbps.ArchiveOK {
		return fail("the package file")
	}
	return nil
}
