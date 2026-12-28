package history

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

func state(pkgs ...string) State {
	st := State{}
	for _, p := range pkgs {
		auto := strings.HasSuffix(p, "+auto")
		hold := strings.HasSuffix(p, "+hold")
		p = strings.TrimSuffix(strings.TrimSuffix(p, "+auto"), "+hold")
		name := p[:strings.LastIndexByte(p, '-')]
		st[name] = Pkg{Pkgver: p, State: "installed", Auto: auto, Hold: hold}
	}
	return st
}

func TestFromPkgdb(t *testing.T) {
	db, err := plist.InternalizeDict([]byte(`<plist version="1.0"><dict>
<key>_XBPS_ALTERNATIVES_</key><dict><key>sh</key><array><string>dash</string></array></dict>
<key>dash</key><dict><key>pkgver</key><string>dash-0.5_1</string><key>state</key><string>installed</string>
  <key>automatic-install</key><true/><key>repolock</key><true/></dict>
<key>vim</key><dict><key>pkgver</key><string>vim-9.1_2</string><key>state</key><string>unpacked</string>
  <key>hold</key><true/></dict>
<key>broken</key><dict><key>state</key><string>installed</string></dict>
</dict></plist>`))
	if err != nil {
		t.Fatal(err)
	}
	want := State{
		"dash": {Pkgver: "dash-0.5_1", State: "installed", Auto: true, Repolock: true},
		"vim":  {Pkgver: "vim-9.1_2", State: "unpacked", Hold: true},
	}
	if got := FromPkgdb(db); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	// What it returns can be written and read back: a package that
	// is not under its own name is left out, as Load would refuse it.
	db.Set("other", db.GetDict("dash"))
	if got := FromPkgdb(db); !reflect.DeepEqual(got, want) {
		t.Fatalf("with a package under another name: %+v", got)
	}
	st := Open(t.TempDir())
	e := &Entry{Date: time.Now(), Type: "snapshot", State: FromPkgdb(db)}
	if err := st.Add(e); err != nil {
		t.Fatal(err)
	}
	if back, err := st.Load(e.ID); err != nil || !back.State.Equal(want) {
		t.Fatalf("read back: %v %+v", err, back)
	}
	if got := FromPkgdb(nil); len(got) != 0 {
		t.Fatalf("no database: %+v", got)
	}
}

func TestStoreRoundTrip(t *testing.T) {
	st := Open(t.TempDir())
	if ids, err := st.IDs(); err != nil || len(ids) != 0 {
		t.Fatalf("empty store: %v %v", ids, err)
	}
	if last, err := st.Last(); last != nil || err != nil {
		t.Fatalf("Last of an empty store: %v %v", last, err)
	}
	when := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)
	a := &Entry{Date: when, Type: "install", Command: []string{"slxbps", "install", "a b"}, State: state("foo-1.0_1", "lib-2_1+auto")}
	b := &Entry{Date: when.Add(time.Hour), Type: "remove", Status: 16, State: state("lib-2_1+hold")}
	for _, e := range []*Entry{a, b} {
		if err := st.Add(e); err != nil {
			t.Fatal(err)
		}
	}
	if a.ID != 1 || b.ID != 2 {
		t.Fatalf("ids %d %d", a.ID, b.ID)
	}
	for _, want := range []*Entry{a, b} {
		got, err := st.Load(want.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !got.Date.Equal(want.Date) {
			t.Fatalf("date %v, want %v", got.Date, want.Date)
		}
		got.Date = want.Date
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("entry %d:\n got %+v\nwant %+v", want.ID, got, want)
		}
	}
	if last, _ := st.Last(); last == nil || last.ID != 2 {
		t.Fatalf("Last: %+v", last)
	}
	// Nothing but the entries is in the directory, and they are readable.
	ents, _ := os.ReadDir(st.Dir)
	if len(ents) != 2 {
		t.Fatalf("files: %v", ents)
	}
	if fi, _ := os.Stat(filepath.Join(st.Dir, "00000001.plist")); fi.Mode().Perm() != 0o644 {
		t.Fatalf("mode %v", fi.Mode())
	}
	// An entry is never replaced: the number after the highest is taken.
	os.Remove(filepath.Join(st.Dir, "00000001.plist"))
	c := &Entry{Date: when, Type: "snapshot", State: State{}}
	if err := st.Add(c); err != nil || c.ID != 3 {
		t.Fatalf("after a gap: id %d, %v", c.ID, err)
	}
}

