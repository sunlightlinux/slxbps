// Package repoconf manages the repositories of an XBPS configuration:
// the repository= lines of the files in xbps.d.
//
// XBPS has no command for this; its configuration is edited by hand.
// The files this package writes are ordinary xbps.d files, read the
// same by the C tools and by slxbps:
//
//   - every *.conf of the configuration directory (/etc/xbps.d) is
//     read in byte order of its name, then every *.conf of the system
//     directory (/usr/share/xbps.d) whose name the first does not have;
//   - repositories come in the order of their lines, the first that
//     has a package wins.
//
// A repository is added as a file NN-repository-NAME.conf of the
// configuration directory, NN its priority. One is disabled by turning
// its line into a comment that says so; when the line is in a file of
// the system directory, a copy of that file in the configuration
// directory carries the change, which is how XBPS wants a system file
// changed.
package repoconf

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/internal/fnmatch"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// disabledPrefix starts the comment a disabled repository line becomes.
const disabledPrefix = "#slxbps-disabled "

// DefaultPriority is the NN of a repository added without one.
const DefaultPriority = 50

// Repo is one repository line.
type Repo struct {
	// Name identifies the repository on the command line: the file
	// name without the priority, "repository-" and ".conf". Lines of
	// one file after the first get "#2", "#3".
	Name string
	URL  string
	// File holds the line; System tells that it is a file of the
	// system directory, not of the configuration directory.
	File     string
	System   bool
	Disabled bool
	// Priority is the number the file name starts with, or -1.
	Priority int
	// nth is which of the repository lines of File this is, from 1:
	// two lines of a file may have one URL.
	nth int
}

// Conf is the pair of directories of one configuration.
type Conf struct {
	Confdir    string // /etc/xbps.d
	Sysconfdir string // /usr/share/xbps.d
	// Rootdir is the root directory they belong to: a file that is a
	// link out of it is not written through. "" is "/".
	Rootdir string
}

// confFiles lists the files XBPS reads, in its order.
func (c Conf) confFiles() ([]string, []bool) {
	var files []string
	var system []bool
	seen := map[string]bool{}
	for i, dir := range []string{c.Confdir, c.Sysconfdir} {
		if dir == "" {
			continue
		}
		for _, f := range fnmatch.Glob(filepath.Join(dir, "*.conf")) {
			if seen[filepath.Base(f)] {
				continue
			}
			// A directory of that name gives XBPS nothing to read.
			if st, err := os.Stat(f); err != nil || st.IsDir() {
				continue
			}
			seen[filepath.Base(f)] = true
			files = append(files, f)
			system = append(system, i == 1)
		}
	}
	return files, system
}

// repoLine reports the URL of a repository= line, and whether it is
// one that this package disabled. What a repository line is, is asked
// of XBPS's own parser, which also takes abbreviated keys ("repo=").
func repoLine(line string) (url string, disabled, ok bool) {
	s := strings.TrimLeft(line, " \t")
	if strings.HasPrefix(s, disabledPrefix) {
		disabled = true
		s = s[len(disabledPrefix):]
	}
	// A carriage return at the end is part of the value for XBPS, and
	// so it is here.
	url, ok = xbps.ConfRepository(s)
	if !ok {
		return "", false, false
	}
	return url, disabled, true
}

// nameOf derives a repository's name and priority from its file.
func nameOf(file string) (string, int) {
	base := strings.TrimSuffix(filepath.Base(file), ".conf")
	prio := -1
	i := 0
	for i < len(base) && base[i] >= '0' && base[i] <= '9' {
		i++
	}
	if i > 0 && i < len(base) && base[i] == '-' {
		fmt.Sscanf(base[:i], "%d", &prio)
		base = base[i+1:]
	}
	base = strings.TrimPrefix(base, "repository-")
	return base, prio
}

