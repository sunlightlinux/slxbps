// Package reponews keeps what came new to the repositories. An index
// of XBPS says what a repository has and not since when: to say what
// is new, somebody has to remember what was there before. Each time
// the index of a repository is seen changed, the packages that were
// not in it and those with another version than before are written
// down with the time; "slxbps list-newest" reads that.
//
// Two files under the root directory: what each repository had when
// it was last looked at, and the list of what came new since.
package reponews

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"
)

const (
	// StatePath has what each repository had, NewsPath what came new,
	// one change to a line, the oldest first.
	StatePath = "var/db/slxbps/repo-index"
	NewsPath  = "var/db/slxbps/repo-news"

	// MaxNews is how many changes are kept: the oldest go.
	MaxNews = 20000
	// Forget is how long a repository that is no longer looked at
	// stays remembered. One that comes back later starts anew, with
	// nothing new in it.
	Forget = 180 * 24 * time.Hour

	maxState = 64 << 20
	maxNews  = 16 << 20
	format   = 1
)

// Change is a package that came to a repository, or came at another
// version.
type Change struct {
	// Time is when it was noticed, which is when the index was looked
	// at and not when the repository got the package.
	Time       time.Time `json:"time"`
	Repository string    `json:"repository"`
	Name       string    `json:"name"`
	Pkgver     string    `json:"pkgver"`
	// Old is the version it replaced, empty for a package that was
	// not there.
	Old string `json:"old"`
}

// Repo is a repository as it is now. Stamp changes when its index
// does; Load reads the index, name to pkgver, and is called only
// when the stamp is not the one remembered. A repository has an index
// for each architecture, and what it had is remembered for each: Arch
// is the one looked at.
type Repo struct {
	URL   string
	Arch  string
	Stamp string
	Load  func() (map[string]string, error)
}

type known struct {
	Stamp string            `json:"stamp"`
	Seen  time.Time         `json:"seen"`
	Pkgs  map[string]string `json:"packages"`
}

type state struct {
	Format       int               `json:"format"`
	Repositories map[string]*known `json:"repositories"`
}

// Diff lists what new has that old has not, or has at another
// version, by name.
func Diff(old, new map[string]string) []Change {
	var changes []Change
	for name, pkgver := range new {
		if was, ok := old[name]; !ok || was != pkgver {
			changes = append(changes, Change{Name: name, Pkgver: pkgver, Old: was})
		}
	}
	sort.Slice(changes, func(i, j int) bool { return changes[i].Name < changes[j].Name })
	return changes
}

// readLimited reads a regular file of at most max bytes; one that is
// not there is no data and no error.
func readLimited(path string, max int64) ([]byte, error) {
	fi, err := os.Lstat(path)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: not a regular file", path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, fmt.Errorf("%s: larger than %d bytes", path, max)
	}
	return data, nil
}

// TempPrefix begins the name of a file that is being written, beside
// the one it takes the place of. Both have one writer, the holder of
// the lock of the root directory: one that is there when the lock is
// taken was left by a run that was killed.
const TempPrefix = ".slxbps-"

// writeFile replaces path with data through a temporary file beside
// it: a reader sees the old file or the new one.
func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), TempPrefix+"*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Chmod(0o644)
	}
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func readState(rootdir string) (*state, error) {
	st := &state{Format: format, Repositories: map[string]*known{}}
	data, err := readLimited(filepath.Join(rootdir, StatePath), maxState)
	if err != nil || data == nil {
		return st, err
	}
	var got state
	if err := json.Unmarshal(data, &got); err != nil {
		return st, fmt.Errorf("%s: %v", StatePath, err)
	}
	if got.Format != format {
		return st, fmt.Errorf("%s: format %d is not one this slxbps reads", StatePath, got.Format)
	}
	// An entry that says nothing ("null") is none.
	for key, k := range got.Repositories {
		if k != nil {
			st.Repositories[key] = k
		}
	}
	return st, nil
}

// News reads the changes written down, the oldest first. A line that
// cannot be read is an error: the file is this package's own.
func News(rootdir string) ([]Change, error) {
	data, err := readLimited(filepath.Join(rootdir, NewsPath), maxNews)
	if err != nil {
		return nil, err
	}
	var news []Change
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	for n := 1; sc.Scan(); n++ {
		if len(bytes.TrimSpace(sc.Bytes())) == 0 {
			continue
		}
		var c Change
		if err := json.Unmarshal(sc.Bytes(), &c); err != nil {
			return nil, fmt.Errorf("%s: line %d: %v", NewsPath, n, err)
		}
		news = append(news, c)
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("%s: %v", NewsPath, err)
	}
	return news, nil
}

// Update looks at the repositories and returns what came new to
// those whose index changed since it was last looked at, by
// repository in the order given and by name, all with the time now.
// A repository seen for the first time has nothing new: what it has
// is where it starts.
//
// With save, what was found is added to the news and what the
// repositories have is remembered; the error is then that of
// writing, and the changes are returned with it. Without, nothing is
// written and the next call finds the same.
func Update(rootdir string, repos []Repo, now time.Time, save bool) ([]Change, error) {
	st, err := readState(rootdir)
	if err != nil {
		// What cannot be read is started anew, and nothing is new.
		st = &state{Format: format, Repositories: map[string]*known{}}
	}
	var changes []Change
	dirty := false
	var loadErr error
	// The time is the look's own: what was found in one look has one
	// time, and two looks never the same.
	when := now.UTC()
	for _, r := range repos {
		key := r.Arch + " " + r.URL
		k := st.Repositories[key]
		if k != nil && k.Stamp == r.Stamp {
			// Kept from being forgotten, without a write a call.
			if now.Sub(k.Seen) > 24*time.Hour {
				k.Seen, dirty = now, true
			}
			continue
		}
		pkgs, err := r.Load()
		if err != nil {
			loadErr = errors.Join(loadErr, fmt.Errorf("%s: %v", r.URL, err))
			continue
		}
		if k != nil {
			for _, c := range Diff(k.Pkgs, pkgs) {
				c.Time, c.Repository = when, r.URL
				changes = append(changes, c)
			}
		}
		st.Repositories[key] = &known{Stamp: r.Stamp, Seen: now, Pkgs: pkgs}
		dirty = true
	}
	for url, k := range st.Repositories {
		if now.Sub(k.Seen) > Forget {
			delete(st.Repositories, url)
			dirty = true
		}
	}
	if !save || !dirty {
		return changes, loadErr
	}
	// The news first: were the state written and the news not, what
	// came new would never be told. News that cannot be read are not
	// written over, and the state stays too: what is new now is found
	// again when they can be.
	if len(changes) > 0 {
		news, err := News(rootdir)
		if err != nil {
			return changes, err
		}
		news = append(news, changes...)
		if len(news) > MaxNews {
			news = news[len(news)-MaxNews:]
		}
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(false)
		for _, c := range news {
			if err := enc.Encode(c); err != nil {
				return changes, err
			}
		}
		if err := writeFile(filepath.Join(rootdir, NewsPath), b.Bytes()); err != nil {
			return changes, err
		}
	}
	data, err := json.Marshal(st)
	if err != nil {
		return changes, err
	}
	if err := writeFile(filepath.Join(rootdir, StatePath), data); err != nil {
		return changes, err
	}
	return changes, loadErr
}
