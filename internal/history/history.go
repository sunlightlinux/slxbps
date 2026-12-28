// Package history keeps a record of what was done to the packages of a
// root directory, and works out how to go back to an earlier state.
//
// XBPS keeps no such record. The idea is eopkg's "history" with its
// "takeback"; the form is another. Every entry holds the whole set of
// installed packages as it was after the operation, not the operation's
// changes. That costs some tens of kilobytes an entry, and buys three
// things: an entry can be understood without the ones before it; a
// change made behind the record's back, by xbps-install run directly or
// by the C tools, shows as a difference between the last entry and the
// package database and is recorded as "external", so that the record
// has no holes; and going back is a comparison of two sets.
//
// The record lives beside the package database, not in it:
// <rootdir>/var/db/slxbps/history, a property list per entry. The tools
// of XBPS neither read nor write there.
package history

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sunlightlinux/slxbps/internal/statefile"
	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// Path of the record under the root directory.
const Path = "var/db/slxbps/history"

// Pkg is what is recorded of an installed package.
type Pkg struct {
	Pkgver string
	// State is the package's state in the database: "installed",
	// "unpacked", "half-removed".
	State    string
	Auto     bool // installed as a dependency
	Hold     bool
	Repolock bool
	// Build tells one build of a version from another: the hash the
	// package database keeps of the package's list of files, which
	// has the hash of every file. Empty when it is not known: for a
	// package without files, and in entries written before it was
	// recorded.
	Build string
}

// SameBuild reports whether p and q, of one version, are one build as
// far as is known: an unknown build is not told from any.
func (p Pkg) SameBuild(q Pkg) bool {
	return p.Build == "" || q.Build == "" || p.Build == q.Build
}

// same reports whether nothing recorded of p differs from q.
func (p Pkg) same(q Pkg) bool {
	if !p.SameBuild(q) {
		return false
	}
	p.Build, q.Build = "", ""
	return p == q
}

// State is the set of packages of a root directory, by name.
type State map[string]Pkg

