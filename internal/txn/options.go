package txn

import "github.com/sunlightlinux/slxbps/internal/getopt"

// Options are the command line options of a tool, for getopt.New.
type Options struct {
	Short string
	Long  []getopt.Option
}

// InstallOptions are those of xbps-install, RemoveOptions those of
// xbps-remove. slxbps reads with them what it is about to run.
var (
	InstallOptions = Options{"AC:c:DdfhIiMnR:r:SuUVvy", []getopt.Option{
		{Name: "automatic", Val: 'A'},
		{Name: "config", HasArg: true, Val: 'C'},
		{Name: "cachedir", HasArg: true, Val: 'c'},
		{Name: "debug", Val: 'd'},
		{Name: "download-only", Val: 'D'},
		{Name: "force", Val: 'f'},
		{Name: "help", Val: 'h'},
		{Name: "ignore-conf-repos", Val: 'i'},
		{Name: "ignore-file-conflicts", Val: 'I'},
		{Name: "memory-sync", Val: 'M'},
		{Name: "dry-run", Val: 'n'},
		{Name: "repository", HasArg: true, Val: 'R'},
		{Name: "rootdir", HasArg: true, Val: 'r'},
		{Name: "sync", Val: 'S'},
		{Name: "unpack-only", Val: 'U'},
		{Name: "update", Val: 'u'},
		{Name: "verbose", Val: 'v'},
		{Name: "version", Val: 'V'},
		{Name: "yes", Val: 'y'},
		{Name: "reproducible", Val: 1},
		{Name: "staging", Val: 2},
	}}
	RemoveOptions = Options{"C:c:dFfhnOoRr:vVy", []getopt.Option{
		{Name: "config", HasArg: true, Val: 'C'},
		{Name: "cachedir", HasArg: true, Val: 'c'},
		{Name: "debug", Val: 'd'},
		{Name: "force-revdeps", Val: 'F'},
		{Name: "force", Val: 'f'},
		{Name: "help", Val: 'h'},
		{Name: "dry-run", Val: 'n'},
		{Name: "clean-cache", Val: 'O'},
		{Name: "remove-orphans", Val: 'o'},
		{Name: "recursive", Val: 'R'},
		{Name: "rootdir", HasArg: true, Val: 'r'},
		{Name: "verbose", Val: 'v'},
		{Name: "version", Val: 'V'},
		{Name: "yes", Val: 'y'},
	}}
)
