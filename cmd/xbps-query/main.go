// xbps-query queries the package database and the repositories. Port
// of bin/xbps-query.
package main

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"regexp/syntax"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/internal/ccrash"
	"github.com/sunlightlinux/slxbps/internal/cstdio"
	"github.com/sunlightlinux/slxbps/internal/fnmatch"
	"github.com/sunlightlinux/slxbps/internal/getopt"
	"github.com/sunlightlinux/slxbps/internal/term"
	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// out is stdout, by line on a terminal as C has it. The buffer for a
// pipe is larger than C's: a list of all packages is long.
var out = cstdio.New(64 << 10)

func exit(code int) {
	out.Flush()
	os.Exit(code & 0xff)
}

func usage(fail bool) {
	fmt.Fprint(out,
		"Usage: xbps-query [OPTIONS] MODE [ARGUMENTS]\n"+
			"\nOPTIONS\n"+
			" -C, --config <dir>        Path to confdir (xbps.d)\n"+
			" -c, --cachedir <dir>      Path to cachedir\n"+
			" -d, --debug               Debug mode shown to stderr\n"+
			" -h, --help                Show usage\n"+
			" -i, --ignore-conf-repos   Ignore repositories defined in xbps.d\n"+
			" -M, --memory-sync         Remote repository data is fetched and stored\n"+
			"                           in memory, ignoring on-disk repodata archives\n"+
			" -p, --property PROP[,...] Show properties for PKGNAME\n"+
			" -R                        Enable repository mode. This mode explicitly\n"+
			"                           looks for packages in repositories\n"+
			"     --repository <url>    Enable repository mode and add repository\n"+
			"                           to the top of the list. This option can be\n"+
			"                           specified multiple times\n"+
			"     --staging             Enable use of staged packages\n"+
			"     --regex               Use Extended Regular Expressions to match\n"+
			"     --fulldeptree         Full dependency tree for -x/--deps\n"+
			" -r, --rootdir <dir>       Full path to rootdir\n"+
			" -V, --version             Show XBPS version\n"+
			" -v, --verbose             Verbose messages\n"+
			"\nMODE\n"+
			" -l, --list-pkgs           List installed packages\n"+
			" -L, --list-repos          List registered repositories\n"+
			" -H, --list-hold-pkgs      List packages on hold state\n"+
			"     --list-repolock-pkgs  List repolocked packages\n"+
			" -m, --list-manual-pkgs    List packages installed explicitly\n"+
			" -O, --list-orphans        List package orphans\n"+
			" -o, --ownedby FILE        Search for package files by matching STRING or REGEX\n"+
			" -S, --show PKG            Show information for PKG [default mode]\n"+
			" -s, --search PKG          Search for packages by matching PKG, STRING or REGEX\n"+
			"     --cat=FILE PKG        Print FILE from PKG binpkg to stdout\n"+
			" -f, --files PKG           Show package files for PKG\n"+
			" -x, --deps PKG            Show dependencies for PKG\n"+
			" -X, --revdeps PKG         Show reverse dependencies for PKG\n")
	if fail {
		exit(1)
	}
	exit(0)
}

// Long-only options, numbered as in the C source.
const (
	optRegex = iota
	optFulldeptree
	optCat
	optListRepolock
	optRepository
	optStaging
)