// Names returns the package names in byte order.
func (s State) Names() []string {
	names := make([]string, 0, len(s))
	for n := range s {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// Equal reports whether two states have the same packages with the
// same versions, builds as far as they are known, states and marks.
func (s State) Equal(o State) bool {
	if len(s) != len(o) {
		return false
	}
	for n, p := range s {
		if q, ok := o[n]; !ok || !p.same(q) {
			return false
		}
	}
	return true
}

// FromPkgdb reads the state out of a package database dictionary.
func FromPkgdb(db *plist.Dict) State {
	st := State{}
	if db == nil {
		return st
	}
	for _, name := range db.Keys() {
		if strings.HasPrefix(name, "_XBPS_") {
			continue
		}
		d := db.GetDict(name)
		if d == nil {
			continue
		}
		p := Pkg{Pkgver: d.Str("pkgver"), State: d.Str("state")}
		p.Auto, _ = d.GetBool("automatic-install")
		p.Hold, _ = d.GetBool("hold")
		p.Repolock, _ = d.GetBool("repolock")
		p.Build = d.Str("metafile-sha256")
		// What Load asks of an entry is asked here, so that nothing is
		// written that cannot be read back: a package is under its name.
		if n, ok := xbps.PkgName(p.Pkgver); !ok || n != name {
			continue
		}
		st[name] = p
	}
	return st
}

// Entry is one record.
type Entry struct {
	ID   int
	Date time.Time
	// Type says what made the change: the name of a command
	// ("install", "upgrade", "takeback"), "snapshot" for a state
	// recorded on request or as the first entry, "external" for a
	// change found, made by something that keeps no record.
	Type    string
	Command []string
	Status  int
	State   State
	// Repos are, of an entry of the type UpdateRepo, the repositories
	// whose index changed. The packages did not: the entry has them
	// as the one before it, for a release that knows nothing of Repos
	// reads it as an operation that changed none.
	Repos []RepoUpdate
}

// UpdateRepo is the Type of an entry for indexes that were fetched. It
// has no state of its own to go back to.
const UpdateRepo = "update-repo"

// RepoUpdate is what fetching the index of a repository changed.
type RepoUpdate struct {
	URL string
	// Before and After are the SHA-256 of the index; Before is empty
	// when there was none.
	Before, After string
	// Packages is how many the index has, -1 when it cannot be read.
	Packages int
	// Compared says that both indexes were read. New are the packages
	// that came, Updated those at another version, Gone those it has
	// no more.
	Compared           bool
	New, Updated, Gone int
}

func (u RepoUpdate) dict() *plist.Dict {
	d := plist.NewDict()
	d.SetString("url", u.URL)
	if u.Before != "" {
		d.SetString("before", u.Before)
	}
	d.SetString("after", u.After)
	if u.Packages >= 0 {
		d.Set("packages", plist.Int(int64(u.Packages)))
	}
	if u.Compared {
		d.Set("new", plist.Int(int64(u.New)))
		d.Set("updated", plist.Int(int64(u.Updated)))
		d.Set("gone", plist.Int(int64(u.Gone)))
	}
	return d
}

func repoUpdateFromDict(d *plist.Dict) RepoUpdate {
	u := RepoUpdate{URL: d.Str("url"), Before: d.Str("before"), After: d.Str("after"), Packages: -1}
	count := func(key string, n *int) bool {
		v, ok := d.GetNumber(key)
		if ok {
			*n = int(v.Int64())
		}
		return ok
	}
	count("packages", &u.Packages)
	n, up, g := count("new", &u.New), count("updated", &u.Updated), count("gone", &u.Gone)
	u.Compared = n && up && g
	return u
}

// The keys are written in the order of their names, and "type" has to
// stay the last of them: isUpdate looks for it at the end of the file.
func (e *Entry) dict() *plist.Dict {
	d := plist.NewDict()
	d.Set("format", plist.Int(Format))
	d.Set("id", plist.Int(int64(e.ID)))
	d.SetString("date", e.Date.UTC().Format(time.RFC3339))
	d.SetString("type", e.Type)
	cmd := plist.NewArray()
	for _, a := range e.Command {
		cmd.AddString(a)
	}
	d.Set("command", cmd)
	d.Set("status", plist.Int(int64(e.Status)))
	pkgs := plist.NewDict()
	for name, p := range e.State {
		pd := plist.NewDict()
		pd.SetString("pkgver", p.Pkgver)
		pd.SetString("state", p.State)
		if p.Auto {
			pd.SetBool("automatic-install", true)
		}
		if p.Hold {
			pd.SetBool("hold", true)
		}
		if p.Repolock {
			pd.SetBool("repolock", true)
		}
		if p.Build != "" {
			pd.SetString("metafile-sha256", p.Build)
		}
		pkgs.Set(name, pd)
	}
	d.Set("packages", pkgs)
	if len(e.Repos) > 0 {
		repos := plist.NewArray()
		for _, u := range e.Repos {
			repos.Add(u.dict())
		}
		d.Set("repositories", repos)
	}
	return d
}

func entryFromDict(d *plist.Dict) (*Entry, error) {
	e := &Entry{Type: d.Str("type"), State: State{}}
	if f, ok := d.GetNumber("format"); !ok || f.Int64() < 1 || f.Int64() > Format {
		return nil, errors.New("not in a format this version reads")
	}
	id, ok := d.GetNumber("id")
	if !ok {
		return nil, errors.New("no id")
	}
	e.ID = int(id.Int64())
	t, err := time.Parse(time.RFC3339, d.Str("date"))
	if err != nil {
		return nil, err
	}
	e.Date = t
	if a := d.GetArray("command"); a != nil && a.Len() > 0 {
		e.Command = a.Strings()
	}
	if n, ok := d.GetNumber("status"); ok {
		e.Status = int(n.Int64())
	}
	pkgs := d.GetDict("packages")
	if pkgs == nil {
		return nil, errors.New("no packages")
	}
	for _, name := range pkgs.Keys() {
		pd := pkgs.GetDict(name)
		if pd == nil {
			return nil, fmt.Errorf("package %s: not a dictionary", name)
		}
		p := Pkg{Pkgver: pd.Str("pkgver"), State: pd.Str("state")}
		p.Auto, _ = pd.GetBool("automatic-install")
		p.Hold, _ = pd.GetBool("hold")
		p.Repolock, _ = pd.GetBool("repolock")
		p.Build = pd.Str("metafile-sha256")
		// The name is used in commands and file names later: it has
		// to be the name of its pkgver.
		if n, ok := xbps.PkgName(p.Pkgver); !ok || n != name {
			return nil, fmt.Errorf("package %s: bad pkgver %q", name, p.Pkgver)
		}
		e.State[name] = p
	}
	if repos := d.GetArray("repositories"); repos != nil {
		for i, o := range repos.Items() {
			rd, ok := o.(*plist.Dict)
			if !ok {
				return nil, fmt.Errorf("repository %d: not a dictionary", i+1)
			}
			e.Repos = append(e.Repos, repoUpdateFromDict(rd))
		}
	}
	return e, nil
}

// Store is the record of one root directory.
type Store struct {
	Dir string
}

// Open returns the record of rootdir. Nothing is created until an
// entry is added.
func Open(rootdir string) *Store {
	return &Store{Dir: filepath.Join(rootdir, Path)}
}

// maxID is the highest number an entry can have: its file's name has
// eight digits.
const maxID = 99999999

func (s *Store) file(id int) string {
	return filepath.Join(s.Dir, fmt.Sprintf("%08d.plist", id))
}

// IDs lists the entries, oldest first.
func (s *Store) IDs() ([]int, error) {
	ents, err := os.ReadDir(s.Dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ids []int
	for _, de := range ents {
		name := de.Name()
		if len(name) != len("00000000.plist") || !strings.HasSuffix(name, ".plist") {
			continue
		}
		// Digits and nothing else: Atoi takes a sign, and "+0000007"
		// is not the name of entry 7.
		if strings.Trim(name[:8], "0123456789") != "" {
			continue
		}
		id, err := strconv.Atoi(name[:8])
		if err != nil || id < 1 {
			continue
		}
		ids = append(ids, id)
	}
	sort.Ints(ids)
	return ids, nil
}

// updateEnd is how the file of an entry of the type UpdateRepo ends:
// "type" is the last key of an entry.
const updateEnd = "\t<key>type</key>\n\t<string>" + UpdateRepo + "</string>\n</dict>\n</plist>\n"

// isUpdate says whether an entry is of the type UpdateRepo, from the
// end of its file: an entry has every package installed, and a record
// is long. One that ends otherwise is taken for an operation.
func (s *Store) isUpdate(id int) bool {
	f, err := statefile.Open(s.file(id))
	if err != nil {
		return false
	}
	defer f.Close()
	fi, err := f.Stat()
	if err != nil || fi.Size() < int64(len(updateEnd)) {
		return false
	}
	end := make([]byte, len(updateEnd))
	_, err = f.ReadAt(end, fi.Size()-int64(len(end)))
	return err == nil && string(end) == updateEnd
}

// Count returns how many operations there are, and how many updates of
// repositories.
func (s *Store) Count() (operations, updates int, err error) {
	ids, err := s.IDs()
	for _, id := range ids {
		if s.isUpdate(id) {
			updates++
		}
	}
	return len(ids) - updates, updates, err
}

// Old returns the entries before the newest keep operations, the
// oldest first. The updates of repositories are not counted: fetched
// every night, they would take the place of the states there are to go
// back to.
func (s *Store) Old(keep int) ([]int, error) {
	if keep < 1 {
		return nil, errors.New("at least one entry is kept")
	}
	ids, err := s.IDs()
	if err != nil || len(ids) <= keep {
		return nil, err
	}
	for i := len(ids) - 1; i >= 0; i-- {
		if s.isUpdate(ids[i]) {
			continue
		}
		if keep--; keep == 0 {
			return ids[:i], nil
		}
	}
	return nil, nil
}

// Prune removes the oldest entries so that keep operations are left,
// with the updates of repositories since the first of them, and returns
// the numbers of those removed. The numbers of the others stay, and a
// new entry still gets the one after the highest.
func (s *Store) Prune(keep int) ([]int, error) {
	gone, err := s.Old(keep)
	if err != nil {
		return nil, err
	}
	return s.remove(gone)
}

// PruneUpdates removes the oldest updates of repositories so that keep
// of them are left. What the operations around them changed is as well
// known without them: an update has the packages of the entry before.
func (s *Store) PruneUpdates(keep int) error {
	ids, err := s.IDs()
	if err != nil {
		return err
	}
	ids = slices.DeleteFunc(ids, func(id int) bool { return !s.isUpdate(id) })
	if len(ids) <= keep {
		return nil
	}
	_, err = s.remove(ids[:len(ids)-keep])
	return err
}

// remove removes entries, and returns those that are gone.
func (s *Store) remove(ids []int) ([]int, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	for i, id := range ids {
		if err := os.Remove(s.file(id)); err != nil {
			return ids[:i], err
		}
	}
	syncDir(s.Dir)
	return ids, nil
}

// maxEntry is the most that is read of an entry: ten thousand packages
// are two megabytes.
const maxEntry = 64 << 20

// Load reads one entry.
func (s *Store) Load(id int) (*Entry, error) {
	data, err := statefile.Read(s.file(id), maxEntry)
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("no operation %d in the history", id)
	}
	if err != nil {
		return nil, err
	}
	d, err := plist.InternalizeDict(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", s.file(id), err)
	}
	e, err := entryFromDict(d)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", s.file(id), err)
	}
	if e.ID != id {
		return nil, fmt.Errorf("%s: holds operation %d", s.file(id), e.ID)
	}
	return e, nil
}

// Last returns the newest entry, or nil when there is none.
func (s *Store) Last() (*Entry, error) {
	ids, err := s.IDs()
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	return s.Load(ids[len(ids)-1])
}

// Add writes e as the newest entry and sets its ID. The file is
// created with O_EXCL, so two writers cannot take one number, and is
// complete before it has its name.
func (s *Store) Add(e *Entry) error {
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return err
	}
	s.clearLeft()
	for try := 0; try < 100; try++ {
		ids, err := s.IDs()
		if err != nil {
			return err
		}
		e.ID = 1
		if len(ids) > 0 {
			e.ID = ids[len(ids)-1] + 1
		}
		// The name of a file has eight digits: an entry under a longer
		// one would be written and never listed.
		if e.ID > maxID {
			return fmt.Errorf("no number is left for a new entry: %s has the last one", s.file(maxID))
		}
		tmp, err := s.write(e)
		if err != nil {
			return err
		}
		// link(2) fails if the name is taken, where rename(2) would
		// replace another writer's entry.
		err = os.Link(tmp, s.file(e.ID))
		os.Remove(tmp)
		if err == nil {
			// The name is in the directory, which is not on the disk
			// until it is synced: without this a power loss takes an
			// entry the caller was told is written.
			syncDir(s.Dir)
			return nil
		}
		if !errors.Is(err, os.ErrExist) {
			return err
		}
	}
	return errors.New("cannot take a number for the entry")
}

