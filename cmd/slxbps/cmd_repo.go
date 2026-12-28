package main

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/internal/repoconf"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// repoConf returns the configuration directories this command was
// pointed at.
func (e *env) repoConf() (repoconf.Conf, error) {
	h, err := e.handle()
	if err != nil {
		return repoconf.Conf{}, err
	}
	return repoconf.Conf{Confdir: h.Confdir, Sysconfdir: h.Sysconfdir, Rootdir: h.Rootdir}, nil
}

// repoChange runs one change of the repository configuration, which may
// be of several repositories, and says those that it changed.
func repoChange(e *env, what string, change func(c repoconf.Conf) ([]repoconf.Repo, error)) int {
	c, err := e.repoConf()
	if err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	if rv := e.writable(c.Confdir); rv != exitOK {
		return rv
	}
	// A file is read, changed and written: another slxbps doing the
	// same meanwhile would undo this change, or have its own undone.
	// Its files are not written through a link out of the root
	// directory, and neither is the lock made through one.
	unlock, rv := e.lockInRoot(c.Rootdir)
	if rv != exitOK {
		return rv
	}
	defer unlock()
	repos, err := change(c)
	for _, r := range repos {
		e.sayf("%s: %s (%s)\n", what, r.Name, redactURL(r.URL))
	}
	if err != nil {
		// Which may name a URL.
		e.errorf("%s", redactText(err.Error()))
		return exitFailure
	}
	return exitOK
}

// onlyRepository makes the rest of this command ask one repository
// alone, or those named, by their names in list-repo or their URLs:
// the tools are given them with --repository and the configured ones
// are left out, as with --ignore-conf-repos.
func (e *env) onlyRepository(namesOrURLs ...string) int {
	var urls []string
	for _, n := range namesOrURLs {
		url, rv := e.repositoryURL(n)
		if rv != exitOK {
			return rv
		}
		if !slices.Contains(urls, url) {
			urls = append(urls, url)
		}
	}
	// One named among those given with --repository is the choice of
	// one of them; another leaves those out, which is said.
	var left []string
	named := false
	for _, u := range e.opts["repository"] {
		if slices.Contains(urls, u) {
			named = true
		} else {
			left = append(left, u)
		}
	}
	if len(left) > 0 && !named {
		is := "is"
		if len(urls) > 1 {
			is = "are"
		}
		e.errorf("only %s %s asked; not %s", strings.Join(redact(urls), ", "), is, strings.Join(redact(left), ", "))
	}
	e.opts["repository"] = urls
	e.opts["ignore-conf-repos"] = []string{""}
	return exitOK
}

// repositoryURL is the URL of a repository, by its name in list-repo
// or that URL. One no file configures is taken when XBPS has it all
// the same (an include=, a --repository).
func (e *env) repositoryURL(nameOrURL string) (string, int) {
	url := ""
	if c, err := e.repoConf(); err == nil {
		r, err := c.Find(nameOrURL)
		switch {
		case err == nil:
			url = r.URL
			if r.Disabled && (!e.fetchesIndexes() || e.opts.has("dry-run")) {
				e.errorf("%s is disabled: its packages are as its index was when last fetched", redactURL(nameOrURL))
			}
		case !errors.Is(err, repoconf.ErrNotFound):
			e.errorf("%s", redactText(err.Error()))
			return "", exitUsage
		}
	}
	if url == "" {
		if h, err := e.handle(); err == nil {
			for _, u := range h.Repositories {
				if u == nameOrURL {
					url = u
				}
			}
		}
	}
	if url == "" {
		e.errorf("no repository %s: \"slxbps list-repo\" lists them", redactURL(nameOrURL))
		return "", int(syscall.ENOENT)
	}
	return url, exitOK
}

// repositoryIsNoName refuses a --repository that is the name of a
// repository in list-repo, as eopkg's takes, and neither a URL nor
// something that is there: XBPS would take it for a directory, find
// none, and go on with the configured repositories. A number is what
// eopkg's -R, --retry-attempts, takes.
func (e *env) repositoryIsNoName(c *command) int {
	for _, repo := range e.opts["repository"] {
		if xbps.IsRemote(repo) || strings.Contains(repo, "/") {
			continue
		}
		if _, err := os.Lstat(repo); err == nil {
			continue
		}
		if !e.namesRepository(repo) {
			if repo != "" && strings.Trim(repo, "0123456789") == "" {
				instead := fmt.Sprintf("here it is \"--retry %s\"", repo)
				if !c.downloads {
					instead = c.name + " downloads no package, and has none to try again"
				}
				e.errorf("%s: --repository %s: the option, -R for short, takes a URL or a directory, and there is none of that name\n-R is --retry-attempts in eopkg; %s", c.name, repo, instead)
				return exitUsage
			}
			continue
		}
		e.errorf("%s: --repository %s: that is the name of a repository, and the option takes a URL or a directory, to be asked before the configured ones\n%s", c.name, repo, thatRepository(c, repo))
		return exitUsage
	}
	return exitOK
}

