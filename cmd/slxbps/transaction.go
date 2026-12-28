package main

import (
	"cmp"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// installWithSelfUpdate runs xbps-install, and when it stops because
// the xbps package itself has an update (it refuses everything else
// until that is installed, with EBUSY), installs that update and runs
// it again. before, when there is one, is called with the arguments of
// each run that may change packages, ahead of it.
func installWithSelfUpdate(e *env, args []string, before func(args []string)) int {
	if before == nil {
		before = func([]string) {}
	}
	args, rv := safeToInstall(e, args)
	// A dry run of it that ended so says the run would: the xbps
	// package is then gone to straight, not after a run that says
	// so and stops.
	busy := rv == int(syscall.EBUSY)
	if rv != exitOK && !busy {
		return rv
	}
	if !busy || downloadOnly(args) {
		before(args)
		rv = runChange(e, "xbps-install", args)
		if rv != int(syscall.EBUSY) || e.opts.has("dry-run") {
			return rv
		}
	}
	// A run that only downloads is not stopped for the xbps package:
	// that status is then a download that failed, and nothing is to
	// be installed, the xbps package least of all.
	if downloadOnly(args) {
		return rv
	}
	// On hold, the xbps package is not updated, and XBPS does nothing
	// else until it is.
	if cur, _, err := e.snapshot(); err == nil && cur["xbps"].Hold {
		e.errorf("the xbps package has an update, which XBPS wants installed before anything else, and it is on hold or excluded: nothing was upgraded\n\"slxbps unhold xbps\", or an upgrade without --exclude xbps, or without it in the exclude of /etc/slxbps.conf, lets it through.")
		return rv
	}
	// The tool ends with that status for other things too, a
	// signature that cannot be fetched among them: when the xbps
	// package has no update, what it said stands.
	// (What the question itself has to say, "is up to date" among
	// it, is not shown.)
	probe := append(selfUpdateArgs(e, args), "-n", "xbps")
	var out both
	// Ended by a signal it has no answer, and nothing more is run.
	if prv := e.run("xbps-install", probe, &out); prv > 128 || stopped() != nil {
		return cmp.Or(stoppedStatus(), prv)
	}
	has := false
	for _, l := range strings.Split(out.String(), "\n") {
		if f := strings.Fields(l); len(f) >= 2 && f[1] == "update" {
			if name, _ := xbps.PkgName(f[0]); name == "xbps" {
				has = true
			}
		}
	}
	if !has {
		// The dry run's word was not shown: the run says it.
		if busy {
			before(args)
			return runChange(e, "xbps-install", args)
		}
		return rv
	}
	e.printf("\nThe xbps package is updated first, then the rest.\n\n")
	self := append(selfUpdateArgs(e, args), "xbps")
	// A dry run that stops for xbps once more is not the last word:
	// the run says why it stops.
	if self, rv = safeToInstall(e, self); rv != exitOK && rv != int(syscall.EBUSY) {
		return rv
	}
	before(self)
	if rv := runTransaction(e, "xbps-install", self); rv != 0 {
		return rv
	}
	if args, rv = safeToInstall(e, args); rv != exitOK && rv != int(syscall.EBUSY) {
		return rv
	}
	before(args)
	return runTransaction(e, "xbps-install", args)
}

// installRepacking is installWithSelfUpdate, with a package file made
// first, when repacking, of each version that is to go. Which those are
// is told by a dry run, and a dry run fetches no index: args have no -S
// then, and with syncFirst the indexes are fetched by a run of their
// own ahead of it.
func installRepacking(e *env, args []string, repacking, syncFirst bool) int {
	if syncFirst {
		if rv := e.fetchIndexes(nil); rv != 0 {
			return rv
		}
	}
	var before func([]string)
	if repacking {
		before = func(args []string) { repackBefore(e, "xbps-install", args) }
	}
	return installWithSelfUpdate(e, args, before)
}

// downloadOnly says whether the arguments of xbps-install have the
// option to download and install nothing.
func downloadOnly(args []string) bool {
	return slices.Contains(toolOptions(args), "-D")
}

// runChange runs a tool that installs or removes packages. In a dry
// run the tool prints a line a package, for a program to read; what
// it would do is shown here as "list-upgrades" shows it, with what is
// to be downloaded and what the disk gains or loses. Whatever else
// the tool printed is passed on first.
//
// more are lines said of the plan after its sum.
//
// What xbps-install would install anew that has a notice (see
// showNotices) is said too: in a dry run after the plan, otherwise
// before the tool runs and asks.
func runChange(e *env, tool string, args []string, more ...string) int {
	if !e.opts.has("dry-run") {
		if tool == "xbps-install" && !downloadOnly(args) {
			showNotices(e, args)
		}
		return runTransaction(e, tool, args)
	}
	out, rv := e.capture(tool, args)
	lines, rest := planLines(out)
	for _, l := range rest {
		e.sayf("%s\n", e.hide(l))
	}
	if len(lines) == 0 {
		return rv
	}
	rows, _, sum, prv := plan(e, lines, downloadOnly(args))
	if prv != exitOK {
		return prv
	}
	e.table(planHeader, rows)
	e.printf("\n%s\n", sum)
	for _, l := range more {
		e.sayf("%s\n", l)
	}
	if tool == "xbps-install" && !downloadOnly(args) {
		if h, err := e.handle(); err == nil {
			for _, n := range notices(e, h.Rootdir, lines) {
				e.sayf("\n%s\n", n)
			}
		}
	}
	e.printf("Nothing was changed: this was a dry run.\n")
	return rv
}

// runTransaction runs a tool that installs or removes packages, as
// e.run does, and then says more of what XBPS said too briefly.
//
// "the RSA signature is not valid!" of a package that was in the cache
// is most often not an attack: a copy of the same version from another
// repository (Void's, from before the repository in use had a build of
// its own) is checked against the key of the one in use. XBPS removed
// that file; the others like it wait in the cache.
func runTransaction(e *env, tool string, args []string) int {
	retries := e.downloadRetries()
	var w teeErr
	rv := e.run(tool, args, &w)
	// XBPS downloads every package of a transaction, and checks it,
	// before it unpacks one: a run that a download stopped changed
	// nothing, and is run again. What was downloaded whole stays in
	// the cache and is not fetched again. The question was answered
	// yes, or there would have been no download: it is not asked again,
	// of a standard input the first run may have read to its end.
	for try := 1; rv != 0 && try <= retries && downloadFailed(w.String()) && stopped() == nil; try++ {
		wait := retryWait(try)
		e.errorf("a download failed; trying again in %s (%d of %d)", wait, try, retries)
		sleep(wait)
		w = teeErr{}
		if try == 1 && !slices.Contains(args, "-y") {
			args = append([]string{"-y"}, args...)
		}
		rv = e.run(tool, args, &w)
	}
	if rv == 0 {
		return rv
	}
	e.saysNeeded(w.String())
	var bad []string
	for _, l := range toolErrors(w.String()) {
		if pkgver, ok := strings.CutSuffix(l, ": the RSA signature is not valid!"); ok {
			bad = append(bad, pkgver)
		}
	}
	var noKey []string
	bad, noKey = keyNotAccepted(e, bad)
	for _, uri := range noKey {
		e.errorf("the key of %s was not accepted on this system, so that no package of it can be verified, and XBPS\n"+
			"removed what it had downloaded. \"slxbps update-repo\" shows the key and asks (--yes does not answer\n"+
			"that): accept it if it is the one the repository gives, and run this again.", redactURL(uri))
	}
	if len(bad) > 0 {
		e.errorf("the signature of %s did not verify with the key of its repository, and XBPS removed the file.\n"+
			"Most often the cache had a copy of the same version from another repository (Void's, from before\n"+
			"the repository in use had a build of its own): \"slxbps delete-cache\" removes such copies. Run this\n"+
			"again, and it is downloaded anew; if a new download fails the same way, the repository's package\n"+
			"or its signature is wrong: do not install it.", strings.Join(bad, ", "))
	}
	return rv
}

// keyNotAccepted takes, out of the packages whose signature XBPS says is
// not valid, those there was no key to check with: every remote
// repository that has the package at that version declares a key of which
// this system has no file. It gives back the others, and those
// repositories.
func keyNotAccepted(e *env, pkgvers []string) (others, repos []string) {
	// With --memory-sync, to look would be to fetch the indexes again.
	if len(pkgvers) == 0 || e.opts.has("memory-sync") {
		return pkgvers, nil
	}
	h, err := e.handle()
	if err != nil {
		return pkgvers, nil
	}
	h = e.repositories(h)
	for _, pkgver := range pkgvers {
		name, _ := xbps.PkgName(pkgver)
		var without []string
		all := true
		h.RpoolForeach(func(r *xbps.Repo, _ *bool) int {
			if d := r.Idx.GetDict(name); d == nil || d.Str("pkgver") != pkgver || !xbps.IsRemote(r.URI) {
				return 0
			}
			declared, _ := r.Idxmeta.Get("public-key").(plist.Data)
			fp := xbps.Pubkey2fp(declared)
			_, err := os.Lstat(filepath.Join(h.Metadir, "keys", fp+".plist"))
			if fp == "" || !os.IsNotExist(err) {
				all = false
			} else {
				without = append(without, r.URI)
			}
			return 0
		})
		if !all || len(without) == 0 {
			others = append(others, pkgver)
			continue
		}
		for _, uri := range without {
			if !slices.Contains(repos, uri) {
				repos = append(repos, uri)
			}
		}
	}
	return others, repos
}

// selfUpdateArgs starts the arguments of the run that updates the
// xbps package ahead of a run with args: what that run was told about
// how packages are installed holds for this one.
func selfUpdateArgs(e *env, args []string) []string {
	self := e.toolArgs("xbps-install", "-u")
	for _, a := range toolOptions(args) {
		switch a {
		case "-I", "-U", "--staging", "--reproducible":
			self = append(self, a)
		}
	}
	return self
}

// sleep waits; tests replace it.
var sleep = time.Sleep

// retryWait is how long the try-th try again waits: 2 s, doubled each
// time, at most a minute.
func retryWait(try int) time.Duration {
	if try > 5 {
		return time.Minute
	}
	return min(time.Minute, 2*time.Second<<(try-1))
}

// toolErrors are the errors among the lines of a tool, without the
// "ERROR: " that both the C tools and those of slxbps begin each with. It
// is at the start of a line, or behind what leaves the line open: the
// progress of a download, which ends in a carriage return, and a
// question, the answer to which is not in what the tool wrote. With a
// filter the text has the standard output too, and always what the
// scripts of packages write: a line in the middle of theirs that says
// "ERROR: " is not taken, but one that is made to look like the tool's
// cannot be told from it.
func toolErrors(text string) []string {
	var errs []string
	for _, l := range strings.Split(text, "\n") {
		l = l[strings.LastIndexByte(l, '\r')+1:]
		if i := strings.LastIndex(l, "[Y/n] "); i >= 0 {
			l = l[i+len("[Y/n] "):]
		}
		if l, ok := strings.CutPrefix(l, "ERROR: "); ok {
			errs = append(errs, l)
		}
	}
	return errs
}

// downloadFailed says whether what a tool wrote on standard error has
// a package or its signature that could not be downloaded:
// "[trans] failed to download `foo-1.0_1' package from `URL': ...".
func downloadFailed(stderr string) bool {
	for _, l := range toolErrors(stderr) {
		if strings.HasPrefix(l, "[trans] failed to download `") {
			return true
		}
	}
	return false
}

// downloadRetries is how many times a run a download stopped is run
// again: --retry, else the setting download-retries. Settings that
// cannot be read are said by what reads them first; here they are
// none.
func (e *env) downloadRetries() int {
	if e.opts.has("retry") {
		n, _ := strconv.Atoi(e.opts.last("retry", ""))
		return n
	}
	s, err := e.settingsQuiet()
	if err != nil {
		return 0
	}
	return s.DownloadRetries
}