// Replace writes e, which Add has written, again: what it says has
// changed. The entry is there all the time, as it was or as it is.
func (s *Store) Replace(e *Entry) error {
	tmp, err := s.write(e)
	if err != nil {
		return err
	}
	if err := os.Rename(tmp, s.file(e.ID)); err != nil {
		os.Remove(tmp)
		return err
	}
	syncDir(s.Dir)
	return nil
}

// write leaves e on the disk, whole, under a temporary name.
func (s *Store) write(e *Entry) (name string, err error) {
	tmp, err := os.CreateTemp(s.Dir, ".new-*")
	if err != nil {
		return "", err
	}
	_, err = tmp.Write(plist.Externalize(e.dict()))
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
		os.Remove(tmp.Name())
		return "", err
	}
	return tmp.Name(), nil
}

// syncDir has the directory's entries written to the disk. That it
// cannot be done, on a file system that syncs no directory, fails
// nothing, as in Prune. The tests replace it.
var syncDir = statefile.SyncDir

// leftAfter is the age from which a file under a temporary name is
// one that a writer left behind: writing an entry takes no hour.
const leftAfter = time.Hour

// clearLeft removes the files that an Add which was killed between
// making its file and naming it left under their temporary names. One
// that is not old may be another writer's, at work now.
func (s *Store) clearLeft() {
	ents, err := os.ReadDir(s.Dir)
	if err != nil {
		return
	}
	for _, de := range ents {
		if !strings.HasPrefix(de.Name(), ".new-") {
			continue
		}
		if fi, err := de.Info(); err == nil && fi.Mode().IsRegular() && time.Since(fi.ModTime()) > leftAfter {
			os.Remove(filepath.Join(s.Dir, de.Name()))
		}
	}
}

