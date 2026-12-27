// xbps-dgraph writes a graphviz graph of a package: its metadata, or
// its full dependency tree. Port of bin/xbps-dgraph.
package main

import (
	"compress/gzip"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/internal/ccrash"
	"github.com/sunlightlinux/slxbps/internal/cstdio"
	"github.com/sunlightlinux/slxbps/internal/getopt"
	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

const cfFile = "xbps-dgraph.conf" // _DGRAPH_CFFILE

// dfprops are the properties written to the default configuration file.
var dfprops = []struct{ sect, prop, val string }{
	{"graph", "rankdir", "LR"},
	{"graph", "ranksep", ".1"},
	{"graph", "nodesep", ".1"},
	{"graph", "splines", "polyline"},
	{"graph", "ratio", "compress"},

	{"edge", "constraint", "true"},
	{"edge", "arrowhead", "vee"},
	{"edge", "arrowsize", ".4"},
	{"edge", "fontname", "Sans"},
	{"edge", "fontsize", "8"},

	{"node", "height", ".1"},
	{"node", "width", ".1"},
	{"node", "shape", "ellipse"},
	{"node", "fontname", "Sans"},
	{"node", "fontsize", "8"},

	{"node-sub", "main-style", "filled"},
	{"node-sub", "main-fillcolor", "darksalmon"},
	{"node-sub", "style", "filled"},
	{"node-sub", "fillcolor", "yellowgreen"},
	{"node-sub", "opt-style", "filled"},
	{"node-sub", "opt-fillcolor", "grey"},
}

// pkgdep is struct pkgdep.
type pkgdep struct {
	idx      int
	pkgver   string
	provides *plist.Array
}

var (
	confd *plist.Dict
	// pkgdepList is the SLIST: the newest entry first.
	pkgdepList []*pkgdep
)

// die is die(): the message, the text of errno if one is set, exit 1.
// What was written of the graph so far is still flushed.
func die(errno syscall.Errno, format string, a ...any) {
	fmt.Fprintf(os.Stderr, "xbps-dgraph: ERROR "+format, a...)
	if errno != 0 {
		fmt.Fprintf(os.Stderr, " (%s)\n", xbps.Strerror(errno))
	} else {
		fmt.Fprintf(os.Stderr, "\n")
	}
	cstdio.Exit(1)
}

func usage(fail bool) {
	fmt.Fprint(cstdio.Out,
		"Usage: xbps-dgraph [OPTIONS] [MODE] <pkgname>\n\n"+
			"OPTIONS\n"+
			" -C, --config <dir>        Path to confdir (xbps.d)\n"+
			" -c, --graph-config <file> Path to the graph configuration file\n"+
			" -d, --debug               Debug mode shown to stderr\n"+
			" -h, --help                Show usage\n"+
			" -M, --memory-sync         Remote repository data is fetched and stored\n"+
			"                           in memory, ignoring on-disk repodata archives.\n"+
			" -r, --rootdir <dir>       Full path to rootdir\n"+
			" -R, --repository          Enable repository mode. This mode explicitly\n"+
			"                           looks for packages in repositories.\n"+
			"MODE\n"+
			" -g, --gen-config          Generate a configuration file\n"+
			" -f, --fulldeptree         Generate a dependency graph\n"+
			" -m, --metadata            Generate a metadata graph (default mode)\n")
	if fail {
		cstdio.Exit(1)
	}
	cstdio.Exit(0)
}

func convertProptypeToString(o plist.Object) string {
	switch plist.TypeOf(o) {
	case plist.TypeArray:
		return "array"
	case plist.TypeBool:
		return "bool"
	case plist.TypeDict:
		return "dictionary"
	case plist.TypeNumber:
		return "integer"
	case plist.TypeString:
		return "string"
	case plist.TypeData:
		return "data"
	}
	return "(null)"
}

func createDefconf() *plist.Dict {
	d := plist.NewDict()
	for _, sect := range []string{"graph", "edge", "node", "node-sub"} {
		d.Set(sect, plist.NewDict())
	}
	for _, dfp := range dfprops {
		d.GetDict(dfp.sect).SetString(dfp.prop, dfp.val)
	}
	return d
}

func generateConfFile() {
	if err := plist.WriteFile(cfFile, createDefconf()); err != nil {
		die(xbps.Errno(err), "couldn't write conf_file to %s", cfFile)
	}
	cstdio.Printf("Wrote configuration file: %s\n", cfFile)
}

// cstring is printf("%s") of xbps_string_cstring_nocopy(): the text of
// a string object, "(null)" for anything else.
func cstring(o plist.Object) string {
	if s, ok := o.(plist.String); ok {
		return string(s)
	}
	return "(null)"
}

// writeConfPropertyOnStream is write_conf_property_on_stream(): the
// properties of one section of the configuration, as dot attributes.
func writeConfPropertyOnStream(section string) {
	sect := confd.GetDict(section)
	keys := sect.Keys()
	for x, key := range keys {
		cstdio.Printf("%s=\"%s\"", key, cstring(sect.Get(key)))
		if x+1 < len(keys) {
			cstdio.Printf(",")
		}
	}
}

// parseArrayInPkgDictionary is parse_array_in_pkg_dictionary(): a node
// for every property of the package, with its value, or with one node
// more for every string of an array.
func parseArrayInPkgDictionary(plistd, subConfd *plist.Dict) {
	// cfprop is the "const char *cfprop" a lookup that fails leaves as
	// it was: "(null)" at first, then whatever was found last.
	cfprop := "(null)"
	get := func(key string) string {
		if s, ok := subConfd.GetString(key); ok {
			cfprop = s
		}
		return cfprop
	}
	for _, tmpkeyname := range plistd.Keys() {
		keyobj := plistd.Get(tmpkeyname)
		keyname := strings.ReplaceAll(tmpkeyname, "-", "_")

		cstdio.Printf("	main -> %s [label=\"%s\"];\n", keyname, convertProptypeToString(keyobj))

		if a, ok := keyobj.(*plist.Array); ok {
			for x, sub := range a.Items() {
				s, ok := sub.(plist.String)
				if !ok {
					continue
				}
				cstdio.Printf("	%s -> %s_%d_string [label=\"string\"];\n", keyname, keyname, x)
				cstdio.Printf("	%s_%d_string [style=\"%s\",", keyname, x, get("style"))
				cstdio.Printf("fillcolor=\"%s\",label=\"%s\"];\n", get("fillcolor"), string(s))
			}
			continue
		}
		cstdio.Printf("	%s -> %s_value;\n", keyname, keyname)
		cstdio.Printf("	%s_value [style=\"%s\",", keyname, get("style"))
		cstdio.Printf("fillcolor=\"%s\"", get("fillcolor"))

		switch v := keyobj.(type) {
		case plist.Bool:
			if v {
				cstdio.Printf(",label=\"true\"")
			} else {
				cstdio.Printf(",label=\"false\"")
			}
		case plist.Data:
			cstdio.Printf(",label=\"%d bytes\"", len(v))
		case plist.Number:
			cstdio.Printf(",label=\"%d bytes\"", v.Uint64())
		case plist.String:
			cstdio.Printf(",label=\"%s\"", string(v))
		}
		cstdio.Printf("];\n")
	}
}

// matches is the test both loops of process_fulldeptree() make: the
// dependency is this package, or something this package provides.
func (pd *pkgdep) matches(dep string) bool {
	if xbps.PkgPatternMatch(pd.pkgver, dep) != 0 {
		return true
	}
	return pd.provides != nil && xbps.MatchVirtualPkgInArray(pd.provides, dep)
}

// processFulldeptree is process_fulldeptree(): a numbered node for
// every package of the tree, from its last to its first, and an edge
// to every node already there that a dependency of it names.
func processFulldeptree(h *xbps.Handle, pkgd *plist.Dict, rdeps *plist.Array, repomode bool) {
	pkgver := pkgd.Str("pkgver")

	for i := rdeps.Len() - 1; i >= 0; i-- {
		dep, _ := rdeps.GetString(i)
		if dep == pkgver {
			continue
		}
		pkgidx, found := 0, false
		for _, pd := range pkgdepList {
			if pd.pkgver == dep {
				found = true
				break
			}
			pkgidx++
		}
		var rpkgd *plist.Dict
		if repomode {
			rpkgd, _ = h.RpoolGetPkg(dep)
		} else {
			rpkgd = h.PkgdbGetPkg(dep)
		}
		if rpkgd == nil {
			ccrash.AssertFail("main.c", 373, "process_fulldeptree", "rpkgd")
		}
		if !found {
			pd := &pkgdep{idx: pkgidx, pkgver: dep, provides: rpkgd.GetArray("provides")}
			pkgdepList = append([]*pkgdep{pd}, pkgdepList...)
		}
		for _, rdep := range rpkgd.GetArray("run_depends").Items() {
			for _, ppd := range pkgdepList {
				if ppd.matches(cstring0(rdep)) {
					cstdio.Printf("\t%d -> %d;\n", pkgidx, ppd.idx)
				}
			}
		}
		cstdio.Printf("\t%d [label=\"%s\"", pkgidx, dep)
		if repomode && h.PkgdbGetPkg(dep) != nil {
			cstdio.Printf(",style=\"filled\",fillcolor=\"yellowgreen\"")
		}
		cstdio.Printf("]\n")
	}
	i := len(pkgdepList)
	cstdio.Printf("\t%d [label=\"%s\",style=\"filled\",fillcolor=\"darksalmon\"];\n", i, pkgver)
	for _, rdep := range pkgd.GetArray("run_depends").Items() {
		for _, pd := range pkgdepList {
			if pd.matches(cstring0(rdep)) {
				cstdio.Printf("\t%d -> %d;\n", i, pd.idx)
			}
		}
	}
}

// cstring0 is the text of a string object, empty for anything else.
func cstring0(o plist.Object) string {
	s, _ := o.(plist.String)
	return string(s)
}

// createDotGraph is create_dot_graph().
func createDotGraph(h *xbps.Handle, plistd *plist.Dict, repomode, fulldepgraph bool) {
	pkgver, ok := plistd.GetString("pkgver")
	if !ok {
		pkgver = "(null)"
	}

	cstdio.Printf("/* Graph created for %s by xbps-graph %s */\n\n", pkgver, xbps.Relver())
	cstdio.Printf("digraph pkg_dictionary {\n")

	cstdio.Printf("	graph [")
	writeConfPropertyOnStream("graph")
	if fulldepgraph {
		mode := "pkgdb"
		if repomode {
			mode = "repo"
		}
		cstdio.Printf(",label=\"[XBPS] %s full dependency graph [%s]\"];\n", pkgver, mode)
	} else {
		cstdio.Printf(",label=\"[XBPS] %s metadata properties\"];\n", pkgver)
	}

	cstdio.Printf("	edge [")
	writeConfPropertyOnStream("edge")
	cstdio.Printf("];\n")

	cstdio.Printf("	node [")
	writeConfPropertyOnStream("node")
	cstdio.Printf("];\n")

	if fulldepgraph {
		rdeps, rv := h.GetPkgFulldeptree(pkgver, repomode)
		if rdeps == nil {
			if rv == syscall.ENODEV {
				die(rv, "package depends on missing dependencies\n")
			}
			die(rv, "package dependencies couldn't be resolved (error %d)\n", int(rv))
		}
		processFulldeptree(h, plistd, rdeps, repomode)
	} else {
		cstdio.Printf("	main [")
		subConfd := confd.GetDict("node-sub")
		if cfprop, ok := subConfd.GetString("main-style"); ok {
			cstdio.Printf("style=%s,", cfprop)
		}
		if cfprop, ok := subConfd.GetString("main-fillcolor"); ok {
			cstdio.Printf("fillcolor=\"%s\",", cfprop)
		}
		cstdio.Printf("label=\"Dictionary\"];\n")

		var rdeps *plist.Array
		if repomode {
			rdeps, _ = h.RpoolGetPkgRevdeps(pkgver)
		} else {
			rdeps = h.PkgdbGetPkgRevdeps(pkgver)
		}
		if rdeps.Len() > 0 {
			plistd.Set("requiredby", rdeps)
		}
		parseArrayInPkgDictionary(plistd, subConfd)
	}
	cstdio.Printf("}\n")
}

// mmapErrno is the errno proplib's _prop_object_internalize_map_file()
// leaves for a file that opens but that Go does not read: a directory,
// which proplib maps as it maps a file. What mmap() says of it depends
// on the kernel and on its security module (EACCES on one host, ENODEV
// on another), so it is asked, with the length proplib asks for: the
// size rounded up to pages, and a guard page more when the size is a
// multiple of a page.
func mmapErrno(path string) syscall.Errno {
	fd, err := syscall.Open(path, syscall.O_RDONLY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return xbps.Errno(err)
	}
	defer syscall.Close(fd)
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		return xbps.Errno(err)
	}
	pg := int64(os.Getpagesize())
	size := (st.Size + pg - 1) &^ (pg - 1)
	if st.Size%pg == 0 {
		size += pg
	}
	b, err := syscall.Mmap(fd, 0, int(size), syscall.PROT_READ, syscall.MAP_SHARED)
	if err != nil {
		return xbps.Errno(err)
	}
	// No filesystem maps a directory; were one to, what proplib read
	// there would be no dictionary.
	syscall.Munmap(b)
	return syscall.EINVAL
}

