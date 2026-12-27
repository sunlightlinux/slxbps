package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sunlightlinux/slxbps/internal/history"
)

// updating is update-repo over a tool that leaves these packages in the
// copy of the index of the remote repository uri, or, with none given,
// the copy as it is.
func updating(t *testing.T, r, uri string, pkgs []string, args ...string) (stderr string, rv int) {
	t.Helper()
	run := func(tool string, args []string, out io.Writer) int {
		if len(pkgs) > 0 {
			writeRepo(t, remoteIndexDir(t, r, uri), pkgs...)
		}
		return 0
	}
	var errb strings.Builder
	rv = dispatch(&env{stdin: strings.NewReader(""), stdout: io.Discard, stderr: &errb, run: run},
		append([]string{"-r", r, "-R", uri}, args...))
	return errb.String(), rv
}

func remoteIndexDir(t *testing.T, r, uri string) string {
	t.Helper()
	e := &env{stdout: io.Discard, stderr: io.Discard, opts: options{"rootdir": {r}}}
	h, err := e.handle()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Dir(repodataPath(h, uri))
}

// history lists a repository update that changed an index, with what
// came to it, went, or is at another version; none that changed none.
func TestHistoryRepoUpdate(t *testing.T) {
	r := root(t, "foo-1.0_1")
	uri := "https://me:secret@example.org/r"
	updating(t, r, uri, []string{"a-1.0_1", "b-1.0_1"}, "update-repo")
	updating(t, r, uri, nil, "update-repo")
	updating(t, r, uri, []string{"a-1.0_1", "b-1.0_1"}, "update-repo", "-f")
	updating(t, r, uri, []string{"a-2.0_1", "c-1.0_1", "d-1.0_1"}, "update-repo")
	updating(t, r, uri, []string{"e-1.0_1"}, "--no-history", "update-repo")

	out, stderr, rv := slx(t, &fake{}, "-r", r, "history")
	var got []string
	for _, l := range strings.Split(strings.TrimSpace(out), "\n")[1:] {
		f := strings.Fields(l)
		got = append(got, f[0]+" "+strings.Join(f[3:], " "))
	}
	want := []string{
		"1 snapshot 1 packages -",
		"2 update-repo 1 new index -r " + r + " -R https://***@example.org/r update-repo",
		"3 update-repo indexes +2 ~1 -1 -r " + r + " -R https://***@example.org/r update-repo",
	}
	if rv != 0 || stderr != "" || strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("status %d, %q, listed\n%s\nnot\n%s", rv, stderr, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	out, _, rv = slx(t, &fake{}, "-r", r, "history", "3")
	if rv != 0 || !strings.Contains(out, "Operation 3: update-repo, ") || !strings.Contains(out, "https://***@example.org/r") ||
		strings.Contains(out, "No package changed") || strings.Contains(out, "secret") {
		t.Errorf("history 3: status %d\n%s", rv, out)
	}

	out, _, _ = slx(t, &fake{}, "-r", r, "--json", "history", "3")
	var op jsonOperation
	if err := json.Unmarshal([]byte(out), &op); err != nil {
		t.Fatal(err)
	}
	if len(op.Repositories) != 1 {
		t.Fatalf("json: %s", out)
	}
	u := op.Repositories[0]
	if u.Repository != "https://***@example.org/r" || u.Packages == nil || *u.Packages != 3 || u.New == nil || *u.New != 2 ||
		*u.Updated != 1 || *u.Gone != 1 || len(u.Before) != 64 || len(u.After) != 64 || u.Before == u.After {
		t.Errorf("json: %s", out)
	}
	// What is no repository update says nothing of repositories.
	if out, _, _ := slx(t, &fake{}, "-r", r, "--json", "history", "1"); strings.Contains(out, "repositories") {
		t.Errorf("json of a snapshot: %s", out)
	}
}

// The record of a root with no package in it starts with the first
// that is installed, as operation 1, and not with the indexes fetched
// for that.
func TestHistoryRepoUpdateNewRoot(t *testing.T) {
	r := t.TempDir()
	if stderr, rv := updating(t, r, "https://example.org/r", []string{"a-1.0_1"}, "update-repo"); rv != 0 || stderr != "" {
		t.Fatalf("status %d, %q", rv, stderr)
	}
	if ids, err := history.Open(r).IDs(); err != nil || len(ids) != 0 {
		t.Errorf("recorded %v, %v", ids, err)
	}
}

// A repository update is not gone back to, nor taken back, and --undo
// passes over it.
func TestHistoryRepoUpdateNoWayBack(t *testing.T) {
	r := root(t, "foo-1.0_1")
	uri := "https://example.org/r"
	updating(t, r, uri, []string{"a-1.0_1"}, "update-repo")
	for _, o := range []string{"--takeback", "--revert"} {
		f := &fake{}
		_, stderr, rv := slx(t, f, "-r", r, "-y", "history", o, "2")
		if rv != exitFailure || len(f.calls) != 0 || !strings.Contains(stderr, "operation 2 fetched indexes of repositories") {
			t.Errorf("%s: status %d, ran %q, %q", o, rv, f.calls, stderr)
		}
	}
	if _, stderr, _ := slx(t, &fake{}, "-r", r, "-y", "history", "--takeback", "2"); !strings.Contains(stderr, "\"slxbps history --takeback 1\"") {
		t.Errorf("--takeback says nothing of the operation before it: %q", stderr)
	}
	// A package changes: --undo goes to what was before, by the
	// number of an operation that can be gone back to.
	b, err := os.ReadFile(filepath.Join(root(t, "foo-2.0_1"), "var/db/xbps/pkgdb-0.38.plist"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	out, stderr, _ := slx(t, &fake{}, "-r", r, "-n", "history", "--undo")
	if !strings.Contains(out, "Going back to the state after operation 1 (snapshot") {
		t.Errorf("--undo: %q %q", out, stderr)
	}
}

// --keep and history-keep count operations: repository updates, one a
// night, do not push the states to go back to out of the record.
func TestHistoryKeepRepoUpdates(t *testing.T) {
	r := root(t, "foo-1.0_1")
	uri := "https://example.org/r"
	st := history.Open(r)
	add := func(kind string) {
		t.Helper()
		en := &history.Entry{Type: kind, State: history.State{"foo": {Pkgver: "foo-1.0_1", State: "installed"}}}
		if kind == history.UpdateRepo {
			en.Repos = []history.RepoUpdate{{URL: uri, After: strings.Repeat("0", 64), Packages: -1}}
		}
		if err := st.Add(en); err != nil {
			t.Fatal(err)
		}
	}
	for _, kind := range []string{"install", history.UpdateRepo, "install", history.UpdateRepo, "install", history.UpdateRepo, history.UpdateRepo} {
		add(kind)
	}
	out, _, rv := slx(t, &fake{}, "-r", r, "history", "--keep", "2")
	ids, _ := st.IDs()
	if rv != 0 || len(ids) != 5 || ids[0] != 3 || !strings.Contains(out, "Removed operations 1 to 2 from the record; 2 operations and 3 repository updates are kept.") {
		t.Errorf("--keep 2: status %d, %q, left %v", rv, out, ids)
	}
	if out, _, _ := slx(t, &fake{}, "-r", r, "history", "--keep", "2"); !strings.Contains(out, "The record has 2 operations and 3 repository updates: nothing to remove.") {
		t.Errorf("again: %q", out)
	}
	// Of the updates themselves the newest stay, whatever the settings.
	for i := 0; i < maxRepoUpdates+5; i++ {
		add(history.UpdateRepo)
	}
	updating(t, r, uri, []string{"a-1.0_1"}, "update-repo")
	ids, _ = st.IDs()
	updates := 0
	for _, id := range ids {
		if en, err := st.Load(id); err != nil {
			t.Fatal(err)
		} else if en.Type == history.UpdateRepo {
			updates++
		}
	}
	if updates != maxRepoUpdates || len(ids) != maxRepoUpdates+2 {
		t.Errorf("%d updates of %d entries, not %d", updates, len(ids), maxRepoUpdates)
	}
}