// Change is what happened to one package between two states.
type Change struct {
	Name     string
	Old, New string // pkgver; empty when absent
}

// Changes is the difference between two states.
type Changes struct {
	Installed  []Change
	Removed    []Change
	Upgraded   []Change
	Downgraded []Change
	// Rebuilt are packages whose version stayed and whose build is
	// another: the version was built again and installed over itself.
	Rebuilt []Change
	// Configured are packages whose version and build stayed, and
	// that were unpacked and are installed: what was left of their
	// installation was done, their INSTALL script run.
	Configured []Change
	// Marked are packages whose version and build stayed and whose
	// marks (automatic, hold, repolock) changed, one of Configured too,
	// or whose state did otherwise.
	Marked []Change
}

// Empty reports whether nothing changed.
func (c *Changes) Empty() bool {
	return len(c.Installed)+len(c.Removed)+len(c.Upgraded)+len(c.Downgraded)+len(c.Rebuilt)+len(c.Configured)+len(c.Marked) == 0
}

// Diff compares two states.
func Diff(old, new State) *Changes {
	c := &Changes{}
	// Few of the packages differ, and only their names are sorted.
	var changed, removed []string
	for name, n := range new {
		if o, had := old[name]; !had || !o.same(n) {
			changed = append(changed, name)
		}
	}
	for name := range old {
		if _, ok := new[name]; !ok {
			removed = append(removed, name)
		}
	}
	sort.Strings(changed)
	sort.Strings(removed)
	for _, name := range changed {
		n := new[name]
		o, had := old[name]
		switch {
		// One that was half removed has its files again.
		case !had, o.State == "half-removed" && n.State != o.State && o.Pkgver == n.Pkgver:
			c.Installed = append(c.Installed, Change{Name: name, New: n.Pkgver})
		case o.Pkgver != n.Pkgver:
			ch := Change{Name: name, Old: o.Pkgver, New: n.Pkgver}
			ov, _ := xbps.PkgVersion(o.Pkgver)
			nv, _ := xbps.PkgVersion(n.Pkgver)
			if xbps.Cmpver(nv, ov) < 0 {
				c.Downgraded = append(c.Downgraded, ch)
			} else {
				c.Upgraded = append(c.Upgraded, ch)
			}
		case !o.SameBuild(n):
			c.Rebuilt = append(c.Rebuilt, Change{Name: name, Old: o.Pkgver, New: n.Pkgver})
		default:
			ch := Change{Name: name, Old: o.Pkgver, New: n.Pkgver}
			if o.State == "unpacked" && n.State == "installed" {
				c.Configured = append(c.Configured, ch)
				if o.State = n.State; o.same(n) {
					break
				}
			}
			c.Marked = append(c.Marked, ch)
		}
	}
	for _, name := range removed {
		c.Removed = append(c.Removed, Change{Name: name, Old: old[name].Pkgver})
	}
	return c
}

