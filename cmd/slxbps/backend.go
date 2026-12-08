package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// toolPath finds an xbps-* tool: in SLXBPS_TOOLS when that is set, else
// beside this command, else in PATH. Beside this command comes before
// PATH so that an installed slxbps runs the tools it was installed
// with.
func toolPath(tool string) (string, error) {
	if dir := os.Getenv("SLXBPS_TOOLS"); dir != "" {
		return filepath.Join(dir, tool), nil
	}
	if exe, err := os.Executable(); err == nil {
		if real, err := filepath.EvalSymlinks(exe); err == nil {
			exe = real
		}
		p := filepath.Join(filepath.Dir(exe), tool)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p, nil
		}
	}
	return exec.LookPath(tool)
}

// runTool runs a tool with the terminal this command has, and returns
// its exit status: 128 plus the signal for one that a signal ended, as
// a shell reports it.
func runTool(tool string, args []string, out io.Writer) int {
	path, err := toolPath(tool)
	if err != nil {
		fmt.Fprintf(os.Stderr, "slxbps: cannot find %s: %v\n", tool, err)
		return 127
	}
	cmd := exec.Command(path, args...)
	cmd.Args[0] = tool
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	if out != nil {
		cmd.Stdout = out
	}
	cmd.Stderr = os.Stderr
	err = cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &ee):
		if ws, ok := ee.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			return 128 + int(ws.Signal())
		}
		return ee.ExitCode()
	default:
		fmt.Fprintf(os.Stderr, "slxbps: cannot run %s: %v\n", path, err)
		return 126
	}
}

// Which of the common options each tool takes.
var toolTakes = map[string]string{
	"xbps-install":     "rCcRdvyn",
	"xbps-remove":      "rCcdvyn",
	"xbps-query":       "rCcRdv",
	"xbps-pkgdb":       "rCdv",
	"xbps-reconfigure": "rCdv",
	"xbps-rindex":      "dv",
}

// toolArgs starts the arguments of a tool with the options this
// command was given that the tool takes, followed by more.
func (e *env) toolArgs(tool string, more ...string) []string {
	takes := toolTakes[tool]
	has := func(c byte) bool {
		for i := 0; i < len(takes); i++ {
			if takes[i] == c {
				return true
			}
		}
		return false
	}
	var args []string
	for _, f := range globalFlags {
		if f.short == 0 || !has(f.short) || !e.opts.has(f.long) {
			continue
		}
		switch {
		case f.arg == "":
			args = append(args, "-"+string(f.short))
		case f.long == "repository":
			for _, v := range e.opts[f.long] {
				args = append(args, "--repository="+v)
			}
		default:
			args = append(args, "-"+string(f.short), e.opts.last(f.long, ""))
		}
	}
	return append(args, more...)
}

// handle opens the configuration this command was pointed at, for what
// it reads itself: the package database, the directories.
func (e *env) handle() (*xbps.Handle, error) {
	h := &xbps.Handle{
		Rootdir:  e.opts.last("rootdir", ""),
		Confdir:  e.opts.last("config", ""),
		Cachedir: e.opts.last("cachedir", ""),
	}
	for _, r := range e.opts["repository"] {
		h.RepoStore(r)
	}
	if rv := h.Init(); rv != 0 {
		return nil, fmt.Errorf("cannot read the configuration: %s", xbps.Strerror(rv))
	}
	return h, nil
}