// rootdirIsNoName refuses a --rootdir that is the name of a repository
// and no directory that is there: eopkg's -r is --repository, and the
// command would work on a new, empty root directory of that name in
// place of the system. The repositories are those of the command line
// without that option.
//
// An empty one is refused too: XBPS takes it for "/", and it is what
// -r "$ROOT" of a script gives when the variable is not set.
func (e *env) rootdirIsNoName(c *command) int {
	// So are the other two directories, which would be the usual ones.
	for _, o := range []struct{ name, usual string }{
		{"rootdir", "the running system is --rootdir /, or no such option"},
		{"config", "the usual directory is used without the option"},
		{"cachedir", "the usual directory is used without the option"},
	} {
		if e.opts.last(o.name, "/") == "" {
			e.errorf("%s: --%s is empty: %s", c.name, o.name, o.usual)
			return exitUsage
		}
	}
	dirs := e.opts["rootdir"]
	if len(dirs) == 0 {
		return exitOK
	}
	dir := dirs[len(dirs)-1]
	if strings.Contains(dir, "/") {
		return exitOK
	}
	if fi, err := os.Stat(dir); err == nil && fi.IsDir() {
		return exitOK
	}
	e.opts["rootdir"] = dirs[:len(dirs)-1]
	named := e.namesRepository(dir)
	e.opts["rootdir"] = dirs
	if !named {
		return exitOK
	}
	e.errorf("%s: --rootdir %s: that is the name of a repository, and the option, -r for short, takes the root directory of a system\n%s; a new root directory of that name is --rootdir ./%s", c.name, dir, thatRepository(c, dir), dir)
	return exitUsage
}

// namesRepository says whether a repository of list-repo has this name.
func (e *env) namesRepository(name string) bool {
	conf, err := e.repoConf()
	if err != nil {
		return false
	}
	r, err := conf.Find(name)
	return err == nil && r.Name == name
}

// thatRepository says how a command is given the repository of a name.
func thatRepository(c *command, name string) string {
	switch {
	case findLong(c.flags, "from") != nil:
		return fmt.Sprintf("\"slxbps %s --from %s\" asks that repository alone", c.name, name)
	case strings.HasPrefix(c.operand, "[REPOSITORY"):
		return fmt.Sprintf("\"slxbps %s %s\" is for that repository alone", c.name, name)
	}
	return "\"slxbps list-repo\" has its URL, for --repository=URL"
}

func parsePriority(e *env, s string) (int, bool) {
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 || n > 99 {
		e.errorf("invalid priority %q: a number from 0 to 99", s)
		return 0, false
	}
	return n, true
}

