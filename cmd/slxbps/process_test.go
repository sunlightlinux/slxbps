package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Whether what a run left goes is what /proc says of its process, and
// no signal asks: here a /proc that is not the system's, with a process
// that is not there in truth and without one that is.
func TestLeftoversAskProc(t *testing.T) {
	ended := exec.Command("/bin/true")
	if err := ended.Run(); err != nil {
		t.Skip(err)
	}
	dead, self := ended.ProcessState.Pid(), os.Getpid()
	alive := exec.Command("/bin/cat")
	in, err := alive.StdinPipe()
	if err != nil || alive.Start() != nil {
		t.Skip(err)
	}
	defer alive.Wait()
	defer in.Close()
	live := alive.Process.Pid

	old := procDir
	defer func() { procDir = old }()
	const boot = 1700000000
	stat := func(p string, pid int, began time.Time) {
		os.MkdirAll(filepath.Join(p, strconv.Itoa(pid)), 0o755)
		os.WriteFile(filepath.Join(p, strconv.Itoa(pid), "stat"), fmt.Appendf(nil,
			"%d (a) b (c) S 1 1 1 0 -1 4194304 1 0 0 0 0 0 0 0 20 0 1 0 %d 1 1\n", pid, (began.Unix()-boot)*100), 0o644)
	}
	proc := func(self string) string {
		p := t.TempDir()
		os.Symlink(self, filepath.Join(p, "self"))
		os.WriteFile(filepath.Join(p, "stat"), fmt.Appendf(nil, "cpu 1 2\nbtime %d\n", boot), 0o644)
		stat(p, 1, time.Unix(boot, 0))
		stat(p, dead, time.Now().Add(-50*time.Hour))
		return p
	}
	good := proc(strconv.Itoa(self))
	later := proc(strconv.Itoa(self))
	stat(later, dead, time.Now())
	hidden := proc(strconv.Itoa(self))
	os.RemoveAll(filepath.Join(hidden, "1"))
	left := func(prefix string, pid any) string { return fmt.Sprintf("%s%v-x", prefix, pid) }
	for _, c := range []struct {
		what, proc             string
		shadowsGone, reposGone []int
	}{
		{"/proc", good, []int{live}, []int{live}},
		// As when the clock was set forward while the run is alive.
		{"a process that began after the directory was made", later, []int{live}, []int{live}},
		{"no /proc", t.TempDir(), nil, nil},
		{"the /proc of another namespace", proc("77"), nil, nil},
		{"a /proc that hides processes", hidden, nil, nil},
	} {
		procDir = c.proc
		r := t.TempDir()
		state := filepath.Join(r, statePath)
		for prefix, gone := range map[string][]int{shadowPrefix: c.shadowsGone, tempRepoPrefix: c.reposGone} {
			want := []string{}
			for _, pid := range []any{live, dead, "4294967295", "-1", "0", "1", "99999999999999999999", "2147483648"} {
				d := filepath.Join(state, left(prefix, pid))
				os.MkdirAll(d, 0o755)
				day := time.Now().Add(-25 * time.Hour)
				os.Chtimes(d, day, day)
				if n, ok := pid.(int); !ok || !slices.Contains(gone, n) {
					want = append(want, left(prefix, pid))
				}
			}
			if prefix == shadowPrefix {
				removeLeft(state, shadowPrefix)
			} else {
				removeLeftRepos(r)
			}
			got := []string{}
			ents, _ := os.ReadDir(state)
			for _, de := range ents {
				got = append(got, de.Name())
			}
			slices.Sort(want)
			if !slices.Equal(got, want) {
				t.Errorf("%s: left %q\nwant %q", c.what, got, want)
			}
			os.RemoveAll(state)
		}
	}
}

