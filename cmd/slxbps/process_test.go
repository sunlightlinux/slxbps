package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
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
	reused := proc(strconv.Itoa(self))
	stat(reused, dead, time.Now())
	hidden := proc(strconv.Itoa(self))
	os.RemoveAll(filepath.Join(hidden, "1"))
	left := func(prefix string, pid any) string { return fmt.Sprintf("%s%v-x", prefix, pid) }
	for _, c := range []struct {
		what, proc             string
		shadowsGone, reposGone []int
	}{
		{"/proc", good, []int{live}, []int{live}},
		{"the number of another process now", reused, []int{live, dead}, []int{live}},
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
				removeLeftShadows(state)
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

// What /proc of this system says of this process and of one that ended.
func TestProcessGone(t *testing.T) {
	ended := exec.Command("/bin/true")
	if err := ended.Run(); err != nil {
		t.Skip(err)
	}
	if _, err := os.Stat("/proc/1"); err != nil {
		t.Skip(err)
	}
	if gone, began := processGone(os.Getpid()); gone || time.Since(began) > time.Hour || time.Until(began) > time.Minute {
		t.Errorf("this process: gone %v, began %s", gone, began)
	}
	if gone, _ := processGone(ended.ProcessState.Pid()); !gone {
		t.Error("one that ended is there")
	}
}
