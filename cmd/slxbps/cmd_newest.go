package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sunlightlinux/slxbps/internal/reponews"
	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// repodataPath is where the index of a repository is on this system:
// in the repository itself, or for a remote one under the package
// database's directory, where it was last fetched to.
func repodataPath(h *xbps.Handle, uri string) string {
	if !xbps.IsRemote(uri) {
		return filepath.Join(uri, h.Arch()+"-repodata")
	}
	dir, ok := xbps.RemoteRepoString(uri)
	if !ok {
		return ""
	}
	return filepath.Join(h.Metadir, dir, h.Arch()+"-repodata")
}

// lookAtRepos compares the indexes of the repositories with what they
// had when they were last looked at: see package reponews. With
// save, what is found is written down. A repository without an index
// here is not looked at.
func lookAtRepos(e *env, h *xbps.Handle, now time.Time, save bool) ([]reponews.Change, error) {
	var repos []reponews.Repo
	for _, uri := range h.Repositories {
		uri := uri
		path := repodataPath(h, uri)
		fi, err := os.Stat(path)
		if path == "" || err != nil || !fi.Mode().IsRegular() {
			continue
		}
		repos = append(repos, reponews.Repo{
			URL:   redactURL(uri),
			Arch:  h.Arch(),
			Stamp: fmt.Sprintf("%d-%d", fi.ModTime().UnixNano(), fi.Size()),
			Load: func() (map[string]string, error) {
				// What the library has to say of an index it cannot
				// read was said by the tool that fetched it, or is
				// said here as this function's error.
				defer func(w io.Writer) { xbps.Stderr = w }(xbps.Stderr)
				xbps.Stderr = io.Discard
				r, rv := h.RepoOpen(uri)
				if rv != 0 {
					return nil, fmt.Errorf("%s", xbps.Strerror(rv))
				}
				pkgs := map[string]string{}
				xbps.DictForeach(r.Idx, func(d *plist.Dict, name string, _ *bool) int {
					if pkgver := d.Str("pkgver"); pkgver != "" {
						pkgs[name] = pkgver
					}
					return 0
				})
				return pkgs, nil
			},
		})
	}
	return reponews.Update(h.Rootdir, repos, now, save)
}

// noteRepoNews is called after a command that fetched the indexes:
// what came new with them is written down, for "list-newest". It
// says nothing: a system where that cannot be written has no such
// list, and the command that was asked for has been done.
func noteRepoNews(e *env) {
	h, err := e.handle()
	if err != nil {
		return
	}
	unlock, rv := e.lock(h.Rootdir)
	if rv != exitOK {
		return
	}
	defer unlock()
	lookAtRepos(e, h, time.Now(), true)
}

// jsonNews is a package of list-newest.
type jsonNews struct {
	Name       string `json:"name"`
	Version    string `json:"version"`
	Pkgver     string `json:"pkgver"`
	Was        string `json:"was"` // the version before, empty for a new package
	Repository string `json:"repository"`
	Noticed    string `json:"noticed"` // RFC 3339, UTC
}

