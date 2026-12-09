// Package settings reads the settings of the slxbps command: a file
// of its own under the root directory. XBPS' configuration,
// etc/xbps.d, is not the place for them: its keys are XBPS' to give a
// meaning to, and a key the tools do not know is passed over there
// without a word, a misspelt one included.
package settings

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// Path of the file under the root directory.
const Path = "etc/slxbps.conf"

// MaxHistoryKeep bounds history-keep: more entries than this are not
// a number anybody means.
const MaxHistoryKeep = 1000000

// MaxDownloadRetries bounds download-retries and --retry: the waits
// between the tries double, and ten of them are long already.
const MaxDownloadRetries = 10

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
		default:
			return Settings{}, fmt.Errorf("line %d: unknown setting %q", i+1, key)
		}
	}
	return s, nil
}

// Read reads the settings of a root directory. No file means the
// zero value. An error names the file.
func Read(rootdir string) (Settings, error) {
	path := filepath.Join(rootdir, Path)
	// O_NONBLOCK: a FIFO put there is not waited on, only refused.
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if errors.Is(err, os.ErrNotExist) {
		return Settings{}, nil
	}
	if err != nil {
		return Settings{}, err
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return Settings{}, fmt.Errorf("%s: not a regular file", path)
	}
	// A settings file is a few lines; more than this is not one.
	const max = 1 << 20
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return Settings{}, fmt.Errorf("%s: %v", path, err)
	}
	if len(data) > max {
		return Settings{}, fmt.Errorf("%s: too large for a settings file", path)
	}
	s, err := Parse(string(data))
	if err != nil {
		return Settings{}, fmt.Errorf("%s: %v", path, err)
	}
	return s, nil
}