// A number that is another process's by now is no reason to keep what a
// run left: that one began at another time, or it is another boot.
func TestLeftOfAReusedPid(t *testing.T) {
	mine := runName(shadowPrefix)
	parts := strings.Split(strings.TrimPrefix(mine, shadowPrefix), "-")
	if len(parts) != 4 || parts[1] == "" || len(parts[2]) != 16 {
		t.Skipf("/proc does not say: %q", mine)
	}
	name := func(start, boot string) string {
		return fmt.Sprintf("%s%d-%s-%s-77", shadowPrefix, os.Getpid(), start, boot)
	}
	old := procDir
	defer func() { procDir = old }()
	elsewhere := t.TempDir() // the /proc of another namespace
	os.Symlink("77", filepath.Join(elsewhere, "self"))
	os.Mkdir(filepath.Join(elsewhere, parts[0]), 0o755)
	os.WriteFile(filepath.Join(elsewhere, parts[0], "stat"), []byte("1 (a) S"+strings.Repeat(" 5", 40)), 0o644)
	for _, c := range []struct {
		what, proc, name string
		age              time.Duration
		goes             bool
	}{
		{"this run", old, mine + "77", 25 * time.Hour, false},
		{"another start", old, name("1", parts[2]), 25 * time.Hour, true},
		{"another start, not a day old", old, name("1", parts[2]), 23 * time.Hour, false},
		{"another boot", old, name(parts[1], "0123456789abcdef"), 25 * time.Hour, true},
		{"a name without the two", old, fmt.Sprintf("%s%d-77", shadowPrefix, os.Getpid()), 25 * time.Hour, false},
		{"another start, no /proc", t.TempDir(), name("1", parts[2]), 25 * time.Hour, false},
		{"another start, the /proc of others", elsewhere, name("1", parts[2]), 25 * time.Hour, false},
	} {
		procDir = c.proc
		dir := t.TempDir()
		d := filepath.Join(dir, c.name)
		os.Mkdir(d, 0o700)
		os.Chtimes(d, time.Now().Add(-c.age), time.Now().Add(-c.age))
		removeLeft(dir, shadowPrefix)
		if exists(d) == c.goes {
			t.Errorf("%s: there: %v, want %v", c.what, exists(d), !c.goes)
		}
		// A repository of cached files is made and removed under the
		// lock, whatever its age.
		r := t.TempDir()
		d = filepath.Join(r, statePath, strings.Replace(c.name, shadowPrefix, tempRepoPrefix, 1))
		os.MkdirAll(d, 0o755)
		removeLeftRepos(r)
		if goes := c.goes || c.age < 24*time.Hour; exists(d) == goes {
			t.Errorf("%s: the repository is there: %v, want %v", c.what, exists(d), !goes)
		}
	}
}

// The name of the repository says all that whether it goes is asked by.
func TestCacheRepositoryName(t *testing.T) {
	want := runName(tempRepoPrefix)
	dir, _ := cacheRepository(&env{opts: options{"rootdir": {t.TempDir()}}, run: (&fake{}).run}, nil, nil)
	if !strings.HasPrefix(filepath.Base(dir), want) {
		t.Errorf("made %q, want %q and more", dir, want)
	}
}

