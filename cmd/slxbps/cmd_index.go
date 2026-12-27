package main

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// A repository is a directory of package files and an index of them,
// which xbps-rindex keeps in three steps of its own: add files, drop
// from the index what is gone, remove files the index left behind;
// and two more to sign. "index" is the one command for a directory.
//
// What it says it will do is what xbps-rindex does, so the rules
// here are that tool's (index_add.c, index-clean.c, remove-obsoletes.c):
// a package is what its properties say and not what its file is
// called, a version that reverts another counts as the newer, and a
// file is obsolete by its name.

// repoDir is what a directory of packages has, for one architecture:
// its index and its stage as they are, and how the files stand to
// them.
type repoDir struct {
	index, stage map[string]string // name to pkgver
	pubkey       []byte            // the key the repository declares, when it is signed
	add          []string          // files that end up in the index or the stage, by path
	take         []string          // what is given to -a for that: every file taken on the way, in order
	gone         []string          // pkgvers named whose file is not there: -c drops them
	changed      []string          // pkgvers named whose file is not the one indexed: -c -C drops them
	obsolete     []string          // names of the files -r would remove, were -a and -c run
	misnamed     []string          // "FILE holds PKGVER": never found again under that name
	broken       []string          // names of files that are no packages
	named        []string          // paths of the files the index or the stage names
	unsigned     []string          // of those, in a signed repository: without a signature
	stale        []string          // and with one that does not stand with the repository's key
}

// has says whether the index or the stage names that pkgver.
func (d *repoDir) has(name, pkgver string) bool {
	return d.index[name] == pkgver || d.stage[name] == pkgver
}