func main() {
	ccrash.LikeC()
	p := getopt.New(os.Args, "C:c:dfhHiLlMmOop:Rr:sSVvXx", []getopt.Option{
		{Name: "config", HasArg: true, Val: 'C'},
		{Name: "cachedir", HasArg: true, Val: 'c'},
		{Name: "debug", Val: 'd'},
		{Name: "help", Val: 'h'},
		{Name: "ignore-conf-repos", Val: 'i'},
		{Name: "list-repos", Val: 'L'},
		{Name: "list-pkgs", Val: 'l'},
		{Name: "list-hold-pkgs", Val: 'H'},
		{Name: "list-repolock-pkgs", Val: optListRepolock},
		{Name: "memory-sync", Val: 'M'},
		{Name: "list-manual-pkgs", Val: 'm'},
		{Name: "list-orphans", Val: 'O'},
		{Name: "ownedby", Val: 'o'},
		{Name: "property", HasArg: true, Val: 'p'},
		{Name: "repository", HasArg: true, Val: optRepository},
		{Name: "rootdir", HasArg: true, Val: 'r'},
		{Name: "show", Val: 'S'},
		{Name: "search", Val: 's'},
		{Name: "version", Val: 'V'},
		{Name: "verbose", Val: 'v'},
		{Name: "files", Val: 'f'},
		{Name: "deps", Val: 'x'},
		{Name: "revdeps", Val: 'X'},
		{Name: "regex", Val: optRegex},
		{Name: "fulldeptree", Val: optFulldeptree},
		{Name: "cat", HasArg: true, Val: optCat},
		{Name: "staging", Val: optStaging},
	})

	var h xbps.Handle
	var props, catfile string
	var haveProps, haveCat bool
	var listPkgs, listRepos, listHold, listRepolock, listManual, orphans bool
	var own, show, showFiles, showDeps, showRdeps, pkgSearch bool
	var regex, repoMode, opmode, fulldeptree bool

	for {
		c, arg := p.Next()
		if c == -1 {
			break
		}
		switch c {
		case 'C':
			h.Confdir = arg
		case 'c':
			h.Cachedir = arg
		case 'd':
			h.Flags |= xbps.FlagDebug
		case 'f':
			showFiles, opmode = true, true
		case 'H':
			listHold, opmode = true, true
		case 'h':
			usage(false)
		case 'i':
			h.Flags |= xbps.FlagIgnoreConfRepos
		case 'L':
			listRepos, opmode = true, true
		case 'l':
			listPkgs, opmode = true, true
		case 'M':
			h.Flags |= xbps.FlagReposMemsync
		case 'm':
			listManual, opmode = true, true
		case 'O':
			orphans, opmode = true, true
		case 'o':
			own, opmode = true, true
		case 'p':
			props, haveProps = arg, true
		case 'R':
			repoMode = true
		case 'r':
			h.Rootdir = arg
		case 'S':
			show, opmode = true, true
		case 's':
			pkgSearch, opmode = true, true
		case 'v':
			h.Flags |= xbps.FlagVerbose
		case 'V':
			fmt.Fprintln(out, xbps.Relver())
			exit(0)
		case 'x':
			showDeps, opmode = true, true
		case 'X':
			showRdeps, opmode = true, true
		case optRegex:
			regex = true
		case optFulldeptree:
			fulldeptree = true
		case optCat:
			catfile, haveCat = arg, true
		case optListRepolock:
			listRepolock, opmode = true, true
		case optRepository:
			h.RepoStore(arg)
			repoMode = true
		case optStaging:
			h.Flags |= xbps.FlagUseStage
		default:
			usage(true)
		}
	}
	args := p.Args()

	if !opmode {
		if len(args) == 0 {
			usage(true)
		}
		show, opmode = true, true // show mode by default
	}

	pkg := ""
	if own || pkgSearch || haveCat || show || haveProps || showFiles || showDeps || showRdeps {
		if len(args) == 0 {
			xbps.Errorf("xbps-query: missing required argument PKG\n")
			exit(1)
		}
		pkg, args = args[0], args[1:]
	}
	if len(args) != 0 {
		xbps.Errorf("xbps-query: too many arguments\n")
		exit(1)
	}

	if rv := h.Init(); rv != 0 {
		xbps.Errorf("Failed to initialize libxbps: %s\n", xbps.Strerror(rv))
		exit(1)
	}

	rv := 0
	switch {
	case listRepos:
		rv = repoList(&h)
	case listHold:
		rv = h.PkgdbForeach(listByProp("hold"))
	case listRepolock:
		rv = h.PkgdbForeach(listByProp("repolock"))
	case listManual:
		rv = h.PkgdbForeach(listManualPkgs)
	case listPkgs:
		rv = listPkgsPkgdb(&h)
	case orphans:
		rv = listOrphans(&h)
	case own:
		rv = ownedby(&h, pkg, repoMode, regex)
	case pkgSearch:
		if haveProps {
			rv = searchProp(&h, repoMode, pkg, props, regex)
		} else {
			rv = search(&h, repoMode, pkg, regex)
		}
	case haveCat:
		rv = catFile(&h, pkg, catfile, repoMode)
	case show || haveProps:
		rv = showPkgInfo(&h, pkg, props, haveProps, repoMode)
	case showFiles:
		rv = showPkgFiles(&h, pkg, repoMode)
	case showDeps:
		rv = showPkgDeps(&h, pkg, repoMode, fulldeptree)
	case showRdeps:
		rv = showPkgRevdeps(&h, pkg, repoMode)
	}
	h.End()
	exit(rv)
}

