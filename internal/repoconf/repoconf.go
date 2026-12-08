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
	"sort"
	"strings"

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
}

// Conf is the pair of directories of one configuration.
type Conf struct {
	Confdir    string // /etc/xbps.d
	Sysconfdir string // /usr/share/xbps.d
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
		m, _ := filepath.Glob(filepath.Join(dir, "*.conf"))
		sort.Strings(m)
		for _, f := range m {
			if seen[filepath.Base(f)] {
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
	url, ok = xbps.ConfRepository(strings.TrimRight(s, "\r"))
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
			r := Repo{Name: name, URL: url, File: f, System: system[i], Disabled: disabled, Priority: prio}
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

// Find returns the repository with that name or URL.
func (c Conf) Find(nameOrURL string) (Repo, error) {
	repos, err := c.List()
	if err != nil {
		return Repo{}, err
	}
	for _, r := range repos {
		if r.Name == nameOrURL || r.URL == nameOrURL {
			return r, nil
		}
	}
	return Repo{}, fmt.Errorf("%w: %s", ErrNotFound, nameOrURL)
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
	for _, p := range []string{"http://", "https://", "ftp://", "/"} {
		if strings.HasPrefix(url, p) && len(url) > len(p)-1 {
			return true
		}
	}
	return false
}

func (c Conf) fileFor(name string, prio int) string {
	return filepath.Join(c.Confdir, fmt.Sprintf("%02d-repository-%s.conf", prio, name))
}

// writeFile replaces path with data, through a temporary file beside
// it, so that a reader sees the old file or the new one.
func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".slxbps-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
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
		if r.URL == url {
			return fmt.Errorf("repository %s has that URL already", r.Name)
		}
	}
	return writeFile(c.fileFor(name, prio), []byte("repository="+url+"\n"))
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
	for _, line := range lines {
		url, disabled, ok := repoLine(line)
		if ok && !done && url == r.URL && disabled == r.Disabled {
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
	return dest, writeFile(dest, []byte(strings.Join(out, "\n")))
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

// SetEnabled enables or disables a repository.
func (c Conf) SetEnabled(nameOrURL string, on bool) (Repo, error) {
	r, err := c.Find(nameOrURL)
	if err != nil {
		return r, err
	}
	if r.Disabled != on {
		return r, nil // already so
	}
	dest, err := c.rewrite(r, func(line string) (string, bool) {
		if on {
			return "repository=" + r.URL, false
		}
		return disabledPrefix + "repository=" + r.URL, false
	})
	if err != nil {
		return r, err
	}
	c.tidy(dest)
	r.Disabled = !on
	return r, nil
}

// Remove deletes a repository's line. One that a system file has
// cannot be deleted, only disabled: the file belongs to a package.
func (c Conf) Remove(nameOrURL string) (Repo, error) {
	r, err := c.Find(nameOrURL)
	if err != nil {
		return r, err
	}
	if r.System {
		return r, fmt.Errorf("%s comes from %s, which a package owns: disable it instead", r.Name, r.File)
	}
	if _, statErr := os.Stat(filepath.Join(c.Sysconfdir, filepath.Base(r.File))); statErr == nil {
		return r, fmt.Errorf("%s comes from a system file that %s changes: disable it instead", r.Name, r.File)
	}
	dest, err := c.rewrite(r, func(string) (string, bool) { return "", true })
	if err != nil {
		return r, err
	}
	c.tidy(dest)
	return r, nil
}

// SetPriority gives a repository the priority prio: its line moves to
// a file of the configuration directory whose name starts with that
// number. Files of the configuration directory are read before the
// system ones, so a repository that had its line in a system file comes
// before every repository still there, whatever the number.
func (c Conf) SetPriority(nameOrURL string, prio int) (Repo, error) {
	if prio < 0 || prio > 99 {
		return Repo{}, fmt.Errorf("invalid priority: %d (0 to 99)", prio)
	}
	r, err := c.Find(nameOrURL)
	if err != nil {
		return r, err
	}
	name := strings.SplitN(r.Name, "#", 2)[0]
	if strings.Contains(r.Name, "#") {
		name += "-" + strings.SplitN(r.Name, "#", 2)[1]
	}
	if !ValidName(name) {
		return r, fmt.Errorf("%s: cannot make a file name of that", r.Name)
	}
	dest := c.fileFor(name, prio)
	if dest == r.File {
		return r, nil
	}
	if _, err := os.Stat(dest); err == nil {
		return r, fmt.Errorf("%s exists", dest)
	}
	line := "repository=" + r.URL
	if r.Disabled {
		line = disabledPrefix + line
	}
	if err := writeFile(dest, []byte(line+"\n")); err != nil {
		return r, err
	}
	// The old line: dropped from a file of the configuration directory,
	// turned into a comment in the copy of a system file.
	old, err := c.rewrite(r, func(string) (string, bool) {
		if r.System {
			return "#slxbps-moved repository=" + r.URL, false
		}
		return "", true
	})
	if err != nil {
		os.Remove(dest)
		return r, err
	}
	if !r.System {
		c.tidy(old)
	}
	r.File, r.System, r.Priority, r.Name = dest, false, prio, name
	return r, nil
}