// A damaged or foreign file in the record is refused, not half-read:
// what a state says is turned into commands.
func TestLoadRefuses(t *testing.T) {
	st := Open(t.TempDir())
	os.MkdirAll(st.Dir, 0o755)
	write := func(id int, body string) {
		os.WriteFile(st.file(id), []byte(`<plist version="1.0"><dict>`+body+`</dict></plist>`), 0o644)
	}
	head := `<key>format</key><integer>1</integer><key>date</key><string>2026-12-08T10:00:00Z</string><key>type</key><string>install</string>`
	pkgs := func(name, pkgver string) string {
		return `<key>packages</key><dict><key>` + name + `</key><dict><key>pkgver</key><string>` + pkgver + `</string></dict></dict>`
	}
	write(1, `<key>id</key><integer>1</integer>`+head+pkgs("foo", "foo-1.0_1"))
	if _, err := st.Load(1); err != nil {
		t.Fatalf("a good entry: %v", err)
	}
	for id, body := range map[int]string{
		2: `<key>id</key><integer>7</integer>` + head + pkgs("foo", "foo-1.0_1"), // another number
		3: head + pkgs("foo", "foo-1.0_1"),                                       // no number
		4: `<key>id</key><integer>4</integer>` + head,                            // no packages
		5: `<key>id</key><integer>5</integer>` + head + pkgs("foo", "bar-1.0_1"), // name of another package
		6: `<key>id</key><integer>6</integer>` + head + pkgs("--force", "-f"),    // not a pkgver
		7: `<key>id</key><integer>7</integer>` + pkgs("foo", "foo-1.0_1"),        // no date
		8: `<key>id</key><integer>8</integer>` + head + pkgs("-R", "-R-1.0_1x"),  // no revision
		// no format, and one of a later version
		9:  `<key>id</key><integer>9</integer><key>date</key><string>2026-12-08T10:00:00Z</string>` + pkgs("foo", "foo-1.0_1"),
		10: `<key>id</key><integer>10</integer><key>format</key><integer>2</integer><key>date</key><string>2026-12-08T10:00:00Z</string>` + pkgs("foo", "foo-1.0_1"),
	} {
		write(id, body)
		if e, err := st.Load(id); err == nil {
			t.Errorf("entry %d accepted: %+v", id, e)
		}
	}
	os.WriteFile(st.file(11), []byte("not a property list"), 0o644)
	if _, err := st.Load(11); err == nil {
		t.Error("garbage accepted")
	}
	if _, err := st.Load(99); err == nil || !strings.Contains(err.Error(), "no operation 99") {
		t.Errorf("a missing entry: %v", err)
	}
	// Files that are not entries are not listed.
	os.WriteFile(filepath.Join(st.Dir, "notes.txt"), nil, 0o644)
	os.WriteFile(filepath.Join(st.Dir, "0000000a.plist"), nil, 0o644)
	os.WriteFile(filepath.Join(st.Dir, "00000000.plist"), nil, 0o644)
	ids, _ := st.IDs()
	if !reflect.DeepEqual(ids, []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}) {
		t.Errorf("ids: %v", ids)
	}
}

