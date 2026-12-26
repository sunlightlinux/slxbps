package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// noticeDir holds what is said before a package is installed: a file
// a package, named as the package, put there by another package. A
// distribution says through it what the package it names is to its
// system; Sunlight's slinit-services says so of runit-void, an init
// that Sunlight does not boot with.
const noticeDir = "usr/share/slxbps/notices"

// maxNotice is how much of a notice is read and shown: it is a few
// lines, and what is larger is something else.
const maxNotice = 16 << 10

// noticesUnder lists the packages with a notice in the system at root.
func noticesUnder(root string) map[string]bool {
	ents, err := os.ReadDir(filepath.Join(root, noticeDir))
	if err != nil {
		return nil
	}
	have := map[string]bool{}
	for _, d := range ents {
		if d.Type().IsRegular() {
			have[d.Name()] = true
		}
	}
	return have
}

// notices says, of the packages that the lines of a dry run of
// xbps-install would install anew, what their notices say. A package
// already installed has heard it: an update says nothing.
func notices(e *env, root string, lines [][]string) []string {
	have := noticesUnder(root)
	var said []string
	for _, f := range lines {
		if f[1] != "install" {
			continue
		}
		name, ok := xbps.PkgName(f[0])
		if !ok || !have[name] {
			continue
		}
		path := filepath.Join(root, noticeDir, name)
		b, err := readStart(path, maxNotice+1)
		if err != nil {
			e.errorf("%v", err)
			continue
		}
		cut := len(b) > maxNotice
		if cut {
			b = b[:bytes.LastIndexByte(b[:maxNotice], '\n')+1]
		}
		// Indented, but for the empty lines: no space ends a line.
		var text strings.Builder
		text.WriteString("Notice for " + name + ":")
		for _, l := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
			text.WriteString("\n")
			if l = plain(strings.TrimSuffix(l, "\r")); l != "" {
				text.WriteString("  " + l)
			}
		}
		if cut {
			text.WriteString("\n  (cut here: the rest is in " + path + ")")
		}
		said = append(said, text.String())
	}
	return said
}

// readStart reads a file, but no more than its first n bytes.
func readStart(path string, n int64) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, n))
}

// showNotices says the notices of what a run of xbps-install with args
// installs, before it runs and asks. It costs a dry run, and only where
// the system has a notice at all.
//
// A dry run fetches no index: with -S in args, what it plans is planned
// from the indexes as they were. A package new to the repositories
// since is installed without its notice.
func showNotices(e *env, args []string) {
	h, err := e.handle()
	if err != nil {
		return
	}
	if len(noticesUnder(h.Rootdir)) == 0 {
		return
	}
	dry := []string{"-n"}
	for i, a := range args {
		if a == "--" {
			dry = append(dry, args[i:]...)
			break
		}
		if a != "-S" {
			dry = append(dry, a)
		}
	}
	out, rv := e.capture("xbps-install", dry)
	if rv != 0 {
		// The run says why, itself.
		return
	}
	lines, _ := planLines(out)
	for _, n := range notices(e, h.Rootdir, lines) {
		e.printf("%s\n\n", n)
	}
}