// pad appends spaces to s up to width bytes, like printf("%-*s").
func pad(s string, width int) string {
	if len(s) >= width {
		return s
	}
	return s + strings.Repeat(" ", width-len(s))
}

// putsTruncated prints line, cut to the terminal width with an
// ellipsis when standard output is a terminal (maxcols > 0), the way
// the C tools do with snprintf into a maxcols-sized buffer.
func putsTruncated(line string, maxcols int) {
	if maxcols > 0 && len(line) >= maxcols {
		b := []byte(line[:maxcols-1])
		if maxcols > 4 {
			b[maxcols-4], b[maxcols-3], b[maxcols-2] = '.', '.', '.'
		}
		line = string(b)
	}
	out.WriteString(line)
	out.WriteByte('\n')
}

// ---- list modes (list.c) ----

func listPkgsPkgdb(h *xbps.Handle) int {
	longest := 0
	h.PkgdbForeach(func(d *plist.Dict, _ string, _ *bool) int {
		if n := len(d.Str("pkgver")); n > longest {
			longest = n
		}
		return 0
	})
	maxcols := term.MaxCols()
	return h.PkgdbForeach(func(d *plist.Dict, _ string, _ *bool) int {
		pkgver, ok1 := d.GetString("pkgver")
		desc, ok2 := d.GetString("short_desc")
		if !ok1 || !ok2 {
			return int(syscall.EINVAL)
		}
		st := "??"
		switch xbps.PkgState(d) {
		case xbps.StateInstalled:
			st = "ii"
		case xbps.StateUnpacked:
			st = "uu"
		case xbps.StateHalfRemoved:
			st = "hr"
		}
		putsTruncated(st+" "+pad(pkgver, longest)+" "+desc, maxcols)
		return 0
	})
}

func listManualPkgs(d *plist.Dict, _ string, _ *bool) int {
	if auto, _ := d.GetBool("automatic-install"); !auto {
		fmt.Fprintln(out, d.Str("pkgver"))
	}
	return 0
}

func listByProp(prop string) xbps.PkgCallback {
	return func(d *plist.Dict, _ string, _ *bool) int {
		if d.Get(prop) != nil {
			fmt.Fprintln(out, d.Str("pkgver"))
		}
		return 0
	}
}

func listOrphans(h *xbps.Handle) int {
	orphans := h.FindPkgOrphans(nil)
	if orphans == nil {
		return int(syscall.EINVAL)
	}
	for _, o := range orphans.Items() {
		d, _ := o.(*plist.Dict)
		fmt.Fprintln(out, d.Str("pkgver"))
	}
	return 0
}

func repoList(h *xbps.Handle) int {
	// The list is copied: opening does not modify it here, but a
	// repository that fails to open must still be listed.
	for _, uri := range append([]string(nil), h.Repositories...) {
		repo, rv := h.RepoOpen(uri)
		if rv != 0 {
			fmt.Fprintf(out, "%5d %s (RSA maybe-signed)\n", -1, uri)
			continue
		}
		fmt.Fprintf(out, "%5d %s", repo.Idx.Len(), repo.URI)
		if repo.Stage.Len() > 0 {
			out.WriteString(" (Staged)")
		}
		if repo.IsSigned {
			out.WriteString(" (RSA signed)\n")
		} else {
			out.WriteString(" (RSA unsigned)\n")
		}
		if h.Flags&xbps.FlagVerbose != 0 {
			signedby, hasSigner := repo.Idxmeta.GetString("signature-by")
			size, _ := repo.Idxmeta.GetNumber("public-key-size")
			hexfp := ""
			if key, ok := repo.Idxmeta.Get("public-key").(plist.Data); ok {
				hexfp = xbps.Pubkey2fp(key)
			}
			if hasSigner {
				fmt.Fprintf(out, "      Signed-by: %s\n", signedby)
			}
			if sz := uint16(size.Uint64()); sz != 0 && hexfp != "" {
				fmt.Fprintf(out, "      %d %s\n", sz, hexfp)
			}
		}
	}
	return 0
}