func TestDiff(t *testing.T) {
	old := state("a-1.0_1", "b-1.0_1", "c-2.0_1", "d-1.0_1", "e-1.0_1")
	new := state("a-1.0_1", "b-1.1_1", "c-1.9_3", "e-1.0_1+hold", "f-0.1_1")
	c := Diff(old, new)
	want := &Changes{
		Installed:  []Change{{Name: "f", New: "f-0.1_1"}},
		Removed:    []Change{{Name: "d", Old: "d-1.0_1"}},
		Upgraded:   []Change{{Name: "b", Old: "b-1.0_1", New: "b-1.1_1"}},
		Downgraded: []Change{{Name: "c", Old: "c-2.0_1", New: "c-1.9_3"}},
		Marked:     []Change{{Name: "e", Old: "e-1.0_1", New: "e-1.0_1"}},
	}
	if !reflect.DeepEqual(c, want) {
		t.Fatalf("got %+v", c)
	}
	if !Diff(old, old).Empty() || c.Empty() {
		t.Fatal("Empty")
	}
	// A revision counts.
	if c := Diff(state("a-1.0_2"), state("a-1.0_1")); len(c.Downgraded) != 1 {
		t.Fatalf("revision: %+v", c)
	}
}

func TestMakePlan(t *testing.T) {
	cur := state("a-1.1_1", "b-1.0_1+auto", "new-1.0_1", "keep-1.0_1+hold")
	target := state("a-1.0_1", "b-1.0_1", "gone-3_1+auto", "keep-1.0_1")
	p := MakePlan(cur, target)
	if !reflect.DeepEqual(p.Install, []string{"a-1.0_1", "gone-3_1"}) {
		t.Errorf("install: %v", p.Install)
	}
	if !reflect.DeepEqual(p.Remove, []string{"new"}) {
		t.Errorf("remove: %v", p.Remove)
	}
	want := map[string][]string{"manual": {"b"}, "auto": {"gone"}, "unhold": {"keep"}}
	if !reflect.DeepEqual(p.Modes, want) {
		t.Errorf("modes: %v", p.Modes)
	}
	if p.Empty() || !MakePlan(cur, cur).Empty() {
		t.Error("Empty")
	}
	// A half-removed package of the target is not gone back to.
	p = MakePlan(state("a-1.0_1"), State{"a": {Pkgver: "a-1.0_1", State: "installed"}, "h": {Pkgver: "h-1.0_1", State: "half-removed"}})
	if !p.Empty() {
		t.Errorf("half-removed in the target: %+v", p)
	}
	// Going to nothing removes everything and installs nothing.
	p = MakePlan(cur, State{})
	if len(p.Install) != 0 || len(p.Remove) != 4 || len(p.Modes) != 0 {
		t.Errorf("to the empty state: %+v", p)
	}
}

func TestStateEqual(t *testing.T) {
	a := state("a-1.0_1", "b-1.0_1+auto")
	if !a.Equal(state("b-1.0_1+auto", "a-1.0_1")) {
		t.Error("same packages")
	}
	for _, o := range []State{state("a-1.0_1"), state("a-1.0_1", "b-1.0_1"), state("a-1.0_2", "b-1.0_1+auto"), state("a-1.0_1", "c-1.0_1+auto")} {
		if a.Equal(o) {
			t.Errorf("equal to %+v", o)
		}
	}
}

