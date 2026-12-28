// Package settings reads the settings of the slxbps command: a file
// of its own under the root directory. XBPS' configuration,
// etc/xbps.d, is not the place for them: its keys are XBPS' to give a
// meaning to, and a key the tools do not know is passed over there
// without a word, a misspelt one included.
package settings

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/sunlightlinux/slxbps/internal/fnmatch"
	"github.com/sunlightlinux/slxbps/internal/statefile"
)

// Path of the file under the root directory.
const Path = "etc/slxbps.conf"

// MaxHistoryKeep bounds history-keep: more entries than this are not
// a number anybody means.
const MaxHistoryKeep = 1000000

// MaxDownloadRetries bounds download-retries and --retry: the waits
// between the tries double, and ten of them are long already.
const MaxDownloadRetries = 10

// MaxBandwidthLimit bounds bandwidth-limit and --bandwidth-limit, in KB
// a second: no line is faster, and what is meant is another number.
const MaxBandwidthLimit = 10000000

// ParseBandwidth reads a limit: digits, no sign and no unit.
func ParseBandwidth(s string) (int, bool) {
	n, err := strconv.Atoi(s)
	return n, err == nil && n >= 0 && n <= MaxBandwidthLimit && strings.Trim(s, "0123456789") == ""
}

// Settings is what the file can say. The zero value is what no file
// says.
type Settings struct {
	// Repack: operations that replace or remove versions repack them
	// first, as with --repack.
	Repack bool
	// HistoryKeep is how many of the newest entries of the history
	// stay when an operation is recorded; 0 keeps them all.
	HistoryKeep int
	// DownloadRetries: a run that stops because a download failed is
	// run again, up to this many times, as with --retry.
	DownloadRetries int
	// BandwidthLimit is how many KB a second the downloads may take, as
	// with --bandwidth-limit; 0 is no limit.
	BandwidthLimit int
	// Exclude: an upgrade leaves the installed packages whose name
	// matches one of these patterns at their version, as with
	// --exclude-from.
	Exclude []string
}

// Parse reads the text of a settings file: lines "key=value", empty
// lines, and comments from a "#" at the start of a line. A line that
// is none of these is an error and so is a key that is not known:
// what was meant by it is not being done, and that is to be found out
// when the file is read and not when the way back is needed. A key
// given twice has its last value, as in xbps.d.
func Parse(text string) (Settings, error) {
	var s Settings
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		key, value = strings.TrimSpace(key), strings.TrimSpace(value)
		if !ok {
			return Settings{}, fmt.Errorf("line %d: not \"key=value\"", i+1)
		}
		switch key {
		case "repack":
			switch value {
			case "true":
				s.Repack = true
			case "false":
				s.Repack = false
			default:
				return Settings{}, fmt.Errorf("line %d: repack is true or false, not %q", i+1, value)
			}
		case "history-keep":
			n, err := strconv.Atoi(value)
			// Digits only: Atoi takes a sign.
			if err != nil || n < 1 || n > MaxHistoryKeep || strings.Trim(value, "0123456789") != "" {
				return Settings{}, fmt.Errorf("line %d: history-keep is a number from 1 to %d, not %q", i+1, MaxHistoryKeep, value)
			}
			s.HistoryKeep = n
		case "download-retries":
			n, err := strconv.Atoi(value)
			if err != nil || n < 0 || n > MaxDownloadRetries || strings.Trim(value, "0123456789") != "" {
				return Settings{}, fmt.Errorf("line %d: download-retries is a number from 0 to %d, not %q", i+1, MaxDownloadRetries, value)
			}
			s.DownloadRetries = n
		case "bandwidth-limit":
			n, ok := ParseBandwidth(value)
			if !ok {
				return Settings{}, fmt.Errorf("line %d: bandwidth-limit is a number of KB a second from 0 to %d, not %q", i+1, MaxBandwidthLimit, value)
			}
			s.BandwidthLimit = n
		case "exclude":
			// Several to the line, with blanks between them, which no
			// name of a package has.
			s.Exclude = nil
			for _, p := range strings.Fields(value) {
				if !fnmatch.Valid(p) {
					return Settings{}, fmt.Errorf("line %d: exclude: %q is not a pattern", i+1, p)
				}
				// It would match nothing, and what was meant by it
				// would be upgraded.
				if c := strings.IndexAny(p, "#,\"'<>="); c >= 0 {
					hint := "patterns of names, with blanks between them"
					if p[c] == '#' {
						hint = "a comment has a line of its own"
					}
					return Settings{}, fmt.Errorf("line %d: exclude: %q has a %q, which no name of a package has: %s", i+1, p, p[c:c+1], hint)
				}
				s.Exclude = append(s.Exclude, p)
			}
		default:
			return Settings{}, fmt.Errorf("line %d: unknown setting %q", i+1, key)
		}
	}
	return s, nil
}

// maxSize is the most a settings file has: it is a few lines, and more
// than this is not one.
const maxSize = 1 << 20

// Read reads the settings of a root directory. No file means the
// zero value. An error names the file. The file may be a symbolic link
// that follow takes: it is the administrator's, who may keep it
// elsewhere.
func Read(rootdir string, follow func(path string) bool) (Settings, error) {
	file := filepath.Join(rootdir, Path)
	data, err := statefile.ReadLinked(file, maxSize, follow)
	if errors.Is(err, os.ErrNotExist) {
		// A link to nowhere is a file that cannot be read, not no file.
		if _, lerr := os.Lstat(file); lerr != nil {
			return Settings{}, nil
		}
	}
	if err != nil {
		return Settings{}, err
	}
	s, err := Parse(string(data))
	if err != nil {
		return Settings{}, fmt.Errorf("%s: %v", file, err)
	}
	return s, nil
}