// ---- search (search.c) ----

// compileRegex stands in for regcomp(REG_EXTENDED|REG_NOSUB|REG_ICASE).
// Go's RE2 syntax covers POSIX ERE as people write it; back-references
// are the notable construct it does not have (and ERE does not define).
func compileRegex(pattern string) (*regexp.Regexp, error) {
	re, err := regexp.Compile("(?i)" + ereToRE2(pattern))
	if err == nil {
		return re, nil
	}
	// Report the common mistakes in regerror(3)'s words; scripts and
	// people both see this message.
	msg := err.Error()
	if se, ok := err.(*syntax.Error); ok {
		switch se.Code {
		case syntax.ErrMissingParen:
			msg = "Unmatched ( or \\("
		case syntax.ErrUnexpectedParen:
			msg = "Unmatched ) or \\)"
		case syntax.ErrMissingBracket:
			msg = "Unmatched [, [^, [:, [., or [="
		case syntax.ErrInvalidCharRange:
			msg = "Invalid range end"
		case syntax.ErrInvalidRepeatSize:
			msg = "Invalid content of \\{\\}"
		case syntax.ErrTrailingBackslash:
			msg = "Trailing backslash"
		case syntax.ErrMissingRepeatArgument, syntax.ErrInvalidRepeatOp:
			msg = "Invalid preceding regular expression"
		}
	}
	return nil, errors.New(msg)
}

// ereToRE2 rewrites the one construct people write that glibc's ERE
// accepts and RE2 rejects: a ')' with no '(' open is an ordinary
// character.
func ereToRE2(p string) string {
	var b strings.Builder
	depth, inBracket := 0, false
	for i := 0; i < len(p); i++ {
		c := p[i]
		switch {
		case inBracket:
			// "[]a]" and "[^]a]": a ']' first in the list is literal.
			if c == ']' {
				inBracket = false
			}
		case c == '\\' && i+1 < len(p):
			b.WriteByte(c)
			i++
			c = p[i]
		case c == '[':
			inBracket = true
			b.WriteByte(c)
			if i+1 < len(p) && p[i+1] == '^' {
				i++
				b.WriteByte('^')
			}
			if i+1 < len(p) && p[i+1] == ']' {
				i++
				b.WriteString("\\]")
			}
			continue
		case c == '(':
			depth++
		case c == ')':
			if depth == 0 {
				b.WriteString("\\)")
				continue
			}
			depth--
		}
		b.WriteByte(c)
	}
	return b.String()
}

func asciiLower(s string) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= 'A' && s[i] <= 'Z' {
			b := []byte(s)
			for j := i; j < len(b); j++ {
				if b[j] >= 'A' && b[j] <= 'Z' {
					b[j] += 0x20
				}
			}
			return string(b)
		}
	}
	return s
}

// containsFold is strcasestr() != NULL in the C locale.
func containsFold(s, sub string) bool {
	return strings.Contains(asciiLower(s), asciiLower(sub))
}