// Builds: one that is not known is told from none; two that are
// known and differ are a change, to be undone by installing.
func TestBuilds(t *testing.T) {
	a1 := Pkg{Pkgver: "a-1.0_1", State: "installed", Build: "one"}
	a2 := Pkg{Pkgver: "a-1.0_1", State: "installed", Build: "two"}
	old := Pkg{Pkgver: "a-1.0_1", State: "installed"}
	for _, c := range []struct {
		p, q Pkg
		same bool
	}{{a1, a1, true}, {a1, a2, false}, {a1, old, true}, {old, a2, true}, {old, old, true}} {
		if got := (State{"a": c.p}).Equal(State{"a": c.q}); got != c.same {
			t.Errorf("%q and %q: equal %v", c.p.Build, c.q.Build, got)
		}
		d := Diff(State{"a": c.p}, State{"a": c.q})
		p := MakePlan(State{"a": c.p}, State{"a": c.q})
		if d.Empty() != c.same || p.Empty() != c.same || (len(d.Rebuilt) == 1) == c.same || len(d.Marked) != 0 {
			t.Errorf("%q and %q: diff %+v, plan %+v", c.p.Build, c.q.Build, d, p)
		}
		if !c.same && (len(p.Install) != 1 || p.Install[0] != "a-1.0_1" || p.Builds["a-1.0_1"] != c.q.Build) {
			t.Errorf("plan %+v", p)
		}
	}
	// Another build and another mark: rebuilt, and the mark is in
	// the plan's modes.
	held := a2
	held.Hold = true
	if d, p := Diff(State{"a": a1}, State{"a": held}), MakePlan(State{"a": a1}, State{"a": held}); len(d.Rebuilt) != 1 || len(d.Marked) != 0 || len(p.Modes["hold"]) != 1 {
		t.Errorf("diff %+v, plan %+v", d, p)
	}
	// A mark alone is still a mark, whatever is known of the builds.
	oldHeld := old
	oldHeld.Hold = true
	if d := Diff(State{"a": a1}, State{"a": oldHeld}); len(d.Marked) != 1 || len(d.Rebuilt) != 0 {
		t.Errorf("diff %+v", d)
	}
	// Another version: the build of the target goes with it.
	b := Pkg{Pkgver: "a-1.1_1", State: "installed", Build: "three"}
	if p := MakePlan(State{"a": a1}, State{"a": b}); p.Builds["a-1.1_1"] != "three" {
		t.Errorf("plan %+v", p)
	}
	// Written and read back; read from a package database.
	st := Open(t.TempDir())
	if err := st.Add(&Entry{Type: "install", State: State{"a": a1, "o": {Pkgver: "o-1_1", State: "installed"}}}); err != nil {
		t.Fatal(err)
	}
	en, err := st.Load(1)
	if err != nil || en.State["a"].Build != "one" || en.State["o"].Build != "" {
		t.Fatalf("%+v, %v", en, err)
	}
	db := plist.NewDict()
	pd := plist.NewDict()
	pd.SetString("pkgver", "a-1.0_1")
	pd.SetString("metafile-sha256", "one")
	db.Set("a", pd)
	if got := FromPkgdb(db)["a"].Build; got != "one" {
		t.Fatalf("build %q", got)
	}
}

