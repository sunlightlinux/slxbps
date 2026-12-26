package main

import (
	"strings"
	"testing"
	"testing/fstest"
	"unicode/utf8"
)

// A package on hold with a newer version is in the dry run of the
// tool, as "hold", and an upgrade does not change it.
func TestStatusDoesNotCountHeld(t *testing.T) {
	r := root(t, "a-1.0_1", "b-1.0_1")
	run := "xbps-install -r " + r + " --repository=/repo -u -n"
	f := &fake{answers: answers{run: {out: "a-1.1_1 hold noarch /repo 5 563\nb-1.1_1 update noarch /repo 4 559\n"}}}
	out, _, rv := slx(t, f, "-r", r, "-R", "/repo", "status")
	if rv != 0 || !strings.Contains(out, "Upgrades:      1 package would change") {
		t.Errorf("status %d:\n%s", rv, out)
	}
	if got := compact(jsonOf(t, f, 0, "-r", r, "-R", "/repo", "status")); !strings.Contains(got, `"upgrades":1`) {
		t.Errorf("json: %s", got)
	}
	f = &fake{answers: answers{run: {out: "a-1.1_1 hold noarch /repo 5 563\n"}}}
	if out, _, _ := slx(t, f, "-r", r, "-R", "/repo", "status"); !strings.Contains(out, "Upgrades:      none, ") {
		t.Errorf("only one on hold:\n%s", out)
	}
}

// A version two repositories have is listed as the first describes
// it, with several patterns as with one, and as --json has it.
func TestSearchEachDescribesFromTheFirst(t *testing.T) {
	found := "[-] font-mono-1_1 a mono font\n[-] font-mono-1_1 rebuilt elsewhere, mono font\n"
	f := &fake{answers: answers{"xbps-query -Rs -- font": {out: found}, "xbps-query -Rs -- mono": {out: found}}}
	if out, _, rv := slx(t, f, "search", "font", "mono"); rv != 0 || out != "[-] font-mono-1_1 a mono font\n" {
		t.Errorf("status %d: %q", rv, out)
	}
}

// The width of a terminal is in letters, not bytes: a line is cut
// between two of them, and one that fits is not cut.
func TestSearchCutBetweenLetters(t *testing.T) {
	onTerminal(t, 20)
	f := &fake{answers: answers{"xbps-query -Rs -- zz": {out: "[-] a-1_1 01234éééééééé\n[-] b-1_1 ééééééééé\n"}}}
	out, _, _ := slx(t, f, "--no-color", "search", "zz")
	if !utf8.ValidString(out) {
		t.Errorf("a letter was cut in two: %q", out)
	}
	if want := "[-] a-1_1 01234é...\n[-] b-1_1 ééééééééé\n"; out != want {
		t.Errorf("got %q, want %q", out, want)
	}
}

// endingProc is a proc file system where the process pid ends as soon
// as its maps were read.
type endingProc struct {
	fstest.MapFS
	pid string
}

func (p endingProc) ReadFile(name string) ([]byte, error) {
	data, err := p.MapFS.ReadFile(name)
	if name == p.pid+"/maps" {
		for n := range p.MapFS {
			if strings.HasPrefix(n, p.pid+"/") {
				delete(p.MapFS, n)
			}
		}
	}
	return data, err
}

// A process that ends while it is looked at runs nothing any more: it
// is not listed, without a name and as of user -1.
func TestStaleProcsEnded(t *testing.T) {
	stale := []byte("7f00-7f01 r-xp 00000000 08:04 1 /usr/lib/libssl.so.3 (deleted)\n")
	proc := endingProc{fstest.MapFS{
		"self/maps": {}, "7/maps": {Data: stale}, "7/comm": {Data: []byte("ends\n")},
		"9/maps": {Data: stale}, "9/comm": {Data: []byte("stays\n")},
	}, "7"}
	list, partial, elsewhere := staleProcs(proc)
	if len(list) != 1 || list[0].PID != 9 || partial || elsewhere != 0 {
		t.Errorf("%+v, partial %v, elsewhere %d", list, partial, elsewhere)
	}
}

// Without a proc file system, in a chroot say, no process was looked
// at: that is not "nothing to restart".
func TestStaleProcsWithoutProc(t *testing.T) {
	if list, partial, _ := staleProcs(fstest.MapFS{}); !partial || len(list) != 0 {
		t.Errorf("partial %v, %v", partial, list)
	}
}
