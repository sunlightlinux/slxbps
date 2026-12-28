package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/sunlightlinux/slxbps/internal/history"
	"github.com/sunlightlinux/slxbps/internal/statefile"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// maxRepoUpdates is how many updates of repositories the history keeps:
// each has the whole list of packages, and a system may fetch its
// indexes every night and change nothing else for months.
const maxRepoUpdates = 50

// maxIndex is the most that is read of an index: that of fifteen
// thousand packages is two megabytes.
const maxIndex = 1 << 30

// repoIndex is the index of a repository as it was fetched.
type repoIndex struct {
	url  string
	data []byte // nil when there is none
}

// remoteIndexes reads the copies of the indexes of the remote
// repositories. The index of a local one is nobody's to fetch.
func remoteIndexes(h *xbps.Handle) []repoIndex {
	var list []repoIndex
	for _, uri := range h.Repositories {
		if !xbps.IsRemote(uri) {
			continue
		}
		data, _ := statefile.ReadLinked(repodataPath(h, uri), maxIndex, linkIsOurs)
		list = append(list, repoIndex{uri, data})
	}
	return list
}

// indexPrefix begins the names of the directories of packages, as runName
// has them.
const indexPrefix = "slxbps-index-"

// packages is what the index has, name to pkgver, without what waits in
// its stage unless XBPS is told to use that; ok is false for one that
// is not there or cannot be read.
func (ix repoIndex) packages(h *xbps.Handle) (pkgs map[string]string, ok bool) {
	if ix.data == nil {
		return nil, false
	}
	// The library reads a repository from its directory.
	dir, err := tempDir(runName(indexPrefix))
	if err != nil {
		// Nothing here says what became of it.
		dir, err = tempDirIn("/tmp", runName(indexPrefix))
	}
	if err != nil {
		return nil, false
	}
	defer os.RemoveAll(dir)
	removeLeft(filepath.Dir(dir), indexPrefix)
	if err := os.WriteFile(filepath.Join(dir, h.Arch()+"-repodata"), ix.data, 0o600); err != nil {
		return nil, false
	}
	// What is wrong with an index was said by the tool that fetched it.
	defer func(w io.Writer) { xbps.Stderr = w }(xbps.Stderr)
	xbps.Stderr = io.Discard
	r, rv := h.RepoOpen(dir)
	if rv != 0 {
		return nil, false
	}
	idx := r.Index
	if h.Flags&xbps.FlagUseStage != 0 {
		idx = r.Idx
	}
	pkgs = map[string]string{}
	for _, name := range idx.Keys() {
		if d := idx.GetDict(name); d != nil {
			pkgs[name] = d.Str("pkgver")
		}
	}
	return pkgs, true
}

func (ix repoIndex) digest() string {
	if ix.data == nil {
		return ""
	}
	sum := sha256.Sum256(ix.data)
	return hex.EncodeToString(sum[:])
}

// repoUpdates compares the indexes before a fetch with those after it.
func repoUpdates(h *xbps.Handle, before, after []repoIndex) []history.RepoUpdate {
	var list []history.RepoUpdate
	for i, now := range after {
		was := before[i]
		u := history.RepoUpdate{URL: redactURL(now.url), Before: was.digest(), After: now.digest(), Packages: -1}
		if now.data == nil || u.Before == u.After {
			continue
		}
		if pkgs, ok := now.packages(h); ok {
			u.Packages = len(pkgs)
			var had map[string]string
			if had, u.Compared = was.packages(h); u.Compared {
				for name, pkgver := range pkgs {
					if old, ok := had[name]; !ok {
						u.New++
					} else if old != pkgver {
						u.Updated++
					}
				}
				for name := range had {
					if _, ok := pkgs[name]; !ok {
						u.Gone++
					}
				}
			}
		}
		list = append(list, u)
	}
	return list
}