func search(h *xbps.Handle, repoMode bool, pattern string, useRegex bool) int {
	var re *regexp.Regexp
	if useRegex {
		var err error
		if re, err = compileRegex(pattern); err != nil {
			xbps.Errorf("failed to compile regexp: %s: %s\n", pattern, err)
			return 1
		}
	}
	type result struct{ pkgver, desc string }
	var results []result

	cb := func(d *plist.Dict, _ string, _ *bool) int {
		pkgver := d.Str("pkgver")
		desc, ok := d.GetString("short_desc")
		if !ok {
			xbps.Errorf("%s: missing short_desc property\n", pkgver)
			return -int(syscall.EINVAL)
		}
		var hit bool
		switch {
		case useRegex:
			hit = re.MatchString(pkgver) || re.MatchString(desc)
		case repoMode && xbps.MatchVirtualPkgInDict(d, pattern):
			hit = true
		default:
			hit = containsFold(pkgver, pattern) || containsFold(desc, pattern) ||
				xbps.PkgPatternMatch(pkgver, pattern) != 0
		}
		if hit {
			results = append(results, result{pkgver, desc})
		}
		return 0
	}

	var r int
	if repoMode {
		r = h.RpoolForeach(func(repo *xbps.Repo, _ *bool) int {
			return xbps.DictForeach(repo.Idx, cb)
		})
	} else {
		r = h.PkgdbForeach(cb)
	}
	if r != 0 {
		return 1
	}

	align := 0
	for _, res := range results {
		if len(res.pkgver) > align {
			align = len(res.pkgver)
		}
	}
	maxcols := term.MaxCols()
	for _, res := range results {
		mark := "-"
		if h.PkgdbGetPkg(res.pkgver) != nil {
			mark = "*"
		}
		putsTruncated("["+mark+"] "+pad(res.pkgver, align)+" "+res.desc, maxcols)
	}
	return 0
}

func searchProp(h *xbps.Handle, repoMode bool, pattern, prop string, useRegex bool) int {
	var re *regexp.Regexp
	if useRegex {
		var err error
		if re, err = compileRegex(pattern); err != nil {
			xbps.Errorf("failed to compile regexp: %s: %s\n", pattern, err)
			return 1
		}
	}
	repourl := ""
	matchString := func(pkgver, s string) {
		if useRegex {
			if !re.MatchString(s) {
				return
			}
		} else if !containsFold(s, pattern) {
			return
		}
		if repoMode {
			fmt.Fprintf(out, "%s: %s (%s)\n", pkgver, s, repourl)
		} else {
			fmt.Fprintf(out, "%s: %s\n", pkgver, s)
		}
	}
	matchObject := func(pkgver string, o plist.Object) {
		switch v := o.(type) {
		case plist.Bool:
			if v {
				matchString(pkgver, "true")
			} else {
				matchString(pkgver, "false")
			}
		case plist.Number:
			matchString(pkgver, xbps.HumanizeNumber(v.Int64()))
		case plist.String:
			matchString(pkgver, string(v))
		}
	}
	cb := func(d *plist.Dict, _ string, _ *bool) int {
		pkgver := d.Str("pkgver")
		o := d.Get(prop)
		if a, ok := o.(*plist.Array); ok {
			for _, it := range a.Items() {
				matchObject(pkgver, it)
			}
			return 0
		}
		matchObject(pkgver, o)
		return 0
	}
	var r int
	if repoMode {
		r = h.RpoolForeach(func(repo *xbps.Repo, _ *bool) int {
			repourl = repo.URI
			return xbps.DictForeach(repo.Idx, cb)
		})
	} else {
		r = h.PkgdbForeach(cb)
	}
	if r != 0 {
		return 1
	}
	return 0
}

// ---- show (show-info-files.c) ----

type style struct{ bold, reset string }

func ttyStyle() style {
	if _, noColor := os.LookupEnv("NO_COLOR"); !noColor && term.IsTTY(os.Stdout) {
		return style{"\033[1m", "\033[m"}
	}
	return style{}
}

func printValue(key string, o plist.Object, indent string, st style, raw bool) {
	label := func(sep string) {
		if !raw {
			out.WriteString(indent + st.bold + key + st.reset + sep)
		}
	}
	switch v := o.(type) {
	case plist.String:
		label(": ")
		fmt.Fprintf(out, "%s\n", string(v))
	case plist.Number:
		label(": ")
		fmt.Fprintf(out, "%s\n", xbps.HumanizeNumber(int64(v.Uint64())))
	case plist.Bool:
		label(": ")
		if v {
			out.WriteString("yes\n")
		} else {
			out.WriteString("no\n")
		}
	case *plist.Array:
		label(":\n")
		for _, it := range v.Items() {
			if s, ok := it.(plist.String); ok {
				tab := "\t"
				if raw {
					tab = ""
				}
				out.WriteString(indent + tab + string(s) + "\n")
			} else {
				printValue(key, it, "  ", st, raw)
			}
		}
	case *plist.Dict:
		label(":\n")
		for _, k := range v.Keys() {
			printValue(k, v.Get(k), "  ", st, raw)
		}
		if raw {
			out.WriteByte('\n')
		}
	case plist.Data:
		if !raw {
			label(": ")
			fmt.Fprintf(out, "%s\n", xbps.HumanizeNumber(int64(len(v))))
		} else {
			out.Write(v)
		}
	default:
		xbps.Warnf("unknown obj type (key %s)\n", key)
	}
}

