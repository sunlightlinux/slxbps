package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// settingsPath is the file of slxbps' own settings, under the root
// directory. XBPS' configuration, etc/xbps.d, is not the place for
// them: its keys are XBPS' to give a meaning to, and a key the tools
// do not know is passed over there without a word, a misspelt one
// included.
const settingsPath = "etc/slxbps.conf"

// settings is what the file can say.
type settings struct {
	// Repack: operations that replace or remove versions repack them
	// first, as with --repack.
	Repack bool
}

// parseSettings reads the text of a settings file: lines "key=value",
// empty lines, and comments from a "#" at the start of a line. A line
// that is none of these is an error and so is a key that is not
// known: what was meant by it is not being done, and that is to be
// found out now and not when the way back is needed.
func parseSettings(text string) (settings, error) {
	var s settings
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if !ok {
			return s, fmt.Errorf("line %d: not \"key=value\"", i+1)
		}
		switch key {
		case "repack":
			switch value {
			case "true":
				s.Repack = true
			case "false":
				s.Repack = false
			default:
				return s, fmt.Errorf("line %d: repack is true or false, not %q", i+1, value)
			}
		default:
			return s, fmt.Errorf("line %d: unknown setting %q", i+1, key)
		}
	}
	return s, nil
}

// readSettings reads the settings of a root directory. No file means
// the defaults.
func readSettings(rootdir string) (settings, error) {
	path := filepath.Join(rootdir, settingsPath)
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return settings{}, nil
	}
	if err != nil {
		return settings{}, err
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return settings{}, fmt.Errorf("%s: not a regular file", path)
	}
	// A settings file is a few lines; more than this is not one.
	data, err := io.ReadAll(io.LimitReader(f, 1<<20+1))
	if err != nil {
		return settings{}, fmt.Errorf("%s: %v", path, err)
	}
	if len(data) > 1<<20 {
		return settings{}, fmt.Errorf("%s: too large for a settings file", path)
	}
	s, err := parseSettings(string(data))
	if err != nil {
		return settings{}, fmt.Errorf("%s: %v", path, err)
	}
	return s, nil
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
	// The root directory is the one everything else is under: the
	// configuration of XBPS can name another than -r does.
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return false, exitFailure
	}
	s, err := readSettings(h.Rootdir)
	if err != nil {
		e.errorf("%v", err)
		return false, exitFailure
	}
	if e.opts.has("no-repack") {
		return false, exitOK
	}
	return s.Repack || e.opts.has("repack"), exitOK
}