// recordedUpdate runs fetch, which fetches the indexes, and records it
// in the history, as eopkg does, when an index changed. It holds the
// lock from before it reads the indexes, as recorded does for the
// packages: two at once would each record what the other fetched.
func (e *env) recordedUpdate(h *xbps.Handle, fetch func() int) int {
	if e.opts.has("no-history") {
		return fetch()
	}
	unlock, rv := e.lockForChange()
	if rv != exitOK {
		return rv
	}
	defer unlock()
	before := remoteIndexes(h)
	rv = fetch()
	repos := repoUpdates(h, before, remoteIndexes(h))
	if len(repos) == 0 {
		return rv
	}
	cur, rootdir, err := e.snapshot()
	if err != nil {
		e.errorf("history: %v", err)
		return rv
	}
	st := history.Open(rootdir)
	// The record of a root directory that is being made starts with
	// what is first installed there.
	if ids, err := st.IDs(); err == nil && len(ids) == 0 && len(cur) == 0 {
		return rv
	}
	if err := catchUp(st, cur); err != nil {
		// Without the state before it, the entry would stand for
		// changes of packages that it did not make.
		e.errorf("history: %v", err)
		return rv
	}
	if err := st.Add(&history.Entry{Date: time.Now(), Type: history.UpdateRepo, Command: redact(e.argv), Status: rv, State: cur, Repos: repos}); err != nil {
		e.errorf("history: %v", err)
		return rv
	}
	if err := st.PruneUpdates(maxRepoUpdates); err != nil {
		e.errorf("history: %v", err)
	}
	// Settings that cannot be understood stop what changes the packages
	// before it starts; this did not, and goes without what they say.
	if set, srv := e.settings(); srv == exitOK {
		pruneBySetting(e, st, set)
	}
	return rv
}

// repoChanges is the CHANGES column of history for an update of
// repositories: what came to the indexes, is at another version or is
// gone, and how many had nothing to be compared with.
func repoChanges(repos []history.RepoUpdate) string {
	var added, updated, gone, compared, fresh int
	for _, u := range repos {
		if !u.Compared {
			fresh++
			continue
		}
		compared++
		added, updated, gone = added+u.New, updated+u.Updated, gone+u.Gone
	}
	var what []string
	if compared > 0 {
		what = append(what, fmt.Sprintf("indexes +%d ~%d -%d", added, updated, gone))
	}
	switch {
	case fresh == 1:
		what = append(what, "1 new index")
	case fresh > 1:
		what = append(what, strconv.Itoa(fresh)+" new indexes")
	}
	return strings.Join(what, ", ")
}

// showRepoUpdates is what "history N" shows of an update of
// repositories, a line for each whose index changed.
func (e *env) showRepoUpdates(repos []history.RepoUpdate) {
	var rows [][]string
	for _, u := range repos {
		row := []string{e.shown(u.URL), "?", "-", "-", "-"}
		if u.Packages >= 0 {
			row[1] = strconv.Itoa(u.Packages)
		}
		if u.Compared {
			row[2], row[3], row[4] = strconv.Itoa(u.New), strconv.Itoa(u.Updated), strconv.Itoa(u.Gone)
		}
		rows = append(rows, row)
	}
	e.printf("\n")
	e.table([]string{"REPOSITORY", "PACKAGES", "NEW", "UPDATED", "GONE"}, rows)
}

// noWayBack says, of an entry for an update of repositories, that there
// is none: it changed no package, and XBPS has no older index to go
// back to. The operation before it has the packages of that time.
func (e *env) noWayBack(st *history.Store, en *history.Entry) int {
	e.errorf("history: operation %d fetched indexes of repositories: it changed no package, and an index is not gone back to", en.ID)
	ids, _ := st.IDs()
	for i := len(ids) - 1; i >= 0; i-- {
		if ids[i] >= en.ID {
			continue
		}
		if prev, err := st.Load(ids[i]); err == nil && prev.Type != history.UpdateRepo {
			if e.opts.has("takeback") {
				e.errorf("\"slxbps history --takeback %d\" goes back to the packages of that time", prev.ID)
			}
			break
		}
	}
	return exitFailure
}