func TestRevert(t *testing.T) {
	p := func(pkgver string, marks ...string) Pkg {
		q := Pkg{Pkgver: pkgver, State: "installed"}
		for _, m := range marks {
			switch m {
			case "auto":
				q.Auto = true
			case "hold":
				q.Hold = true
			case "lock":
				q.Repolock = true
			default:
				q.Build = m
			}
		}
		return q
	}
	before := State{
		"gone":     p("gone-1_1", "auto"),    // removed by the operation
		"up":       p("up-1_1"),              // upgraded
		"upagain":  p("upagain-1_1"),         // upgraded, and again since
		"held":     p("held-1_1"),            // held by it
		"rebuilt":  p("rebuilt-1_1", "aaaa"), // another build of the same version
		"same":     p("same-1_1"),            // not touched
		"marked2":  p("marked2-1_1", "auto"), // made manual by it, and auto again since
		"back":     p("back-1_1"),            // removed by it, and installed again since
		"upheld":   p("upheld-1_1", "auto"),  // upgraded by it, held since
		"rb2":      p("rb2-1_1", "aaaa"),     // upgraded by it, rebuilt since
		"madeauto": p("madeauto-1_1"), "locked": p("locked-1_1"),
	}
	after := State{
		"new":      p("new-1_1"),
		"newgone":  p("newgone-1_1"), // installed by it, removed since
		"up":       p("up-2_1"),
		"upagain":  p("upagain-2_1"),
		"held":     p("held-1_1", "hold"),
		"rebuilt":  p("rebuilt-1_1", "bbbb"),
		"same":     p("same-1_1"),
		"marked2":  p("marked2-1_1"),
		"upheld":   p("upheld-2_1", "auto"),
		"rb2":      p("rb2-2_1", "bbbb"),
		"madeauto": p("madeauto-1_1", "auto"), "locked": p("locked-1_1", "lock"),
	}
	cur := State{
		"new":      p("new-1_1", "hold"),
		"up":       p("up-2_1"),
		"upagain":  p("upagain-3_1"),
		"held":     p("held-1_1", "hold"),
		"rebuilt":  p("rebuilt-1_1", "bbbb"),
		"same":     p("same-1_1"),
		"marked2":  p("marked2-1_1", "auto"),
		"back":     p("back-2_1"),
		"upheld":   p("upheld-2_1", "auto", "hold"),
		"rb2":      p("rb2-2_1", "cccc"),
		"madeauto": p("madeauto-1_1", "auto"), "locked": p("locked-1_1", "lock"),
		"later": p("later-1_1"), // installed since
	}
	target, kept := Revert(before, after, cur, func(string, State) []string { return nil })
	want := State{
		"gone":     p("gone-1_1", "auto"),
		"up":       p("up-1_1"),
		"upagain":  p("upagain-3_1"),
		"held":     p("held-1_1"),
		"rebuilt":  p("rebuilt-1_1", "aaaa"),
		"same":     p("same-1_1"),
		"marked2":  p("marked2-1_1", "auto"),
		"back":     p("back-2_1"),
		"upheld":   p("upheld-1_1", "auto", "hold"),
		"rb2":      p("rb2-2_1", "cccc"),
		"madeauto": p("madeauto-1_1"), "locked": p("locked-1_1"),
		"later": p("later-1_1"),
		"new":   p("new-1_1", "hold"), // held since: kept
	}
	if !reflect.DeepEqual(target, want) {
		for _, n := range append(want.Names(), target.Names()...) {
			if !reflect.DeepEqual(target[n], want[n]) {
				t.Errorf("%s: %+v, want %+v", n, target[n], want[n])
			}
		}
	}
	wantKept := []Kept{{Name: "back", Then: "", Now: "back-2_1"}, {Name: "new", Then: "new-1_1", Now: "new-1_1", Marked: true}, {Name: "newgone", Then: "newgone-1_1", Now: ""}, {Name: "rb2", Then: "rb2-2_1", Now: "rb2-2_1"}, {Name: "upagain", Then: "upagain-2_1", Now: "upagain-3_1"}}
	if !reflect.DeepEqual(kept, wantKept) {
		t.Errorf("kept %+v", kept)
	}
	// Nothing changed: nothing to take back.
	if target, kept := Revert(cur, cur, cur, nil); !reflect.DeepEqual(target, cur) || len(kept) != 0 {
		t.Errorf("no change: %v %v", target, kept)
	}
}

// What the operation installed stays where a package that stays needs
// it, through a chain, or where its marks were changed since.
func TestRevertKeepsWhatIsNeeded(t *testing.T) {
	p := func(pkgver string, auto bool) Pkg { return Pkg{Pkgver: pkgver, State: "installed", Auto: auto} }
	before := State{"a": p("a-1_1", false)}
	after := State{"a": p("a-1_1", false), "t": p("t-1_1", false), "g": p("g-1_1", true), "e": p("e-1_1", true),
		"x": p("x-1_1", true), "y": p("y-1_1", true)}
	cur := State{"a": p("a-1_1", false), "t": p("t-1_1", false), "g": p("g-1_1", true), "e": p("e-1_1", true),
		"x": p("x-1_1", false), "y": p("y-1_1", true), "j": p("j-1_1", false)}
	revdeps := map[string][]string{"g": {"t", "j"}, "e": {"g"}, "x": {"t"}, "y": {"t"}}
	target, kept := Revert(before, after, cur, func(n string, _ State) []string { return revdeps[n] })
	if got := target.Names(); !reflect.DeepEqual(got, []string{"a", "e", "g", "j", "x"}) {
		t.Errorf("target %v", got)
	}
	want := []Kept{{Name: "e", Then: "e-1_1", Now: "e-1_1", NeededBy: "g"}, {Name: "g", Then: "g-1_1", Now: "g-1_1", NeededBy: "j"},
		{Name: "x", Then: "x-1_1", Now: "x-1_1", Marked: true}}
	if !reflect.DeepEqual(kept, want) {
		t.Errorf("kept %+v", kept)
	}
}

