package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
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

// processGone says whether there is no process pid any more. It looks in
// /proc and signals nothing, not with signal 0 either: a number that was
// read from somewhere is not to reach kill(2). Where /proc cannot tell,
// nothing is gone: when it is not mounted, is that of another namespace,
// or hides the processes of other users.
func processGone(pid int) bool {
	self, err := os.Readlink(filepath.Join(procDir, "self"))
	if err != nil || self != strconv.Itoa(os.Getpid()) {
		return false
	}
	if _, err := os.Stat(filepath.Join(procDir, "1")); err != nil {
		return false
	}
	_, err = os.Stat(filepath.Join(procDir, strconv.Itoa(pid)))
	return os.IsNotExist(err)
}