// So does that of the repository of files given, and what a killed run
// left of it goes when the next is made.
func TestLeftLinkRepositories(t *testing.T) {
	ended := exec.Command("/bin/true")
	if err := ended.Run(); err != nil {
		t.Skip(err)
	}
	dead := ended.ProcessState.Pid()
	if !processGone(dead) {
		t.Skip("/proc does not say")
	}
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	file := filepath.Join(t.TempDir(), "a-1.0_1.noarch.xbps")
	os.WriteFile(file, []byte("a"), 0o644)
	want := []string{}
	for _, c := range []struct {
		name string
		age  time.Duration
		goes bool
	}{
		{fmt.Sprintf("%s%d-1", linkPrefix, dead), 25 * time.Hour, true},
		{fmt.Sprintf("%s%d-2", linkPrefix, dead), 23 * time.Hour, false},
		{fmt.Sprintf("%s%d-3", linkPrefix, os.Getpid()), 25 * time.Hour, false},
		{linkPrefix + "123456789", 25 * time.Hour, false}, // of an earlier release
		{fmt.Sprintf("%s%d-4", shadowPrefix, dead), 25 * time.Hour, false},
	} {
		d := filepath.Join(tmp, c.name)
		os.Mkdir(d, 0o700)
		os.Symlink(file, filepath.Join(d, filepath.Base(file)))
		os.Chtimes(d, time.Now().Add(-c.age), time.Now().Add(-c.age))
		if !c.goes {
			want = append(want, c.name)
		}
	}
	dir, err := linkRepository(&env{opts: options{"rootdir": {t.TempDir()}}, run: (&fake{}).run}, [][2]string{{filepath.Base(file), file}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(filepath.Base(dir), runName(linkPrefix)) {
		t.Errorf("made %q, want %q and more", dir, runName(linkPrefix))
	}
	want = append(want, filepath.Base(dir))
	got := []string{}
	ents, _ := os.ReadDir(tmp)
	for _, de := range ents {
		got = append(got, de.Name())
	}
	slices.Sort(want)
	if !slices.Equal(got, want) || !exists(file) {
		t.Errorf("left %q\nwant %q; the file is there: %v", got, want, exists(file))
	}
}

// And of the directory an index is read from, which is gone at once when
// the run is not killed.
func TestLeftIndexes(t *testing.T) {
	ended := exec.Command("/bin/true")
	if err := ended.Run(); err != nil {
		t.Skip(err)
	}
	dead := ended.ProcessState.Pid()
	if !processGone(dead) {
		t.Skip("/proc does not say")
	}
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	h, err := (&env{opts: options{"rootdir": {t.TempDir()}}}).handle()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{}
	for _, c := range []struct {
		name string
		age  time.Duration
		goes bool
	}{
		{fmt.Sprintf("slxbps-index-%d-1", dead), 25 * time.Hour, true},
		{fmt.Sprintf("slxbps-index-%d-2", dead), 23 * time.Hour, false},
		{fmt.Sprintf("slxbps-index-%d-3", os.Getpid()), 25 * time.Hour, false},
		{"slxbps-index-123456789", 25 * time.Hour, false}, // of an earlier release
	} {
		d := filepath.Join(tmp, c.name)
		os.Mkdir(d, 0o700)
		os.WriteFile(filepath.Join(d, "x86_64-repodata"), nil, 0o600)
		os.Chtimes(d, time.Now().Add(-c.age), time.Now().Add(-c.age))
		if !c.goes {
			want = append(want, c.name)
		}
	}
	repoIndex{"https://e.org/r", []byte("no index")}.packages(h)
	got := []string{}
	ents, _ := os.ReadDir(tmp)
	for _, de := range ents {
		got = append(got, de.Name())
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("left %q\nwant %q", got, want)
	}
}

// What /proc of this system says of this process and of one that ended.
func TestProcessGone(t *testing.T) {
	ended := exec.Command("/bin/true")
	if err := ended.Run(); err != nil {
		t.Skip(err)
	}
	if _, err := os.Stat("/proc/1"); err != nil {
		t.Skip(err)
	}
	if processGone(os.Getpid()) {
		t.Error("this process is gone")
	}
	if !processGone(ended.ProcessState.Pid()) {
		t.Error("one that ended is there")
	}
}

// Only a directory is such a repository: a file or a link with the name
// of one stays, and what the link leads to.
func TestLeftRepositoriesAreDirectories(t *testing.T) {
	ended := exec.Command("/bin/true")
	if err := ended.Run(); err != nil {
		t.Skip(err)
	}
	dead := ended.ProcessState.Pid()
	if !processGone(dead) {
		t.Skip("/proc does not say")
	}
	r := t.TempDir()
	state := filepath.Join(r, statePath)
	name := func(s string) string { return filepath.Join(state, fmt.Sprintf("%s%d-%s", tempRepoPrefix, dead, s)) }
	os.MkdirAll(name("dir"), 0o755)
	os.WriteFile(name("file"), nil, 0o644)
	os.Symlink(t.TempDir(), name("link"))
	removeLeftRepos(r)
	for s, stays := range map[string]bool{"dir": false, "file": true, "link": true} {
		if _, err := os.Lstat(name(s)); (err == nil) != stays {
			t.Errorf("%s: %v, stays %v", s, err, stays)
		}
	}
}