// lookAtDir reads the index of dir and its package files of the
// architecture of h, and of no architecture.
func lookAtDir(h *xbps.Handle, dir string) (*repoDir, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	d := &repoDir{index: map[string]string{}, stage: map[string]string{}}
	// What the library says of an index or a file it cannot read is
	// said here, as this function's error or as a file that is no
	// package.
	defer func(w io.Writer) { xbps.Stderr = w }(xbps.Stderr)
	xbps.Stderr = io.Discard
	// What is known of each package, the stage before the index, as
	// the tool looks (the stage is read second here, and stays): the
	// dictionary, for what it reverts.
	known := map[string]*plist.Dict{}
	if _, err := os.Stat(filepath.Join(dir, h.Arch()+"-repodata")); err == nil {
		r, rv := h.RepoOpen(dir)
		if r == nil {
			return nil, &os.PathError{Op: "read", Path: filepath.Join(dir, h.Arch()+"-repodata"), Err: rv}
		}
		if key, ok := r.Idxmeta.Get("public-key").(plist.Data); ok {
			d.pubkey = key
		}
		// xbps-rindex -c looks each name up in the index merged with
		// the stage, the stage winning: when that package's file is
		// not there, or (-C) is not the file indexed, the name goes
		// from both.
		dropped := map[string]bool{}
		xbps.DictForeach(r.Idx, func(p *plist.Dict, name string, _ *bool) int {
			file := filepath.Join(dir, p.Str("pkgver")+"."+p.Str("architecture")+".xbps")
			digest, err := fileDigest(file)
			switch {
			case err != nil:
				dropped[name] = true
				for _, part := range []*plist.Dict{r.Index, r.Stage} {
					if q := part.GetDict(name); q != nil {
						d.gone = append(d.gone, q.Str("pkgver"))
					}
				}
			case !strings.EqualFold(p.Str("filename-sha256"), hex.EncodeToString(digest[:])):
				dropped[name] = true
				for _, part := range []*plist.Dict{r.Index, r.Stage} {
					if q := part.GetDict(name); q != nil {
						d.changed = append(d.changed, q.Str("pkgver"))
					}
				}
			}
			return 0
		})
		for _, part := range []struct {
			dict *plist.Dict
			to   map[string]string
		}{{r.Index, d.index}, {r.Stage, d.stage}} {
			xbps.DictForeach(part.dict, func(p *plist.Dict, name string, _ *bool) int {
				if dropped[name] {
					return 0
				}
				pkgver := p.Str("pkgver")
				file := filepath.Join(dir, pkgver+"."+p.Str("architecture")+".xbps")
				part.to[name] = pkgver
				if digest, err := fileDigest(file); err == nil {
					d.named = append(d.named, file)
					if len(d.pubkey) > 0 {
						if _, err := os.Stat(file + ".sig2"); err != nil {
							d.unsigned = append(d.unsigned, file)
						} else if !signatureStands(file, d.pubkey, digest) {
							d.stale = append(d.stale, file)
						}
					}
				}
				known[name] = p
				return 0
			})
		}
	}
	sort.Strings(d.gone)
	sort.Strings(d.changed)
	sort.Strings(d.named)
	sort.Strings(d.unsigned)
	sort.Strings(d.stale)

	// The files, in the order of their names: each is taken when it
	// is newer than what is known by then, as xbps-rindex -a takes
	// them one after another.
	type taken struct{ pkgver, path string }
	will := map[string]taken{}
	chain := map[string][]string{}
	var candidates []string
	for _, en := range entries {
		name := en.Name()
		if strings.HasPrefix(name, ".") ||
			(!strings.HasSuffix(name, "."+h.Arch()+".xbps") && !strings.HasSuffix(name, ".noarch.xbps")) {
			continue
		}
		// A directory of such a name is no package, and -r removes it
		// as it removes a file, when it is empty.
		candidates = append(candidates, name)
		path := filepath.Join(dir, name)
		if en.IsDir() {
			d.broken = append(d.broken, name)
			continue
		}
		props, err := xbps.ArchiveFetchPlist(path, "/props.plist")
		if err != nil || xbps.HasEmptyData(props) {
			d.broken = append(d.broken, name)
			continue
		}
		pkgver, arch := props.Str("pkgver"), props.Str("architecture")
		pkgname, ok := xbps.PkgName(pkgver)
		if !ok || !h.PkgArchMatch(arch, "") {
			d.broken = append(d.broken, name)
			continue
		}
		if name != pkgver+"."+arch+".xbps" {
			d.misnamed = append(d.misnamed, name+" holds "+pkgver+" ("+arch+")")
			continue
		}
		if cur := known[pkgname]; cur != nil {
			was := cur.Str("pkgver")
			cmp := xbps.Cmpver(pkgver, was)
			if cmp < 0 && xbps.PkgReverts(props, was) {
				cmp = 1
			} else if cmp > 0 && xbps.PkgReverts(cur, pkgver) {
				cmp = -1
			}
			if cmp <= 0 {
				continue
			}
		}
		// Each file taken is given to -a, in this order: the one taken
		// last for a package is what it ends with, and the others are
		// what it compares that one with, as here.
		known[pkgname] = props
		will[pkgname] = taken{pkgver, path}
		chain[pkgname] = append(chain[pkgname], path)
	}
	// A chain that ends where it started (a newer file, then one that
	// reverts it to what is indexed) changes nothing: it is not run.
	for name, t := range will {
		if d.has(name, t.pkgver) {
			delete(will, name)
			continue
		}
		d.add = append(d.add, t.path)
		d.take = append(d.take, chain[name]...)
	}
	sort.Strings(d.add)
	sort.Strings(d.take)
	// What -r would remove after that: by the name of the file, what
	// neither the index nor the stage would then name.
	for _, name := range candidates {
		pkgver, ok := xbps.BinpkgPkgver(name)
		pkgname, ok2 := xbps.PkgName(pkgver)
		if !ok || !ok2 {
			continue
		}
		if t, adding := will[pkgname]; adding {
			if t.pkgver != pkgver {
				d.obsolete = append(d.obsolete, name)
			}
		} else if !d.has(pkgname, pkgver) {
			d.obsolete = append(d.obsolete, name)
		}
	}
	return d, nil
}

// signKeyProblem says what is wrong with a file given as the private
// key to sign with, or nothing. A key under a passphrase is taken as
// it is: xbps-rindex asks for the passphrase.
func signKeyProblem(file string) string {
	data, err := os.ReadFile(file)
	if err != nil {
		return "cannot be read"
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return "is not a key in PEM"
	}
	//lint:ignore SA1019 the old form of a key under a passphrase is still written by openssl
	if block.Type == "ENCRYPTED PRIVATE KEY" || x509.IsEncryptedPEMBlock(block) {
		return ""
	}
	if _, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return ""
	}
	if k, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		if _, ok := k.(*rsa.PrivateKey); ok {
			return ""
		}
	}
	return "is not a private RSA key"
}