// List returns every repository line, enabled ones in the order XBPS
// uses them.
func (c Conf) List() ([]Repo, error) {
	var repos []Repo
	files, system := c.confFiles()
	for i, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		name, prio := nameOf(f)
		n := 0
		for _, line := range strings.Split(string(data), "\n") {
			url, disabled, ok := repoLine(line)
			if !ok {
				continue
			}
			n++
			r := Repo{Name: name, URL: url, File: f, System: system[i], Disabled: disabled, Priority: prio, nth: n}
			if n > 1 {
				r.Name = fmt.Sprintf("%s#%d", name, n)
			}
			repos = append(repos, r)
		}
	}
	return repos, nil
}

// ErrNotFound is returned when no repository has the name or URL.
var ErrNotFound = errors.New("no such repository")

// Find returns the repository with that name or URL. A name is looked
// for first. Several repositories may have one URL, a disabled one of
// a system file and the one added in its place: the URL then means
// the one that is enabled, and nothing when that does not single one
// out.
func (c Conf) Find(nameOrURL string) (Repo, error) {
	repos, err := c.List()
	if err != nil {
		return Repo{}, err
	}
	var byURL, enabled []Repo
	for _, r := range repos {
		if r.Name == nameOrURL {
			return r, nil
		}
		if r.URL == nameOrURL {
			byURL = append(byURL, r)
			if !r.Disabled {
				enabled = append(enabled, r)
			}
		}
	}
	switch {
	case len(byURL) == 0:
		return Repo{}, fmt.Errorf("%w: %s", ErrNotFound, nameOrURL)
	case len(byURL) == 1:
		return byURL[0], nil
	case len(enabled) == 1:
		return enabled[0], nil
	}
	var names []string
	for _, r := range byURL {
		names = append(names, r.Name)
	}
	return Repo{}, fmt.Errorf("several repositories have that URL (%s): give the name", strings.Join(names, ", "))
}

// ValidName reports whether name can be part of a file name of xbps.d
// and be told from a URL.
func ValidName(name string) bool {
	if name == "" || len(name) > 64 {
		return false
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case (c == '-' || c == '_' || c == '.' || c == '+') && i > 0:
		default:
			return false
		}
	}
	return true
}

// ValidURL reports whether url can be the value of repository=: a
// remote URL or an absolute directory, in one line without blanks at
// either end.
func ValidURL(url string) bool {
	if url == "" {
		return false
	}
	// No blank and no control character: the URL is written as a line
	// of configuration, and must be that line and no more.
	for i := 0; i < len(url); i++ {
		if url[i] <= ' ' || url[i] == 0x7f {
			return false
		}
	}
	for _, p := range []string{"http://", "https://", "ftp://"} {
		if strings.HasPrefix(url, p) {
			return len(url) > len(p)
		}
	}
	return url[0] == '/'
}

func (c Conf) fileFor(name string, prio int) string {
	return filepath.Join(c.Confdir, fmt.Sprintf("%02d-repository-%s.conf", prio, name))
}