// Only a file named by eight digits is an entry: one with a sign in
// its name is not listed as the entry of that number, and the number
// of a new entry does not follow it.
func TestIDsAreDigits(t *testing.T) {
	st := Open(t.TempDir())
	os.MkdirAll(st.Dir, 0o755)
	for _, name := range []string{"+0000007.plist", "-0000003.plist", "0000 005.plist", "0000000a.plist"} {
		os.WriteFile(filepath.Join(st.Dir, name), nil, 0o644)
	}
	if ids, err := st.IDs(); err != nil || len(ids) != 0 {
		t.Errorf("listed %v, %v", ids, err)
	}
	e := &Entry{Date: time.Now(), Type: "snapshot", State: State{}}
	if err := st.Add(e); err != nil || e.ID != 1 {
		t.Errorf("the first entry got %d, %v", e.ID, err)
	}
}

// After the last number that a file's name can hold there is none: an
// entry is not written under a name that is never listed.
func TestAddAfterTheLastNumber(t *testing.T) {
	st := Open(t.TempDir())
	os.MkdirAll(st.Dir, 0o755)
	os.WriteFile(filepath.Join(st.Dir, "99999999.plist"), nil, 0o644)
	e := &Entry{Date: time.Now(), Type: "snapshot", State: State{}}
	err := st.Add(e)
	if err == nil || !strings.Contains(err.Error(), "no number is left") {
		t.Errorf("Add: %v", err)
	}
	if ents, _ := os.ReadDir(st.Dir); len(ents) != 1 {
		t.Errorf("left in the directory: %v", ents)
	}
}

// An entry is on the disk when Add returns: the directory is synced
// once the entry has its name in it, and not for a number that was
// taken by another writer.
func TestAddSyncsTheDirectory(t *testing.T) {
	st := Open(t.TempDir())
	old := syncDir
	t.Cleanup(func() { syncDir = old })
	var saw []string
	syncDir = func(dir string) {
		if dir != st.Dir {
			t.Errorf("synced %s", dir)
		}
		ents, _ := os.ReadDir(dir)
		var names []string
		for _, de := range ents {
			names = append(names, de.Name())
		}
		saw = append(saw, strings.Join(names, " "))
	}
	for i := 0; i < 2; i++ {
		if err := st.Add(&Entry{Date: time.Now(), Type: "snapshot", State: State{}}); err != nil {
			t.Fatal(err)
		}
	}
	if want := []string{"00000001.plist", "00000001.plist 00000002.plist"}; !reflect.DeepEqual(saw, want) {
		t.Errorf("the directory, when it was synced: %q, want %q", saw, want)
	}
}

// A file that an Add which was killed left under its temporary name is
// removed by the next one; one that is new, of a writer at work, stays.
func TestAddClearsWhatWasLeft(t *testing.T) {
	st := Open(t.TempDir())
	os.MkdirAll(st.Dir, 0o755)
	left, fresh := filepath.Join(st.Dir, ".new-123"), filepath.Join(st.Dir, ".new-456")
	os.WriteFile(left, []byte("half"), 0o600)
	os.WriteFile(fresh, []byte("half"), 0o600)
	long := time.Now().Add(-2 * time.Hour)
	os.Chtimes(left, long, long)
	if err := st.Add(&Entry{Date: time.Now(), Type: "snapshot", State: State{}}); err != nil {
		t.Fatal(err)
	}
	var names []string
	ents, _ := os.ReadDir(st.Dir)
	for _, de := range ents {
		names = append(names, de.Name())
	}
	if got := strings.Join(names, " "); got != ".new-456 00000001.plist" {
		t.Errorf("in the directory: %s", got)
	}
}