// signatureStands says whether file has beside it a signature of it
// made with the key given, a repository's own.
func signatureStands(file string, pubkey []byte, digest [sha256.Size]byte) bool {
	sig, err := os.ReadFile(file + ".sig2")
	if err != nil {
		return false
	}
	block, _ := pem.Decode(pubkey)
	if block == nil {
		return false
	}
	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return false
	}
	key, ok := pub.(*rsa.PublicKey)
	if !ok {
		return false
	}
	return rsa.VerifyPKCS1v15(key, crypto.SHA256, digest[:], sig) == nil
}

// compressions are the formats xbps-rindex writes an index in, by the
// names its --compression takes, and how a file of each begins.
var compressions = []struct{ name, magic string }{
	{"none", ""},
	{"gzip", "\x1f\x8b"},
	{"bzip2", "BZh"},
	{"lz4", "\x04\x22\x4d\x18"},
	{"xz", "\xfd7zXZ\x00"},
	{"zstd", "\x28\xb5\x2f\xfd"},
}

// indexCompression names the format the index of dir is compressed
// with, "" when there is no index.
func indexCompression(h *xbps.Handle, dir string) string {
	f, err := os.Open(filepath.Join(dir, h.Arch()+"-repodata"))
	if err != nil {
		return ""
	}
	defer f.Close()
	begin := make([]byte, 6)
	n, _ := io.ReadFull(f, begin)
	for _, c := range compressions[1:] {
		if strings.HasPrefix(string(begin[:n]), c.magic) {
			return c.name
		}
	}
	return "none"
}

func init() {
	register(&command{
		dry:  true,
		name: "index", alias: "ix", group: "Repositories", operand: "[DIRECTORY]",
		summary: "Make or bring up to date the index of a directory of packages",
		long: "Makes a repository of a directory of package files, the current one or\n" +
			"the one given, or brings its index up to date: files that are new or\n" +
			"newer than what the index has are added, and what the index names and\n" +
			"is no longer there is dropped from it. With --remove-obsolete the files\n" +
			"the index does not name are removed, each named first and after a\n" +
			"question. With --sign-key and --signed-by the repository is signed, and\n" +
			"every package of it that has no signature made with that key.\n" +
			"With --compression the index is written in that format, also when\n" +
			"nothing else changes; a later run without it writes zstd again.\n" +
			"\n" +
			"The index is that of the architecture xbps-rindex works for, this\n" +
			"machine's or XBPS_TARGET_ARCH, and has the packages of it and those of\n" +
			"none. The system itself is not changed, and the command asks for no more\n" +
			"than the right to write to the directory. It ends with status 1 when\n" +
			"something in the directory is still not as it should be: a file that is\n" +
			"no package or not named as what it holds, a package of a signed\n" +
			"repository without a signature.",
		runs: "xbps-rindex [--compression FORMAT] -c DIR, -a DIR/FILE..., -r DIR, -s DIR, -S DIR/FILE...",
		flags: []flag{
			{"remove-obsolete", 0, "", "Remove the files the index does not name"},
			{"sign-key", 0, "FILE", "Sign with this private RSA key, in PEM; needs --signed-by"},
			{"signed-by", 0, "NAME", "Who signs, as the repository is to say: \"name <address>\""},
			{"compression", 0, "FORMAT", "Compress the index with none, gzip, bzip2, lz4, xz or zstd (default: zstd)"},
		},
		max: 1,
		run: runIndex,
	})
}