// writeFile replaces path with data, through a temporary file beside
// it, so that a reader sees the old file or the new one. A file that
// exists keeps its mode, which may be there to hide a password in a
// URL, and its owner and group; one that is a symbolic link is replaced where it points, when
// that is in the root directory. A new file takes those of like,
// the file its lines come from, when there is one; and one that has a
// password or a token in a URL ("https://user:secret@host/",
// "https://token@host/") is readable by its owner alone.
func (c Conf) writeFile(path string, data []byte, like string) error {
	// Nor is a directory made out of the root directory, before what
	// is below finds that the file would be: the nearest one that is
	// there says where it would be made.
	for dir := filepath.Dir(path); c.underRoot(path); dir = filepath.Dir(dir) {
		real, err := filepath.EvalSymlinks(dir)
		if err != nil && dir != filepath.Dir(dir) {
			continue
		}
		if err == nil && c.underRoot(dir) && !c.inRoot(real) {
			return fmt.Errorf("%s is a link out of the root directory, to %s: not written through", dir, real)
		}
		break
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	// What is written under the root directory, as the path is
	// given, may not land out of it through a link: of the file, or
	// of a directory on the way (etc/xbps.d a link to the host's). A
	// configuration directory given elsewhere (-C) is whoever gave
	// it's to answer for.
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		dir, derr := filepath.EvalSymlinks(filepath.Dir(path))
		if derr != nil {
			return derr
		}
		real = filepath.Join(dir, filepath.Base(path))
	}
	if c.underRoot(path) && !c.inRoot(real) {
		return fmt.Errorf("%s is a link out of the root directory, to %s: not written through", path, real)
	}
	path = real
	mode := os.FileMode(0o644)
	st, err := os.Stat(path)
	isNew := err != nil
	if isNew && like != "" {
		st, err = os.Stat(like)
	}
	if err == nil {
		mode = st.Mode().Perm()
	}
	if isNew && credentialsRE.Match(data) {
		mode &= 0o600
	}
	uid, gid := -1, -1
	if err == nil {
		if sys, ok := st.Sys().(*syscall.Stat_t); ok {
			uid, gid = int(sys.Uid), int(sys.Gid)
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".slxbps-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err == nil {
		// Before the mode opens it to a group. Only root can give a
		// file away: for another user it stays that user's.
		tmp.Chown(uid, gid)
		err = tmp.Chmod(mode)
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
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	if d, err := os.Open(filepath.Dir(path)); err == nil {
		d.Sync()
		d.Close()
	}
	return nil
}

// ofSystemFile reports whether r is declared by a file a package owns:
// its line is in a system file, or in the file of the configuration
// directory that stands in for one.
func (c Conf) ofSystemFile(r Repo) bool {
	if r.System {
		return true
	}
	_, err := os.Stat(filepath.Join(c.Sysconfdir, filepath.Base(r.File)))
	return err == nil
}

// Add writes a new repository. The name and the URL must not be in use.
func (c Conf) Add(name, url string, prio int) error {
	if !ValidName(name) {
		return fmt.Errorf("invalid repository name: %q", name)
	}
	if !ValidURL(url) {
		return fmt.Errorf("invalid repository URL: %q", url)
	}
	if prio < 0 || prio > 99 {
		return fmt.Errorf("invalid priority: %d (0 to 99)", prio)
	}
	repos, err := c.List()
	if err != nil {
		return err
	}
	for _, r := range repos {
		if r.Name == name {
			return fmt.Errorf("repository %s exists: %s", name, r.URL)
		}
		// A disabled one with that URL is no obstacle: disabling a
		// repository of a system file and adding its URL under another
		// name is how it gets another place in the order.
		if r.URL == url && !r.Disabled {
			return fmt.Errorf("repository %s has that URL already", r.Name)
		}
	}
	// A file of that name that has no repository line is not in the
	// list above, and would be replaced; one in the system directory
	// would be hidden.
	dest := c.fileFor(name, prio)
	for _, f := range []string{dest, filepath.Join(c.Sysconfdir, filepath.Base(dest))} {
		if _, err := os.Lstat(f); err == nil {
			return fmt.Errorf("%s exists", f)
		}
	}
	return c.writeFile(dest, []byte("repository="+url+"\n"), "")
}

// rewrite changes the line of r in the file that holds it, or in a
// copy of that file in the configuration directory when it is a system
// file. edit gets the line and returns what takes its place; drop
// removes the line.
func (c Conf) rewrite(r Repo, edit func(line string) (repl string, drop bool)) (string, error) {
	data, err := os.ReadFile(r.File)
	if err != nil {
		return "", err
	}
	lines := strings.Split(string(data), "\n")
	done := false
	out := lines[:0:0]
	n := 0
	for _, line := range lines {
		url, disabled, ok := repoLine(line)
		if ok {
			n++
		}
		// The line that was listed, by its place among the repository
		// lines: the same URL may stand on an earlier one. And still
		// what it was: the file may have changed since.
		if ok && !done && n == r.nth && url == r.URL && disabled == r.Disabled {
			done = true
			repl, drop := edit(line)
			if drop {
				continue
			}
			line = repl
		}
		out = append(out, line)
	}
	if !done {
		return "", fmt.Errorf("%s: the line of %s is gone", r.File, r.URL)
	}
	dest := r.File
	if r.System {
		dest = filepath.Join(c.Confdir, filepath.Base(r.File))
	}
	return dest, c.writeFile(dest, []byte(strings.Join(out, "\n")), r.File)
}

// tidy removes a file of the configuration directory that says nothing
// any more: one that is empty, or the same as the system file it hides.
func (c Conf) tidy(file string) {
	if filepath.Dir(file) != filepath.Clean(c.Confdir) {
		return
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return
	}
	if sys, err := os.ReadFile(filepath.Join(c.Sysconfdir, filepath.Base(file))); err == nil {
		if string(sys) == string(data) {
			os.Remove(file)
		}
		return
	}
	if strings.TrimSpace(string(data)) == "" {
		os.Remove(file)
	}
}

// SetEnabled enables or disables repositories, and returns those that
// are as asked, with an error when not all are. None is changed when
// one of the names is no repository or cannot be enabled.
func (c Conf) SetEnabled(on bool, namesOrURLs ...string) ([]Repo, error) {
	repos, err := c.findAll(namesOrURLs)
	if err != nil {
		return nil, err
	}
	if on {
		// As when adding: one URL is used through one repository.
		all, err := c.List()
		if err != nil {
			return nil, err
		}
		used := map[string]string{}
		for _, o := range all {
			if !o.Disabled {
				used[o.URL] = o.Name
			}
		}
		for _, r := range repos {
			if !r.Disabled {
				continue
			}
			if name, ok := used[r.URL]; ok {
				return nil, fmt.Errorf("repository %s has that URL already", name)
			}
			used[r.URL] = r.Name
		}
	}
	for i, r := range repos {
		if r.Disabled != on {
			continue // already so
		}
		if r, err = c.now(r, 0); err != nil {
			return repos[:i], err
		}
		// The line keeps its spelling, so that enabling gives back the
		// file as it was.
		dest, err := c.rewrite(r, func(line string) (string, bool) {
			line = strings.TrimLeft(line, " \t")
			if on {
				return strings.TrimPrefix(line, disabledPrefix), false
			}
			return disabledPrefix + line, false
		})
		if err != nil {
			return repos[:i], err
		}
		c.tidy(dest)
		repos[i].Disabled = !on
	}
	return repos, nil
}

// Remove deletes the lines of repositories, and returns those that are
// gone, with an error when not all are. One that a system file has
// cannot be deleted, only disabled: the file belongs to a package. None
// is deleted when one of the names is such a one, or no repository.
func (c Conf) Remove(namesOrURLs ...string) ([]Repo, error) {
	repos, err := c.findAll(namesOrURLs)
	if err != nil {
		return nil, err
	}
	for _, r := range repos {
		if c.ofSystemFile(r) {
			return nil, fmt.Errorf("%s comes from %s, a file that a package owns: disable it instead",
				r.Name, filepath.Join(c.Sysconfdir, filepath.Base(r.File)))
		}
	}
	for i, r := range repos {
		// The lines after one that is gone have moved up.
		up := 0
		for _, gone := range repos[:i] {
			if gone.File == r.File && gone.nth < r.nth {
				up++
			}
		}
		if r, err = c.now(r, up); err != nil {
			return repos[:i], err
		}
		dest, err := c.rewrite(r, func(string) (string, bool) { return "", true })
		if err != nil {
			return repos[:i], err
		}
		c.tidy(dest)
	}
	return repos, nil
}

// findAll is Find for each of the names, a repository named twice once.
func (c Conf) findAll(namesOrURLs []string) ([]Repo, error) {
	var repos []Repo
	for _, n := range namesOrURLs {
		r, err := c.Find(n)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(repos, r) {
			repos = append(repos, r)
		}
	}
	return repos, nil
}

// now is where the line of r is after others were changed: up lines
// before it in its file are gone, and the file read may be the copy in
// the configuration directory that a change made, or the system's
// again. Its name may be another by then, and is not asked.
func (c Conf) now(r Repo, up int) (Repo, error) {
	all, err := c.List()
	if err != nil {
		return r, err
	}
	for _, o := range all {
		if filepath.Base(o.File) == filepath.Base(r.File) && o.nth == r.nth-up && o.URL == r.URL {
			return o, nil
		}
	}
	return r, fmt.Errorf("%s: the line of %s is gone", r.File, r.URL)
}

// SetPriority gives a repository the priority prio: its line moves to
// a file of the configuration directory whose name starts with that
// number. A repository that a system file declares stays where it is:
// taking its line out of a copy of that file would leave the copy
// standing in for the package's file for good.
func (c Conf) SetPriority(nameOrURL string, prio int) (Repo, error) {
	if prio < 0 || prio > 99 {
		return Repo{}, fmt.Errorf("invalid priority: %d (0 to 99)", prio)
	}
	r, err := c.Find(nameOrURL)
	if err != nil {
		return r, err
	}
	if c.ofSystemFile(r) {
		return r, fmt.Errorf("%s comes from %s, a file that a package owns, and keeps its place: "+
			"disable it and add the URL under a name of your own",
			r.Name, filepath.Join(c.Sysconfdir, filepath.Base(r.File)))
	}
	name := strings.Replace(r.Name, "#", "-", 1)
	if !ValidName(name) {
		return r, fmt.Errorf("%s: cannot make a file name of that", r.Name)
	}
	dest := c.fileFor(name, prio)
	if dest == r.File {
		return r, nil
	}
	repos, err := c.List()
	if err != nil {
		return r, err
	}
	for _, o := range repos {
		if o.Name == name && o.URL != r.URL {
			return r, fmt.Errorf("repository %s exists: %s", name, o.URL)
		}
	}
	for _, f := range []string{dest, filepath.Join(c.Sysconfdir, filepath.Base(dest))} {
		if _, err := os.Lstat(f); err == nil {
			return r, fmt.Errorf("%s exists", f)
		}
	}
	line := "repository=" + r.URL
	if r.Disabled {
		line = disabledPrefix + line
	}
	if err := c.writeFile(dest, []byte(line+"\n"), r.File); err != nil {
		return r, err
	}
	old, err := c.rewrite(r, func(string) (string, bool) { return "", true })
	if err != nil {
		os.Remove(dest)
		return r, err
	}
	c.tidy(old)
	r.File, r.Priority, r.Name = dest, prio, name
	return r, nil
}

// credentialsRE finds a URL with a user in it, with a password or
// without one: a token is given as the user alone too.
var credentialsRE = regexp.MustCompile(`://[^/\s]+@`)

// inRoot says whether path, links resolved, is in the root directory
// of the configuration.
// underRoot says whether path, as it is written, is under the root
// directory.
func (c Conf) underRoot(path string) bool {
	if c.Rootdir == "" || c.Rootdir == "/" {
		return true
	}
	root := filepath.Clean(c.Rootdir)
	path = filepath.Clean(path)
	return path == root || strings.HasPrefix(path, root+"/")
}

func (c Conf) inRoot(path string) bool {
	if c.Rootdir == "" || c.Rootdir == "/" {
		return true
	}
	root, err := filepath.EvalSymlinks(c.Rootdir)
	if err != nil {
		return false
	}
	return path == root || strings.HasPrefix(path, root+"/")
}