func init() {
	register(&command{
		name: "list-newest", alias: "ln", group: "Queries", operand: "[REPOSITORY...]",
		summary: "List the packages that came new to the repositories",
		long: "Lists the packages that the repositories did not have, or had at another\n" +
			"version, before their indexes were last fetched. An index of XBPS does\n" +
			"not say since when a package is there, so slxbps remembers what each\n" +
			"repository had and writes down what is different each time it finds an\n" +
			"index changed: after \"update-repo\", an \"upgrade\" or a --sync of its\n" +
			"own, and here, for indexes fetched otherwise. The time shown is when\n" +
			"that was noticed.\n" +
			"\n" +
			"Without options, what was noticed the last time there was something;\n" +
			"--last N goes back N such times, and --since DATE to every time from\n" +
			"that day on (\"2026-12-01\", or \"2026-12-01 18:00\", local time). A\n" +
			"repository seen for the first time has nothing new: what it has is\n" +
			"where the list starts.\n" +
			"\n" +
			"With repositories, by their names in \"list-repo\" or their URLs, only\n" +
			"what came to those, as eopkg's \"list-newest REPO\"; the times counted\n" +
			"are then those when one of them had something new.",
		flags: []flag{
			{"last", 'l', "N", "What was noticed the last N times, not the last one only"},
			{"since", 0, "DATE", "What was noticed from this day (YYYY-MM-DD [HH:MM], local time) on"},
			{"new", 0, "", "Only the packages that were not there, not the new versions"},
		},
		json: true, reads: true,
		max: -1,
		run: func(e *env, repos []string) int {
			// With --memory-sync an index is what the repository has
			// at this moment and is not kept: the indexes compared
			// here are those on this system.
			if e.opts.has("memory-sync") {
				e.errorf("list-newest: not with --memory-sync: it compares the indexes as they were fetched to this system")
				return exitUsage
			}
			last := 1
			if e.opts.has("last") {
				n, err := strconv.Atoi(e.opts.last("last", ""))
				if err != nil || n < 1 {
					e.errorf("list-newest: --last %s: not a number of times, 1 or more", e.opts.last("last", ""))
					return exitUsage
				}
				last = n
			}
			var since time.Time
			if e.opts.has("since") {
				if e.opts.has("last") {
					e.errorf("list-newest: --last or --since, not both")
					return exitUsage
				}
				t, err := parseDay(e.opts.last("since", ""))
				if err != nil {
					e.errorf("list-newest: --since %s: not a day, as 2026-12-01 or 2026-12-01 18:00", e.opts.last("since", ""))
					return exitUsage
				}
				since = t
			}
			h, err := e.handle()
			if err != nil {
				e.errorf("%v", err)
				return exitFailure
			}
			unlock, rv := e.lock(h.Rootdir)
			if rv != exitOK {
				return rv
			}
			defer unlock()
			news, err := reponews.News(h.Rootdir)
			if err != nil {
				e.errorf("list-newest: %v\nRemoving %s starts the list anew.", err, filepath.Join(h.Rootdir, reponews.NewsPath))
				return exitFailure
			}
			// The changes have the URL as it is shown. One that no
			// configuration has any more is known by them alone.
			var only []string
			for _, r := range repos {
				if !slices.ContainsFunc(news, func(c reponews.Change) bool { return c.Repository == r }) {
					url, rv := e.repositoryURL(r)
					if rv != exitOK {
						return rv
					}
					r = redactURL(url)
				}
				only = append(only, r)
			}
			// What is found now is shown whether or not it can be
			// written down, which only root can: that it cannot is
			// not said. It is written also when nothing is new: a
			// repository seen for the first time is remembered from
			// now.
			pending, err := lookAtRepos(e, h, time.Now(), !e.opts.has("dry-run"))
			if err != nil && !errors.Is(err, fs.ErrPermission) && !errors.Is(err, syscall.EROFS) {
				e.errorf("list-newest: %v", err)
			}
			news = append(news, pending...)
			where := "the repositories"
			if len(only) > 0 {
				where = strings.Join(only, ", ")
				news = slices.DeleteFunc(news, func(c reponews.Change) bool { return !slices.Contains(only, c.Repository) })
			}
			// The last times, the latest first; within one, as written.
			// A clock that was put back leaves an earlier time after a
			// later one: the last is what was written last, and those
			// since a date are looked for in all of them.
			var times []time.Time
			for i := len(news) - 1; i >= 0; i-- {
				switch at := news[i].Time; {
				case slices.ContainsFunc(times, at.Equal), !since.IsZero() && at.Before(since):
				case since.IsZero() && len(times) == last:
					i = 0
				default:
					times = append(times, at)
				}
			}
			list := []jsonNews{}
			added := 0
			for _, t := range times {
				for _, c := range news {
					if !c.Time.Equal(t) || (e.opts.has("new") && c.Old != "") {
						continue
					}
					if c.Old == "" {
						added++
					}
					list = append(list, jsonNews{
						Name: c.Name, Version: strings.TrimPrefix(c.Pkgver, c.Name+"-"), Pkgver: c.Pkgver,
						Was: strings.TrimPrefix(c.Old, c.Name+"-"), Repository: c.Repository,
						Noticed: c.Time.UTC().Format(time.RFC3339),
					})
				}
			}
			if e.opts.has("json") {
				return e.jsonOut(list)
			}
			if len(news) == 0 {
				e.sayf("Nothing new was noticed in %s yet: what they have is compared each time their indexes are fetched (\"slxbps update-repo\").\n", where)
				return exitOK
			}
			if len(times) == 0 {
				e.printf("Nothing new was noticed since %s; the last time was %s.\n", since.Format("2006-01-02 15:04"), news[len(news)-1].Time.Local().Format("2006-01-02 15:04"))
				return exitOK
			}
			if len(list) == 0 {
				e.printf("No new package among what was noticed; without --new, the new versions.\n")
				return exitOK
			}
			rows := make([][]string, 0, len(list))
			for _, p := range list {
				was := p.Was
				if was == "" {
					was = "-"
				}
				when, _ := time.Parse(time.RFC3339, p.Noticed)
				rows = append(rows, []string{p.Name, p.Version, was, when.Local().Format("2006-01-02 15:04"), p.Repository})
			}
			e.table([]string{"PACKAGE", "VERSION", "WAS", "NOTICED", "REPOSITORY"}, rows)
			e.printf("\n%s: %d new, %d with a new version\n", plural(len(list), "package"), added, len(list)-added)
			return exitOK
		},
	})
}

// parseDay reads a day as the user writes it, in local time:
// "2026-12-01", or with the time of day "2026-12-01 18:00".
func parseDay(s string) (time.Time, error) {
	t, err := time.ParseInLocation("2006-01-02", s, time.Local)
	if err != nil {
		t, err = time.ParseInLocation("2006-01-02 15:04", s, time.Local)
	}
	return t, err
}