func runIndex(e *env, a []string) int {
	dir := "."
	if len(a) == 1 {
		dir = a[0]
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		e.errorf("index: %v", err)
		return exitFailure
	}
	key, by := e.opts.last("sign-key", ""), e.opts.last("signed-by", "")
	if (key == "") != (by == "") {
		e.errorf("index: --sign-key and --signed-by go together: the key, and who the repository says signed it")
		return exitUsage
	}
	// xbps-rindex looks at the name when it writes, after it
	// has read every package.
	format := e.opts.last("compression", "")
	if e.opts.has("compression") && !slices.ContainsFunc(compressions, func(c struct{ name, magic string }) bool { return c.name == format }) {
		e.errorf("index: --compression %s: xbps-rindex writes none, gzip, bzip2, lz4, xz and zstd", format)
		return exitUsage
	}
	// writing starts the arguments of a run that writes the index.
	writing := func() []string {
		args := e.toolArgs("xbps-rindex")
		if format != "" {
			args = append(args, "--compression", format)
		}
		return args
	}
	// Before anything is changed, not after.
	if key != "" {
		if problem := signKeyProblem(key); problem != "" {
			e.errorf("index: --sign-key %s: %s", key, problem)
			return exitFailure
		}
	}
	// The handle xbps-rindex makes: it is not told of a root
	// directory or a configuration, and the index is that of
	// its architecture.
	h := &xbps.Handle{}
	if rv := h.Init(); rv != 0 {
		e.errorf("index: cannot read the configuration: %s", xbps.Strerror(rv))
		return exitFailure
	}
	before, err := lookAtDir(h, dir)
	if err != nil {
		e.errorf("index: %v", err)
		return exitFailure
	}
	for _, f := range before.add {
		e.printf("to add:    %s\n", e.shown(filepath.Base(f)))
	}
	for _, p := range before.gone {
		e.printf("gone:      %s\n", e.shown(p))
	}
	for _, p := range before.changed {
		e.printf("changed:   %s\n", e.shown(p))
	}
	if was := indexCompression(h, dir); format != "" && was != "" && was != format {
		e.printf("compress:  the index, with %s (now %s)\n", format, was)
	}
	if e.opts.has("dry-run") {
		if e.opts.has("remove-obsolete") {
			for _, f := range before.obsolete {
				e.printf("obsolete:  %s\n", e.shown(f))
			}
		}
		rv := indexFaults(e, before, key != "")
		e.printf("Nothing was changed: this was a dry run.\n")
		return rv
	}
	// The order is xbps-rindex's own need: what is gone leaves
	// the index before a file of the same package is added.
	// A file replaced under the same version is dropped as one
	// that is gone, by its hash (-C), and added again.
	if len(before.gone) > 0 || len(before.changed) > 0 {
		clean := []string{"-c", dir}
		if len(before.changed) > 0 {
			clean = []string{"-C", "-c", dir}
		}
		if rv := e.run("xbps-rindex", append(writing(), clean...), nil); rv != 0 {
			return rv
		}
	}
	if len(before.add) > 0 {
		if rv := e.run("xbps-rindex", append(append(writing(), "-a", "--"), before.take...), nil); rv != 0 {
			return rv
		}
	}
	removed := 0
	if e.opts.has("remove-obsolete") {
		var rv int
		if removed, rv = removeObsolete(e, h, dir); rv != exitOK {
			return rv
		}
	}
	signed := 0
	if key != "" {
		if rv := e.run("xbps-rindex", append(writing(), "--privkey", key, "--signedby", by, "-s", dir), nil); rv != 0 {
			return rv
		}
		var rv int
		if signed, rv = signPackages(e, h, dir, key, by); rv != exitOK {
			return rv
		}
	}
	after, err := lookAtDir(h, dir)
	if err != nil {
		e.errorf("index: %v", err)
		return exitFailure
	}
	// xbps-rindex writes an index that has something to add, drop
	// or sign. With nothing of that, a package the index has is
	// added to it again, which changes nothing in it.
	if is := indexCompression(h, dir); format != "" && is != "" && is != format && len(after.named) > 0 {
		if rv := e.run("xbps-rindex", append(writing(), "-f", "-a", "--", after.named[0]), nil); rv != 0 {
			return rv
		}
		if after, err = lookAtDir(h, dir); err != nil {
			e.errorf("index: %v", err)
			return exitFailure
		}
	}
	added, dropped := indexChanges(before, after)
	sum := dir + ": " + plural(len(after.index), "package") + " in the index of " + h.Arch()
	if added > 0 {
		sum += "; " + plural(added, "package") + " added"
	}
	if dropped > 0 {
		sum += "; " + plural(dropped, "package") + " dropped"
	}
	if removed > 0 {
		sum += "; " + plural(removed, "file") + " removed"
	}
	if key != "" {
		sum += "; signed by " + by
		if signed > 0 {
			sum += ", " + plural(signed, "package signature") + " made"
		}
	}
	e.printf("%s\n", sum)
	if n := len(after.stage); n > 0 {
		e.printf("%s in the stage, not in the index yet: xbps-rindex holds back a package that changes a shared library until what needs the old one is there rebuilt.\n", plural(n, "package"))
	}
	rv := indexFaults(e, after, key != "")
	if is := indexCompression(h, dir); format != "" && is != "" && is != format {
		e.errorf("index: the index is still compressed with %s", is)
		rv = exitFailure
	}
	return rv
}