// An entry as slxbps 1.54.0 wrote it is read, and what is added to an
// entry for an update of repositories leaves the rest as that release
// reads it: format 1, and the packages as they were.
func TestEntryOfAnEarlierRelease(t *testing.T) {
	const old = `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple Computer//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>command</key>
	<array>
		<string>slxbps</string>
		<string>install</string>
		<string>foo</string>
	</array>
	<key>date</key>
	<string>2026-12-10T08:00:00Z</string>
	<key>format</key>
	<integer>1</integer>
	<key>id</key>
	<integer>1</integer>
	<key>packages</key>
	<dict>
		<key>foo</key>
		<dict>
			<key>pkgver</key>
			<string>foo-1.0_1</string>
			<key>state</key>
			<string>installed</string>
		</dict>
	</dict>
	<key>status</key>
	<integer>0</integer>
	<key>type</key>
	<string>install</string>
</dict>
</plist>
`
	s := Open(t.TempDir())
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(s.file(1), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	first, err := s.Load(1)
	if err != nil || first.Repos != nil || !first.State.Equal(state("foo-1.0_1")) {
		t.Fatalf("%+v, %v", first, err)
	}
	// Written again it is the same file, byte for byte.
	if again := &(Entry{ID: 1, Date: first.Date, Type: first.Type, Command: first.Command, State: first.State}); string(plist.Externalize(again.dict())) != old {
		t.Errorf("written anew:\n%s", plist.Externalize(again.dict()))
	}
	want := []RepoUpdate{
		{URL: "https://example.org/a", Before: strings.Repeat("0", 64), After: strings.Repeat("1", 64), Packages: 7, Compared: true, New: 3, Updated: 2, Gone: 1},
		{URL: "https://example.org/b", After: strings.Repeat("2", 64), Packages: -1},
	}
	if err := s.Add(&Entry{Date: first.Date, Type: UpdateRepo, State: first.State, Repos: want}); err != nil {
		t.Fatal(err)
	}
	d, err := plist.DictFromFile(s.file(2))
	if err != nil {
		t.Fatal(err)
	}
	if f, _ := d.GetNumber("format"); f.Int64() != 1 || d.GetDict("packages").GetDict("foo").Str("pkgver") != "foo-1.0_1" {
		t.Errorf("not what 1.54.0 reads:\n%s", plist.Externalize(d))
	}
	if en, err := s.Load(2); err != nil || !reflect.DeepEqual(en.Repos, want) {
		t.Errorf("read back %+v, %v", en, err)
	}
	if s.isUpdate(1) || !s.isUpdate(2) {
		t.Errorf("isUpdate: %v %v, not false true", s.isUpdate(1), s.isUpdate(2))
	}
}

// An entry that is written again has its number, and leaves nothing beside
// it; one that cannot be written is as it was.
func TestReplace(t *testing.T) {
	st := Open(t.TempDir())
	e := &Entry{Date: time.Now(), Type: "upgrade", State: state("a-1.0_1")}
	if err := st.Add(e); err != nil {
		t.Fatal(err)
	}
	e.Status, e.State = 7, state("a-1.0_1+hold")
	if err := st.Replace(e); err != nil {
		t.Fatal(err)
	}
	back, err := st.Last()
	if err != nil || back.ID != 1 || back.Status != 7 || !back.State.Equal(e.State) {
		t.Fatalf("read back: %v %+v", err, back)
	}
	if ents, _ := os.ReadDir(st.Dir); len(ents) != 1 {
		t.Errorf("in the directory: %v", ents)
	}
}

// What an interrupted operation left half done, at the version it is to
// have, is not where it was to come to.
func TestPlanFinishesWhatWasInterrupted(t *testing.T) {
	in := func(state string) State { return State{"a": {Pkgver: "a-1_1", State: state}} }
	for _, c := range []struct {
		cur, target        string
		install, configure int
	}{
		{"unpacked", "installed", 0, 1},
		{"half-removed", "installed", 1, 0},
		{"installed", "unpacked", 0, 0},
		{"unpacked", "unpacked", 0, 0},
		{"installed", "installed", 0, 0},
	} {
		p := MakePlan(in(c.cur), in(c.target))
		if len(p.Install) != c.install || len(p.Configure) != c.configure || p.Empty() != (c.install+c.configure == 0) {
			t.Errorf("from %s to %s: %+v", c.cur, c.target, p)
		}
	}
}

// Taking an operation back that was interrupted, or doing so again after
// that was.
func TestRevertFinishesWhatWasInterrupted(t *testing.T) {
	is := func(pkgver, state string, auto bool) Pkg { return Pkg{Pkgver: pkgver, State: state, Auto: auto} }
	for _, c := range []struct {
		what               string
		before, after, cur State
		want               Pkg
		kept               int
	}{
		{"a removal taken back in part", State{"a": is("a-1_1", "installed", true)}, State{}, State{"a": is("a-1_1", "unpacked", false)}, is("a-1_1", "installed", true), 0},
		{"installed again since, and whole", State{"a": is("a-1_1", "installed", true)}, State{}, State{"a": is("a-1_1", "installed", false)}, is("a-1_1", "installed", false), 1},
		{"an upgrade taken back in part", State{"a": is("a-1_1", "installed", true)}, State{"a": is("a-2_1", "installed", true)}, State{"a": is("a-1_1", "unpacked", true)}, is("a-1_1", "installed", true), 0},
		{"a removal that was interrupted", State{"a": is("a-1_1", "installed", true)}, State{"a": is("a-1_1", "half-removed", true)}, State{"a": is("a-1_1", "half-removed", true)}, is("a-1_1", "installed", true), 0},
		{"a removal since, which is not its doing", State{"a": is("a-1_1", "installed", true)}, State{"a": is("a-1_1", "installed", false)}, State{"a": is("a-1_1", "half-removed", false)}, is("a-1_1", "half-removed", true), 0},
	} {
		target, kept := Revert(c.before, c.after, c.cur, func(string, State) []string { return nil })
		if target["a"] != c.want || len(kept) != c.kept {
			t.Errorf("%s: %+v, kept %+v, want %+v", c.what, target["a"], kept, c.want)
		}
	}
}

// A package the operation installed goes with what it was installed for,
// when that goes back to a version that does without it.
func TestRevertTakesWhatTheUpgradeBrought(t *testing.T) {
	p := func(pkgver string) Pkg { return Pkg{Pkgver: pkgver, State: "installed"} }
	before := State{"a": p("a-1_1")}
	after := State{"a": p("a-2_1"), "n": p("n-1_1")}
	needs := func(_ string, target State) []string {
		if target["a"].Pkgver == "a-1_1" {
			return nil
		}
		return []string{"a"}
	}
	if target, kept := Revert(before, after, after, needs); len(target) != 1 || target["a"].Pkgver != "a-1_1" || len(kept) != 0 {
		t.Errorf("%+v, kept %+v", target, kept)
	}
	// Upgraded again since, it stays, and needs it still.
	cur := State{"a": p("a-3_1"), "n": p("n-1_1")}
	if target, kept := Revert(before, after, cur, needs); len(target) != 2 || len(kept) != 2 {
		t.Errorf("a stays: %+v, kept %+v", target, kept)
	}
}

// A package that was unpacked and is installed was configured, which is
// more than a mark; one whose marks changed as well is told of twice.
func TestDiffConfigured(t *testing.T) {
	p := func(state string, auto bool) State {
		return State{"a": {Pkgver: "a-1_1", State: state, Auto: auto}}
	}
	for _, c := range []struct {
		old, new           State
		configured, marked int
	}{
		{p("unpacked", false), p("installed", false), 1, 0},
		{p("unpacked", false), p("installed", true), 1, 1},
		{p("installed", false), p("installed", true), 0, 1},
		{p("installed", false), p("unpacked", false), 0, 1},
		{p("unpacked", false), p("unpacked", false), 0, 0},
	} {
		if d := Diff(c.old, c.new); len(d.Configured) != c.configured || len(d.Marked) != c.marked || d.Empty() != (c.configured+c.marked == 0) {
			t.Errorf("%+v to %+v: %+v", c.old, c.new, d)
		}
	}
}

// A package that was half removed and is there again was installed.
func TestDiffHalfRemoved(t *testing.T) {
	p := func(state string) State { return State{"a": {Pkgver: "a-1_1", State: state}} }
	if d := Diff(p("half-removed"), p("installed")); len(d.Installed) != 1 || len(d.Marked) != 0 {
		t.Errorf("installed again: %+v", d)
	}
	if d := Diff(p("installed"), p("half-removed")); len(d.Marked) != 1 || len(d.Installed) != 0 {
		t.Errorf("half removed: %+v", d)
	}
}
