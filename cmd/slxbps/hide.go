package main

import (
	"io"
	"net/url"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// A hiddenText is what is not to be seen of a URL that has a user or a
// password: all from "://" to the "@" of its host. The password alone is
// not looked for: one of a letter or two is in every other line.
type hiddenText struct{ scheme, text string }

// hidden are those texts of what a tool with these arguments may print:
// of the URLs of the arguments, of --repository and of xbps.d, which is
// read each time, as this command may have changed it. What cannot be
// read there the tool complains of. With --debug the tools name the
// repository that an installed package came from too, which need not be
// in xbps.d any more.
func (e *env) hidden(args []string) []hiddenText {
	h := &xbps.Handle{Quiet: true, Rootdir: e.opts.last("rootdir", ""), Confdir: e.opts.last("config", "")}
	if e.opts.has("ignore-conf-repos") {
		h.Flags |= xbps.FlagIgnoreConfRepos
	}
	h.Init()
	urls := slices.Concat(args, e.opts["repository"], h.Repositories)
	if e.opts.has("debug") {
		if db, err := plist.DictFromFile(filepath.Join(h.Metadir, xbps.PkgdbFile)); err == nil {
			for _, pkg := range db.All() {
				if d, ok := pkg.(*plist.Dict); ok {
					urls = append(urls, d.Str("repository"))
				}
			}
		}
	}
	var texts []hiddenText
	for _, u := range urls {
		for _, t := range userinfo(u) {
			if !slices.Contains(texts, t) {
				texts = append(texts, t)
			}
		}
	}
	return texts
}

// schemeRE finds the scheme that a text ends in: a letter, and letters,
// digits, "+", "-" and "." behind it. An option may be ahead of it,
// "--repository=" or "-R".
var schemeRE = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*$`)

// userinfo is what is hidden of a URL, by the rule of redact: as it is
// written, and with its %XX decoded when it has some. What has no scheme
// is no URL: the tools take it for a directory.
func userinfo(u string) []hiddenText {
	if len(u) > 2 && u[0] == '-' && u[1] != '-' {
		u = u[2:]
	}
	before, rest, ok := strings.Cut(u, "://")
	if !ok {
		return nil
	}
	host, _, _ := strings.Cut(rest, "/")
	at := strings.LastIndexByte(host, '@')
	if at <= 0 {
		return nil
	}
	scheme := schemeRE.FindString(before)
	if scheme == "" {
		return nil
	}
	texts := []hiddenText{{scheme, "://" + host[:at+1]}}
	if plain, err := url.PathUnescape(host[:at+1]); err == nil && plain != host[:at+1] {
		texts = append(texts, hiddenText{scheme, "://" + plain})
	}
	return texts
}

// runTool is the runTool of the tools this command runs: with "***" for
// the user and the password of a repository in what they show. They
// print the URLs as they are, as those of XBPS do. With none to hide the
// output does not pass through here.
func (e *env) runTool(tool string, args []string, out io.Writer) int {
	texts := e.hidden(args)
	if len(texts) == 0 {
		return runFiltered(tool, args, out, nil)
	}
	return runFiltered(tool, args, out, func(w io.Writer) (io.Writer, func()) {
		h := &hider{w: w, texts: texts}
		return h, h.flush
	})
}

// hide is what a tool wrote, read by this command and now to be shown,
// as runTool would have shown it.
func (e *env) hide(text string) string {
	var b strings.Builder
	h := &hider{w: &b, texts: e.hidden(nil)}
	io.WriteString(h, text)
	h.flush()
	return b.String()
}

// A hider passes on what is written to it with "://***@" for each of the
// texts. The end of a write that is the beginning of one, behind the
// scheme of its URL, waits for the next write, or for flush: less than
// the longest text. Anything else does not, a question without a line
// break at its end say, or a "Password:".
type hider struct {
	w     io.Writer
	texts []hiddenText
	last  string // the end of what was passed on, as it was written
	rest  string // what waits
}

func (h *hider) Write(p []byte) (int, error) {
	if err := h.pass(h.rest+string(p), false); err != nil {
		return 0, err
	}
	return len(p), nil
}

// flush writes what still waits: the output has ended.
func (h *hider) flush() { h.pass(h.rest, true) }

// pass writes s, but for an end that has to wait, unless it is the last.
func (h *hider) pass(s string, end bool) error {
	h.rest = ""
	// All before i is dealt with, what was passed on last time first.
	all, i := h.last+s, len(h.last)
	var b strings.Builder
	for i < len(all) {
		n := strings.IndexByte(all[i:], ':')
		if n < 0 {
			n = len(all) - i
		}
		b.WriteString(all[i : i+n])
		if i += n; i == len(all) {
			break
		}
		found, wait := "", false
		for _, t := range h.texts {
			if strings.HasPrefix(all[i:], t.text) {
				if len(t.text) > len(found) {
					found = t.text
				}
			} else if !end && strings.HasPrefix(t.text, all[i:]) && strings.HasSuffix(all[:i], t.scheme) {
				wait = true
			}
		}
		if wait {
			h.rest = all[i:]
			break
		}
		if found == "" {
			b.WriteByte(':')
			i++
		} else {
			b.WriteString("://***@")
			i += len(found)
		}
	}
	keep := 0
	for _, t := range h.texts {
		keep = max(keep, len(t.scheme))
	}
	h.last = all[max(0, i-keep):i]
	if b.Len() == 0 {
		return nil
	}
	_, err := io.WriteString(h.w, b.String())
	return err
}
