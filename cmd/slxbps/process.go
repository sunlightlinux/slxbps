package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// pidOfName is the process id in the name of what a run left: prefix,
// the id, "-" and more. A name is anybody's to give: what is no id a
// process can have, or is that of the first one, is none.
func pidOfName(name, prefix string) (pid int, ok bool) {
	rest, ok := strings.CutPrefix(name, prefix)
	num, _, dash := strings.Cut(rest, "-")
	n, err := strconv.ParseInt(num, 10, 32)
	if !ok || !dash || err != nil || n <= 1 {
		return 0, false
	}
	return int(n), true
}

// procDir is where the kernel shows the processes; the tests replace it.
var procDir = "/proc"

// processGone says whether there is no process pid any more, and of one
// that is there when it began, the zero time when that cannot be read.
// It looks in /proc and signals nothing, not with signal 0 either: a
// number that was read from somewhere is not to reach kill(2). Where
// /proc cannot tell, nothing is gone: when it is not mounted, is that of
// another namespace, or hides the processes of other users.
func processGone(pid int) (gone bool, began time.Time) {
	self, err := os.Readlink(filepath.Join(procDir, "self"))
	if err != nil || self != strconv.Itoa(os.Getpid()) {
		return false, began
	}
	if _, err := os.Stat(filepath.Join(procDir, "1")); err != nil {
		return false, began
	}
	dir := filepath.Join(procDir, strconv.Itoa(pid))
	if _, err := os.Stat(dir); err != nil {
		return os.IsNotExist(err), began
	}
	// The 22nd field of its stat is when it began, in hundredths of a
	// second since the system did, which is "btime" in /proc/stat. The
	// name of the program, the second, is in parentheses and may have
	// anything in it.
	stat, _ := os.ReadFile(filepath.Join(dir, "stat"))
	fields := strings.Fields(string(stat[bytes.LastIndexByte(stat, ')')+1:]))
	if len(fields) < 20 {
		return false, began
	}
	ticks, err := strconv.ParseInt(fields[19], 10, 64)
	if err != nil {
		return false, began
	}
	all, _ := os.ReadFile(filepath.Join(procDir, "stat"))
	for l := range strings.Lines(string(all)) {
		if s, ok := strings.CutPrefix(l, "btime "); ok {
			if boot, err := strconv.ParseInt(strings.TrimSpace(s), 10, 64); err == nil {
				return false, time.Unix(boot, 0).Add(time.Duration(ticks) * 10 * time.Millisecond)
			}
		}
	}
	return false, began
}