// Plan is what has to be done to get from one state to another.
type Plan struct {
	// Install are the pkgvers to install, as they are in the target:
	// packages that are missing, at another version, or of another
	// build of the version.
	Install []string
	// Builds has, for a pkgver of Install, the build the target has
	// of it, where that is known.
	Builds map[string]string
	// Remove are the names of packages the target does not have.
	Remove []string
	// Configure are the names of packages at the version of the target
	// that are unpacked only, and were configured in the target: an
	// operation was interrupted since.
	Configure []string
	// Modes are xbps-pkgdb -m modes to set afterwards, with the
	// package names for each.
	Modes map[string][]string
}

// Format is the version of the entries' layout, written in each. A
// later one may add to an entry; a release reads every format up to
// its own.
const Format = 1

// Empty reports whether there is nothing to do.
func (p *Plan) Empty() bool {
	return len(p.Install)+len(p.Remove)+len(p.Configure)+len(p.Modes) == 0
}

// MakePlan compares cur with target. A package that the target has
// unpacked and not configured is brought to its version all the same,
// and one it has half removed counts as not there: a half-done state
// is not something to go back to. The modes
// are those that differ now; installing changes some, so the caller
// makes a second plan after it has installed and removed.
func MakePlan(cur, target State) *Plan {
	p := &Plan{Modes: map[string][]string{}, Builds: map[string]string{}}
	want := State{}
	for name, t := range target {
		if t.State != "half-removed" {
			want[name] = t
		}
	}
	target = want
	for _, name := range target.Names() {
		t := target[name]
		c, have := cur[name]
		switch {
		case !have || c.Pkgver != t.Pkgver || !c.SameBuild(t) || c.State == "half-removed":
			p.Install = append(p.Install, t.Pkgver)
			if t.Build != "" {
				p.Builds[t.Pkgver] = t.Build
			}
		case c.State == "unpacked" && t.State == "installed":
			p.Configure = append(p.Configure, name)
		}
		mode := func(now, want bool, on, off string) {
			if now == want {
				return
			}
			m := off
			if want {
				m = on
			}
			p.Modes[m] = append(p.Modes[m], name)
		}
		mode(c.Auto, t.Auto, "auto", "manual")
		mode(c.Hold, t.Hold, "hold", "unhold")
		mode(c.Repolock, t.Repolock, "repolock", "repounlock")
	}
	for _, name := range cur.Names() {
		if _, ok := target[name]; !ok {
			p.Remove = append(p.Remove, name)
		}
	}
	return p
}