func init() {
	register(&command{
		name: "list-repo", alias: "lr", group: "Repositories",
		summary: "List the repositories, in the order they are used",
		long: "Lists the repositories of the configuration: first the enabled ones in\n" +
			"the order XBPS asks them for a package, then the disabled ones. With\n" +
			"--verbose the file that holds each is shown.",
		json: true, reads: true,
		run: func(e *env, _ []string) int {
			c, err := e.repoConf()
			if err != nil {
				e.errorf("%v", err)
				return exitFailure
			}
			repos, err := c.List()
			if err != nil {
				e.errorf("%v", err)
				return exitFailure
			}
			// What XBPS itself ends up with, without the repositories
			// of this command line: a file brought in by include= has
			// lines that are in no file of the two directories.
			var included []string
			saved := e.opts["repository"]
			delete(e.opts, "repository")
			h, err := e.handle()
			e.opts["repository"] = saved
			if err != nil {
				e.errorf("%v", err)
				return exitFailure
			}
			for _, url := range h.Repositories {
				known := false
				for _, r := range repos {
					known = known || (r.URL == url && !r.Disabled)
				}
				if !known {
					included = append(included, redactURL(url))
				}
			}
			if e.opts.has("json") {
				list := []jsonRepo{}
				n := 0
				for _, disabled := range []bool{false, true} {
					for _, r := range repos {
						if r.Disabled != disabled {
							continue
						}
						order := 0
						if !disabled {
							n++
							order = n
						}
						list = append(list, jsonRepo{r.Name, redactURL(r.URL), !disabled, order, r.File, true})
					}
				}
				for _, url := range included {
					list = append(list, jsonRepo{URL: url, Enabled: true})
				}
				return e.jsonOut(list)
			}
			if len(repos)+len(included) == 0 {
				e.printf("No repository is configured.\n")
				return exitOK
			}
			header := []string{"#", "NAME", "STATUS", "URL"}
			if e.opts.has("verbose") {
				header = append(header, "FILE")
			}
			var rows [][]string
			n := 0
			for _, disabled := range []bool{false, true} {
				for _, r := range repos {
					if r.Disabled != disabled {
						continue
					}
					num, status := "-", "disabled"
					if !disabled {
						n++
						num, status = strconv.Itoa(n), "enabled"
					}
					row := []string{num, r.Name, status, redactURL(r.URL)}
					if e.opts.has("verbose") {
						row = append(row, r.File)
					}
					rows = append(rows, row)
				}
			}
			e.table(header, rows)
			if len(included) > 0 {
				e.sayf("\nAlso used, from files that include= brings in, which slxbps does not manage:\n  %s\n",
					strings.Join(included, "\n  "))
			}
			return exitOK
		},
	}, &command{
		name: "add-repo", alias: "ar", group: "Repositories", operand: "NAME URL",
		summary: "Add a repository",
		long: "Adds a repository under a name of your choice: a URL (https://...) or an\n" +
			"absolute directory. It is written to NN-repository-NAME.conf in the\n" +
			"configuration directory, NN being the priority: files are read in the\n" +
			"order of their names, and the first repository that has a package gives\n" +
			"it. Repositories that packages declare, in the system directory, come\n" +
			"after all of these whatever the number. \"update-repo\" then fetches the\n" +
			"index and asks about the key; --sync does that at once for this one, as\n" +
			"eopkg's add-repo does.",
		runs: "xbps-install -S --repository=URL, with --sync",
		flags: []flag{
			{"priority", 'p', "NN", "Priority, 0 to 99, lower comes first (default: 50)"},
			{"sync", 'S', "", "Fetch the index of this repository at once, and ask about its key"},
		},
		min: 2, max: 2,
		run: func(e *env, a []string) int {
			prio := repoconf.DefaultPriority
			if e.opts.has("priority") {
				var ok bool
				if prio, ok = parsePriority(e, e.opts.last("priority", "")); !ok {
					return exitUsage
				}
			}
			rv := repoChange(e, "added", func(c repoconf.Conf) ([]repoconf.Repo, error) {
				if err := c.Add(a[0], a[1], prio); err != nil {
					return nil, err
				}
				r, err := c.Find(a[0])
				if err != nil {
					return nil, err
				}
				return []repoconf.Repo{r}, nil
			})
			if rv != exitOK || !e.opts.has("sync") {
				return rv
			}
			// The one added alone: the others are as they were.
			if rv := e.onlyRepository(a[0]); rv != exitOK {
				return rv
			}
			h, err := e.handle()
			if err != nil {
				e.errorf("%v", err)
				return exitFailure
			}
			if rv := e.writable(h.Metadir); rv != exitOK {
				return rv
			}
			return e.fetchIndexes(nil)
		},
	}, &command{
		name: "remove-repo", alias: "rr", group: "Repositories", operand: "NAME|URL...",
		summary: "Remove repositories",
		long: "Removes repositories from the configuration. One that a package's file in\n" +
			"the system directory declares cannot be removed, only disabled. When one\n" +
			"of those named is such a one or is not there, none is removed.",
		min: 1, max: -1,
		run: func(e *env, a []string) int {
			return repoChange(e, "removed", func(c repoconf.Conf) ([]repoconf.Repo, error) { return c.Remove(a...) })
		},
	}, &command{
		name: "disable-repo", alias: "dr", group: "Repositories", operand: "NAME|URL...",
		summary: "Stop using repositories, and keep them configured",
		long: "Disables a repository: its line stays in its file as a comment, and\n" +
			"\"enable-repo\" brings it back. For a repository of a system file, a copy\n" +
			"of the file in the configuration directory carries the change. Several\n" +
			"can be named; when one of them is not there, none is disabled.",
		min: 1, max: -1,
		run: func(e *env, a []string) int {
			return repoChange(e, "disabled", func(c repoconf.Conf) ([]repoconf.Repo, error) { return c.SetEnabled(false, a...) })
		},
	}, &command{
		name: "enable-repo", alias: "er", group: "Repositories", operand: "NAME|URL...",
		summary: "Use disabled repositories again",
		long: "Enables repositories that \"disable-repo\" disabled. When one of those\n" +
			"named is not there, or another in use has its URL, none is enabled.",
		min: 1, max: -1,
		run: func(e *env, a []string) int {
			return repoChange(e, "enabled", func(c repoconf.Conf) ([]repoconf.Repo, error) { return c.SetEnabled(true, a...) })
		},
	}, &command{
		name: "repo-priority", alias: "rp", group: "Repositories", operand: "NAME|URL NN",
		summary: "Change the place of a repository in the order",
		long: "Gives a repository the priority NN, 0 to 99, lower first: its line moves\n" +
			"to a file of the configuration directory named with that number. A\n" +
			"repository that a package's file in the system directory declares keeps\n" +
			"its place, after all the others: to have it earlier, disable it and add\n" +
			"its URL under a name of your own.",
		min: 2, max: 2,
		run: func(e *env, a []string) int {
			prio, ok := parsePriority(e, a[1])
			if !ok {
				return exitUsage
			}
			return repoChange(e, "moved", func(c repoconf.Conf) ([]repoconf.Repo, error) {
				r, err := c.SetPriority(a[0], prio)
				if err != nil {
					return nil, err
				}
				return []repoconf.Repo{r}, nil
			})
		},
	})
}