func showInfo(d *plist.Dict) {
	st := ttyStyle()
	for _, k := range d.Keys() {
		printValue(k, d.Get(k), "", st, false)
	}
}

func showInfoOne(d *plist.Dict, keys string) {
	st := ttyStyle()
	one := func(k string) {
		o := d.Get(k)
		if o == nil {
			return
		}
		// A single property is printed bare, for scripts; a
		// dictionary keeps its labels or it would be unreadable.
		raw := plist.TypeOf(o) != plist.TypeDict
		printValue(k, o, "", st, raw)
	}
	if !strings.Contains(keys, ",") {
		one(keys)
		return
	}
	for _, k := range strings.Split(keys, ",") {
		if k != "" { // strtok skips empty fields
			one(k)
		}
	}
}

func showPkgInfo(h *xbps.Handle, pkg, props string, haveProps, repoMode bool) int {
	var d *plist.Dict
	if repoMode {
		var rv syscall.Errno
		if d, _ = h.RpoolGetPkg(pkg); d == nil {
			if d, rv = h.RpoolGetVirtualpkg(pkg); d == nil {
				return int(rv)
			}
		}
	} else if d = h.PkgdbGetPkg(pkg); d == nil {
		return int(syscall.ENOENT)
	}
	if haveProps {
		showInfoOne(d, props)
	} else {
		showInfo(d)
	}
	return 0
}

func printFiles(filesd *plist.Dict) {
	for _, k := range filesd.Keys() {
		if k != "files" && k != "conf_files" && k != "links" {
			continue
		}
		for _, o := range filesd.GetArray(k).Items() {
			f, ok := o.(*plist.Dict)
			if !ok {
				continue
			}
			out.WriteString(f.Str("file"))
			if tgt, ok := f.GetString("target"); ok {
				out.WriteString(" -> " + tgt)
			}
			out.WriteByte('\n')
		}
	}
}

func showPkgFiles(h *xbps.Handle, pkg string, repoMode bool) int {
	if !repoMode {
		d := h.PkgdbGetPkgFiles(pkg)
		if d == nil {
			return int(syscall.ENOENT)
		}
		printFiles(d)
		return 0
	}
	pkgd, rv := h.RpoolGetPkg(pkg)
	if pkgd == nil {
		return int(rv)
	}
	bfile, rv := h.PkgPathOrURL(pkgd)
	if rv != 0 {
		xbps.Errorf("could not get package path: %s\n", xbps.Strerror(rv))
		return int(rv)
	}
	filesd, err := xbps.ArchiveFetchPlist(bfile, "/files.plist")
	if err != nil {
		e := xbps.Errno(err)
		if e != syscall.ENOTSUP && e != syscall.ENOENT {
			xbps.Errorf("Unexpected error: %s\n", xbps.Strerror(e))
		}
		return int(e)
	}
	printFiles(filesd)
	return 0
}

func catFile(h *xbps.Handle, pkg, file string, repoMode bool) int {
	var pkgd *plist.Dict
	if repoMode {
		var rv syscall.Errno
		if pkgd, rv = h.RpoolGetPkg(pkg); pkgd == nil {
			return int(rv)
		}
	} else if pkgd = h.PkgdbGetPkg(pkg); pkgd == nil {
		return int(syscall.ENOENT)
	}
	bfile, rv := h.PkgPathOrURL(pkgd)
	if rv != 0 {
		xbps.Errorf("could not get package path: %s\n", xbps.Strerror(rv))
		return int(rv)
	}
	return int(xbps.ArchiveFetchFileInto(bfile, file, out))
}