// removeObsolete is index --remove-obsolete: it says how many files are
// gone, and the status to end with when that is not to go on. What is
// removed is what the index, as it now is, does not name: looked at
// again, and each file said.
func removeObsolete(e *env, h *xbps.Handle, dir string) (removed, rv int) {
	now, err := lookAtDir(h, dir)
	if err != nil {
		e.errorf("index: %v", err)
		return 0, exitFailure
	}
	for _, f := range now.obsolete {
		e.printf("obsolete:  %s\n", e.shown(f))
	}
	if len(now.add) > 0 || len(now.gone) > 0 || len(now.changed) > 0 {
		e.errorf("index: the index is not as it was to be after that; nothing is removed")
		return 0, exitOK
	}
	if len(now.obsolete) == 0 || !confirm(e, "Remove "+plural(len(now.obsolete), "package file")+" the index does not name?") {
		return 0, exitOK
	}
	if rv := e.run("xbps-rindex", e.toolArgs("xbps-rindex", "-r", dir), nil); rv != 0 {
		return 0, rv
	}
	for _, f := range now.obsolete {
		if _, err := os.Lstat(filepath.Join(dir, f)); err != nil {
			removed++
		}
	}
	return removed, exitOK
}

// signPackages signs, with key, the packages of dir that have no
// signature made with it, and says how many those are.
func signPackages(e *env, h *xbps.Handle, dir, key, by string) (signed, rv int) {
	now, err := lookAtDir(h, dir)
	if err != nil {
		e.errorf("index: %v", err)
		return 0, exitFailure
	}
	// A signature made with another key, or of a file that
	// was replaced since, is made again: xbps-rindex leaves
	// alone a file that has one, unless forced, and forced
	// makes none where there is none.
	missing, stale := now.unsigned, now.stale
	for _, part := range []struct {
		files []string
		mode  []string
	}{{missing, []string{"-S", "--"}}, {stale, []string{"-f", "-S", "--"}}} {
		if len(part.files) == 0 {
			continue
		}
		args := append(e.toolArgs("xbps-rindex", "--privkey", key, "--signedby", by), part.mode...)
		if rv := e.run("xbps-rindex", append(args, part.files...), nil); rv != 0 {
			return 0, rv
		}
	}
	return len(missing) + len(stale), exitOK
}

// indexChanges counts the packages that came to the index and those
// that left it: what was done is what is different, not what was meant.
func indexChanges(before, after *repoDir) (added, dropped int) {
	for _, is := range []map[string]string{after.index, after.stage} {
		for name, pkgver := range is {
			if !before.has(name, pkgver) {
				added++
			}
		}
	}
	still := map[string]bool{}
	for _, p := range append(after.changed, after.gone...) {
		still[p] = true
	}
	for _, p := range append(before.gone, before.changed...) {
		if !still[p] {
			dropped++
		}
	}
	return added, dropped
}

// indexFaults says what in a directory is not as it should be, and
// gives the status that goes with it.
func indexFaults(e *env, d *repoDir, signing bool) int {
	rv := exitOK
	for _, f := range d.broken {
		e.errorf("index: %s is not a package of this architecture that can be read", e.shownErr(f))
		rv = exitFailure
	}
	for _, f := range d.misnamed {
		e.errorf("index: %s: xbps-rindex looks for a package under the name of what it holds, so this one cannot stay in an index", e.shownErr(f))
		rv = exitFailure
	}
	if e.opts.has("dry-run") {
		return rv
	}
	if len(d.add) > 0 || len(d.gone) > 0 || len(d.changed) > 0 {
		e.errorf("index: xbps-rindex left %s to add and %s to drop", plural(len(d.add), "file"), plural(len(d.gone)+len(d.changed), "package"))
		rv = exitFailure
	}
	// Of a signed repository a package without a signature that
	// stands is refused by whoever fetches it.
	if n := len(d.unsigned) + len(d.stale); n > 0 {
		hint := "--sign-key and --signed-by sign them"
		if signing {
			hint = "xbps-rindex did not sign them"
		}
		have := plural(n, "package") + " have"
		if n == 1 {
			have = "1 package has"
		}
		e.errorf("index: the repository is signed and %s no signature that stands with its key, and would be refused by a system that fetches from it: %s", have, hint)
		rv = exitFailure
	}
	return rv
}