// confFromFile is xbps_plist_dictionary_from_file() and the errno it
// leaves when it returns NULL: that of the system call for a file that
// cannot be read, EINVAL for one that is neither a dictionary nor
// compressed, and none at all for a compressed file that is not a
// dictionary.
func confFromFile(path string) (*plist.Dict, syscall.Errno) {
	d, err := plist.DictFromFile(path)
	if err == nil {
		return d, 0
	}
	xbps.Dbgf("xbps: failed to internalize dict from %s\n", path)
	if !errors.Is(err, plist.ErrSyntax) {
		if errno := xbps.Errno(err); errno != syscall.EISDIR {
			return nil, errno
		}
		return nil, mmapErrno(path)
	}
	if f, err := os.Open(path); err == nil {
		defer f.Close()
		if zr, err := gzip.NewReader(f); err == nil {
			if _, err := io.Copy(io.Discard, zr); err == nil {
				return nil, 0
			}
		}
	}
	return nil, syscall.EINVAL
}

func main() {
	ccrash.LikeC()
	p := getopt.New(os.Args, "C:c:dfghMmRr:V", []getopt.Option{
		{Name: "config", HasArg: true, Val: 'C'},
		{Name: "graph-config", HasArg: true, Val: 'c'},
		{Name: "debug", Val: 'd'},
		{Name: "fulldeptree", Val: 'f'},
		{Name: "gen-config", Val: 'g'},
		{Name: "help", Val: 'h'},
		{Name: "memory-sync", Val: 'M'},
		{Name: "metadata", Val: 'm'},
		{Name: "repository", Val: 'R'},
		{Name: "rootdir", HasArg: true, Val: 'r'},
		{Name: "version", Val: 'V'},
	})
	var h xbps.Handle
	confFile := cfFile
	repomode, fulldepgraph := false, false
	for {
		c, arg := p.Next()
		if c == -1 {
			break
		}
		switch c {
		case 'C':
			h.Confdir = arg
		case 'c':
			confFile = arg
		case 'd':
			h.Flags |= xbps.FlagDebug
		case 'f':
			fulldepgraph = true
		case 'g':
			generateConfFile()
			cstdio.Exit(0)
		case 'h':
			usage(false)
		case 'M':
			h.Flags |= xbps.FlagReposMemsync
		case 'm':
		case 'R':
			repomode = true
		case 'r':
			h.Rootdir = arg
		default:
			// -V too: upstream's switch has its case under 'v',
			// which is not an option.
			usage(true)
		}
	}
	args := p.Args()
	if len(args) == 0 {
		usage(true)
	}
	pkg := args[0]

	if rv := h.Init(); rv != 0 {
		// errno is what the failed call left: getcwd()'s, for the one
		// failure there is a way to make.
		errno := rv
		if rv == syscall.ENOBUFS {
			errno = syscall.ENOENT
		}
		die(errno, "failed to initialize libxbps: %s", xbps.Strerror(rv))
	}

	// If -c not set and config file does not exist, use defaults.
	var errno syscall.Errno
	if confd, errno = confFromFile(confFile); confd == nil {
		if errno != syscall.ENOENT {
			die(errno, "cannot read conf file `%s'", confFile)
		}
		confd = createDefconf()
	}

	var plistd *plist.Dict
	errno = syscall.ENOENT
	if repomode {
		plistd, errno = h.RpoolGetPkg(pkg)
	} else {
		if plistd = h.PkgdbGetPkg(pkg); h.PkgdbErrno() != 0 {
			errno = h.PkgdbErrno()
		}
	}
	if plistd == nil {
		die(errno, "cannot find `%s' package", pkg)
	}

	createDotGraph(&h, plistd, repomode, fulldepgraph)
	cstdio.Exit(0)
}