// ---- deps (show-deps.c) ----

func showPkgDeps(h *xbps.Handle, pkg string, repoMode, full bool) int {
	var pkgd *plist.Dict
	if repoMode {
		var rv syscall.Errno
		if pkgd, _ = h.RpoolGetPkg(pkg); pkgd == nil {
			if pkgd, rv = h.RpoolGetVirtualpkg(pkg); pkgd == nil {
				return int(rv)
			}
		}
	} else if pkgd = h.PkgdbGetPkg(pkg); pkgd == nil {
		return int(syscall.ENOENT)
	}
	rdeps := pkgd.GetArray("run_depends")
	if full {
		var rv syscall.Errno
		if rdeps, rv = h.GetPkgFulldeptree(pkg, repoMode); rdeps == nil {
			return int(rv)
		}
	}
	for _, d := range rdeps.Strings() {
		fmt.Fprintln(out, d)
	}
	return 0
}

func showPkgRevdeps(h *xbps.Handle, pkg string, repoMode bool) int {
	var revdeps *plist.Array
	if repoMode {
		var rv syscall.Errno
		if revdeps, rv = h.RpoolGetPkgRevdeps(pkg); revdeps == nil {
			return int(rv)
		}
	} else if revdeps = h.PkgdbGetPkgRevdeps(pkg); revdeps == nil {
		// Not installed, or installed and required by nothing:
		// upstream reports whatever errno was left behind, which
		// is ENOENT in the first case.
		if h.PkgdbGetPkg(pkg) == nil {
			return int(syscall.ENOENT)
		}
		return 0
	}
	for _, d := range revdeps.Strings() {
		fmt.Fprintln(out, d)
	}
	return 0
}

// ---- ownedby (ownedby.c) ----

func ownedby(h *xbps.Handle, pat string, repoMode, useRegex bool) int {
	var re *regexp.Regexp
	if useRegex {
		var err error
		if re, err = compileRegex(pat); err != nil {
			return int(syscall.EINVAL)
		}
	}
	matchFiles := func(filesd *plist.Dict, pkgver string) {
		for _, key := range filesd.Keys() {
			var typestr string
			switch key {
			case "files":
				typestr = "regular file"
			case "links":
				typestr = "link"
			case "conf_files":
				typestr = "configuration file"
			default:
				continue
			}
			for _, o := range filesd.GetArray(key).Items() {
				f, _ := o.(*plist.Dict)
				file, ok := f.GetString("file")
				if !ok {
					continue
				}
				var hit bool
				if useRegex {
					hit = re.MatchString(file)
				} else {
					hit = fnmatch.Match(pat, file, fnmatch.Period)
				}
				if !hit {
					continue
				}
				arrow := ""
				if tgt, ok := f.GetString("target"); ok {
					arrow = " -> " + tgt
				}
				fmt.Fprintf(out, "%s: %s%s (%s)\n", pkgver, file, arrow, typestr)
			}
		}
	}

	if !repoMode {
		return h.PkgdbForeach(func(d *plist.Dict, _ string, _ *bool) int {
			pkgver := d.Str("pkgver")
			if filesd := h.PkgdbGetPkgFiles(pkgver); filesd != nil {
				matchFiles(filesd, pkgver)
			}
			return 0
		})
	}
	return h.RpoolForeach(func(repo *xbps.Repo, _ *bool) int {
		return xbps.DictForeach(repo.Idx, func(d *plist.Dict, _ string, _ *bool) int {
			d.SetString("repository", repo.URI)
			pkgver := d.Str("pkgver")
			bfile, rv := h.PkgPathOrURL(d)
			if rv != 0 {
				xbps.Errorf("could not get package path: %s\n", xbps.Strerror(rv))
				return int(rv)
			}
			filesd, err := xbps.ArchiveFetchPlist(bfile, "/files.plist")
			if err != nil {
				xbps.Errorf("%s: couldn't fetch files.plist from %s: %s\n",
					pkgver, bfile, xbps.Strerror(xbps.Errno(err)))
				return int(syscall.EINVAL)
			}
			matchFiles(filesd, pkgver)
			return 0
		})
	})
}
