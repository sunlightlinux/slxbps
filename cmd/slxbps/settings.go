package main

import (
	"fmt"
	"path/filepath"

	"github.com/sunlightlinux/slxbps/internal/settings"
)

// readSettings reads the settings of a root directory: not, as root,
// through a symbolic link that another user may have made.
func readSettings(rootdir string) (settings.Settings, error) {
	for _, p := range []string{filepath.Dir(settings.Path), settings.Path} {
		if path := filepath.Join(rootdir, p); !linkIsOurs(path) {
			return settings.Settings{}, fmt.Errorf("%s is a symbolic link that another user than root may have made: the settings are not read through one", path)
		}
	}
	return settings.Read(rootdir, linkIsOurs)
}

// settings reads the settings of the root directory. The status is
// not exitOK when they cannot be read, after the reason was written.
func (e *env) settings() (settings.Settings, int) {
	// The root directory is the one everything else is under: the
	// configuration of XBPS can name another than -r does.
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return settings.Settings{}, exitFailure
	}
	s, err := readSettings(h.Rootdir)
	if err != nil {
		e.errorf("%v", err)
		return settings.Settings{}, exitFailure
	}
	return s, exitOK
}

// settingsQuiet reads the settings as settings does, and says nothing
// of what is wrong with them: for a caller after what said it.
func (e *env) settingsQuiet() (settings.Settings, error) {
	h, err := e.handle()
	if err != nil {
		return settings.Settings{}, err
	}
	return readSettings(h.Rootdir)
}

// wantRepack says whether this operation repacks what it replaces or
// removes: by --repack or --no-repack when one is given, else by the
// settings. The status is not exitOK when that cannot be told, after
// the reason was written.
func (e *env) wantRepack() (bool, int) {
	if e.opts.has("repack") && e.opts.has("no-repack") {
		e.errorf("only one of --repack and --no-repack")
		return false, exitUsage
	}
	// Read even when an option decides: a file that cannot be read
	// is not left to be found on the day the option is forgotten.
	s, rv := e.settings()
	if rv != exitOK {
		return false, rv
	}
	if e.opts.has("no-repack") {
		return false, exitOK
	}
	return s.Repack || e.opts.has("repack"), exitOK
}