// A Kept package is one an operation changed and that was changed
// again since: Revert leaves it as it is now.
type Kept struct {
	Name string
	Then string // pkgver after the operation; empty when it removed it
	Now  string // pkgver now; empty when it is not installed
	// Marked: it was installed by the operation, is as it left it,
	// and its marks were changed since: someone chose to keep it.
	Marked bool
	// NeededBy: it was installed by the operation, and this package,
	// which stays, depends on it.
	NeededBy string
}

// Revert is cur with what the step from before to after did taken
// back, as dnf's "history undo": of each package the operation
// changed, what it changed and nothing since has. A package installed
// by it is removed, one removed is installed again, one it took to
// another version or build goes back to the one before, and a mark it
// set or took off is put back. A package whose version, build or
// presence is not what the operation left is not touched, and is in
// kept; so is one it installed whose marks were changed since, and one
// it installed that a package that stays needs (needs gives the names of
// the packages that need one in the state target, where they are at the
// versions they are to have). What the operation did not change is as
// cur has it.
func Revert(before, after, cur State, needs func(name string, target State) []string) (target State, kept []Kept) {
	target = State{}
	for name, p := range cur {
		target[name] = p
	}
	names := map[string]bool{}
	for n := range before {
		names[n] = true
	}
	for n := range after {
		names[n] = true
	}
	sorted := make([]string, 0, len(names))
	for n := range names {
		sorted = append(sorted, n)
	}
	sort.Strings(sorted)
	for _, name := range sorted {
		b, hadB := before[name]
		a, hadA := after[name]
		c, hadC := cur[name]
		versionChanged := hadA != hadB || (hadA && (a.Pkgver != b.Pkgver || !a.SameBuild(b)))
		if hadB && hadC && b.State == "installed" && c.Pkgver == b.Pkgver && c.SameBuild(b) &&
			(c.State == "unpacked" && (versionChanged || a.State == c.State) || c.State == "half-removed" && a.State == c.State) {
			// What put it back, or was removing it, did not get to its
			// end. Whoever chose to keep it as it is has it whole.
			c.State = b.State
			if !hadA {
				c = b
			}
			target[name] = c
			versionChanged = false
		}
		if versionChanged {
			// Only from where the operation left it.
			if hadC != hadA || (hadA && (c.Pkgver != a.Pkgver || !c.SameBuild(a))) {
				kept = append(kept, Kept{Name: name, Then: a.Pkgver, Now: c.Pkgver})
				continue
			}
			switch {
			case !hadB && (c.Auto != a.Auto || c.Hold != a.Hold || c.Repolock != a.Repolock):
				kept = append(kept, Kept{Name: name, Then: a.Pkgver, Now: c.Pkgver, Marked: true})
				continue
			case !hadB:
				delete(target, name)
				continue
			case !hadC:
				// Back as it was, marks and all.
				target[name] = b
				continue
			}
			t := c
			t.Pkgver, t.Build = b.Pkgver, b.Build
			target[name] = t
		}
		if !hadA || !hadB || !hadC {
			continue
		}
		// The marks the operation changed. One changed again since is
		// back where it was before already: a mark is on or off.
		t := target[name]
		if a.Auto != b.Auto {
			t.Auto = b.Auto
		}
		if a.Hold != b.Hold {
			t.Hold = b.Hold
		}
		if a.Repolock != b.Repolock {
			t.Repolock = b.Repolock
		}
		target[name] = t
	}
	// A package it installed stays while one that stays needs it; one
	// kept may keep another, so until nothing more is.
	for again := true; again; {
		again = false
		for _, name := range sorted {
			_, stays := target[name]
			_, installed := cur[name]
			if stays || !installed {
				continue
			}
			for _, r := range needs(name, target) {
				if _, stays := target[r]; stays {
					target[name] = cur[name]
					kept = append(kept, Kept{Name: name, Then: after[name].Pkgver, Now: cur[name].Pkgver, NeededBy: r})
					again = true
					break
				}
			}
		}
	}
	sort.SliceStable(kept, func(i, j int) bool { return kept[i].Name < kept[j].Name })
	return target, kept
}
