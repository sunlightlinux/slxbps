package main

import (
	"bytes"
	"fmt"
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

// runName begins the name of what this run makes and removes at its end:
// prefix, the process id and "-", and then, each with a "-", when this
// process began and which boot of the system this is. The id alone may
// be that of another process by the time somebody finds the name. Where
// /proc does not say, the name has the id only.
func runName(prefix string) string {
	name := fmt.Sprintf("%s%d-", prefix, os.Getpid())
	start, boot := processStart(os.Getpid()), bootID()
	if !procIsOurs() || start == "" || boot == "" {
		return name
	}
	return name + start + "-" + boot + "-"
}

// runGone says whether the run is over that made the name, one of
// runName with more behind it: its process is gone, or has left its
// number to another one, or was of another boot. The time of day, which
// may be set, is asked nothing.
func runGone(name, prefix string) bool {
	pid, ok := pidOfName(name, prefix)
	if !ok {
		return false
	}
	if processGone(pid) {
		return true
	}
	// (The id, the two, and the end that made the name a new one.)
	parts := strings.Split(strings.TrimPrefix(name, prefix), "-")
	if len(parts) != 4 {
		return false
	}
	if boot := bootID(); boot != "" && boot != parts[2] {
		return true
	}
	start := processStart(pid)
	return procIsOurs() && start != "" && start != parts[1]
}

// processStart is when process pid began, in ticks since the system was
// booted, or "" when /proc does not say.
func processStart(pid int) string {
	b, _ := os.ReadFile(filepath.Join(procDir, strconv.Itoa(pid), "stat"))
	// The second field is the name of the program in parentheses, with
	// anything in it; the 22nd is the time.
	f := strings.Fields(string(b[bytes.LastIndexByte(b, ')')+1:]))
	if len(f) < 20 {
		return ""
	}
	return f[19]
}

// bootID is what the kernel calls this boot of the system, the
// beginning of it, or "" when /proc does not say.
func bootID() string {
	b, _ := os.ReadFile(filepath.Join(procDir, "sys/kernel/random/boot_id"))
	id := strings.ReplaceAll(strings.TrimSpace(string(b)), "-", "")
	return id[:min(len(id), 16)]
}

// procIsOurs says whether /proc is mounted and is that of the namespace
// this process is in.
func procIsOurs() bool {
	self, err := os.Readlink(filepath.Join(procDir, "self"))
	return err == nil && self == strconv.Itoa(os.Getpid())
}

// processGone says whether there is no process pid any more. It looks in
// /proc and signals nothing, not with signal 0 either: a number that was
// read from somewhere is not to reach kill(2). Where /proc cannot tell,
// nothing is gone: when it is not mounted, is that of another namespace,
// or hides the processes of other users.
func processGone(pid int) bool {
	if !procIsOurs() {
		return false
	}
	if _, err := os.Stat(filepath.Join(procDir, "1")); err != nil {
		return false
	}
	_, err := os.Stat(filepath.Join(procDir, strconv.Itoa(pid)))
	return os.IsNotExist(err)
}
