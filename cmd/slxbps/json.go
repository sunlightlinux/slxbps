package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/sunlightlinux/slxbps/internal/history"
	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// --json gives the result of a listing as one JSON document on
// standard output, and nothing else there: the tables and sentences
// are for people and change; this is what a script reads. Field names
// are not renamed once released, new ones may be added.

// jsonOut writes v. A nil slice is written as an empty list.
func (e *env) jsonOut(v any) int {
	enc := json.NewEncoder(noControls{e.stdout})
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		if errors.Is(err, syscall.EPIPE) {
			pipeBroken()
		}
		e.errorf("%v", err)
		return exitFailure
	}
	return exitOK
}

// noControls writes JSON with DEL and the C1 characters as \uXXXX, which
// encoding/json leaves as they are: a terminal takes U+009B for the
// start of a command. The text says the same; in it these are only
// found in strings.
type noControls struct{ w io.Writer }

func (n noControls) Write(b []byte) (int, error) {
	control := func(r rune) bool { return r >= 0x7f && r <= 0x9f }
	if bytes.IndexFunc(b, control) < 0 {
		return n.w.Write(b)
	}
	var out []byte
	for _, r := range string(b) {
		if control(r) {
			out = fmt.Appendf(out, `\u%04x`, r)
		} else {
			out = utf8.AppendRune(out, r)
		}
	}
	if _, err := n.w.Write(out); err != nil {
		return 0, err
	}
	return len(b), nil
}

type jsonPkg struct {
	Name      string `json:"name"`
	Version   string `json:"version"`
	Pkgver    string `json:"pkgver"`
	State     string `json:"state"`
	Automatic bool   `json:"automatic"`
	Hold      bool   `json:"hold"`
	Repolock  bool   `json:"repolock"`
}

// jsonInstallInfo is a package of list-installed --install-info.
type jsonInstallInfo struct {
	jsonPkg
	InstallDate string `json:"install_date"` // empty when the database has none
	Repository  string `json:"repository"`   // the same
}

// jsonFound is a package of search and of list-available: a line of
// xbps-query -s.
type jsonFound struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	Pkgver      string `json:"pkgver"`
	Installed   bool   `json:"installed"` // at this version
	Description string `json:"description"`
	// With list-available --long, what the index says besides.
	Homepage  string `json:"homepage,omitempty"`
	Changelog string `json:"changelog,omitempty"`
}

// parseFound reads the lines xbps-query -s prints, "[*] pkgver
// description" with "[-]" for what is not installed at that version.
// A line that is not one of those is left out.
func parseFound(out string) []jsonFound {
	list := []jsonFound{}
	seen := map[string]bool{}
	for _, l := range strings.Split(out, "\n") {
		if len(l) < 5 || (l[:4] != "[*] " && l[:4] != "[-] ") {
			continue
		}
		pkgver, desc, _ := strings.Cut(l[4:], " ")
		name, ok := xbps.PkgName(pkgver)
		// The same version in two repositories is listed once.
		if !ok || seen[pkgver] {
			continue
		}
		seen[pkgver] = true
		list = append(list, jsonFound{
			Name: name, Version: strings.TrimPrefix(pkgver, name+"-"), Pkgver: pkgver,
			Installed: l[1] == '*', Description: strings.TrimSpace(desc),
		})
	}
	return list
}

type jsonUpgrade struct {
	Name       string `json:"name"`
	Installed  string `json:"installed"` // empty when it is not
	New        string `json:"new"`
	Action     string `json:"action"`
	Repository string `json:"repository"`
	// The sizes the tool gives for the new package, in bytes: what
	// is fetched (0 from a local repository, or when it is in the
	// cache) and what it takes installed.
	DownloadSize  int64 `json:"download_size"`
	InstalledSize int64 `json:"installed_size"`
	// With list-upgrades --long, what the index says of the new
	// package: what it is, its homepage, and where its changes are
	// told; each left out when the package has none.
	ShortDesc string `json:"short_desc,omitempty"`
	Homepage  string `json:"homepage,omitempty"`
	Changelog string `json:"changelog,omitempty"`
	// With list-upgrades --install-info, the package installed as
	// list-installed --install-info has it; left out for one that
	// is not installed.
	InstallInfo *jsonInstallInfo `json:"install_info,omitempty"`
}

type jsonRepo struct {
	Name    string `json:"name"`
	URL     string `json:"url"`
	Enabled bool   `json:"enabled"`
	// Order is the place among the enabled ones, from 1; 0 for a
	// disabled one.
	Order int    `json:"order"`
	File  string `json:"file"`
	// Managed is false for a repository of a file that include= brings
	// in, which the repository commands do not change.
	Managed bool `json:"managed"`
}

type jsonChange struct {
	Name string `json:"name"`
	Old  string `json:"old,omitempty"`
	New  string `json:"new,omitempty"`
}

type jsonChanges struct {
	Installed  []jsonChange `json:"installed"`
	Upgraded   []jsonChange `json:"upgraded"`
	Downgraded []jsonChange `json:"downgraded"`
	Rebuilt    []jsonChange `json:"rebuilt"`
	Removed    []jsonChange `json:"removed"`
	Configured []jsonChange `json:"configured"`
	Marked     []jsonChange `json:"marked"`
}

func toJSONChanges(c *history.Changes) jsonChanges {
	return jsonChanges{
		Installed: jsonChangeList(c.Installed), Upgraded: jsonChangeList(c.Upgraded),
		Downgraded: jsonChangeList(c.Downgraded), Rebuilt: jsonChangeList(c.Rebuilt),
		Removed: jsonChangeList(c.Removed), Configured: jsonChangeList(c.Configured),
		Marked: jsonChangeList(c.Marked),
	}
}

type jsonOperation struct {
	ID       int          `json:"id"`
	Date     string       `json:"date"` // RFC 3339, UTC
	Type     string       `json:"type"`
	Status   int          `json:"status"`
	Command  []string     `json:"command"`
	Packages int          `json:"packages"`
	Changes  *jsonChanges `json:"changes"`
	// Repositories is there for an update of them only.
	Repositories []jsonRepoUpdate `json:"repositories,omitempty"`
}

// jsonRepoUpdate is a repository whose index an update-repo changed;
// the counts are null where they are not known.
type jsonRepoUpdate struct {
	Repository string `json:"repository"`
	Before     string `json:"before"` // SHA-256, empty where there was no index
	After      string `json:"after"`
	Packages   *int   `json:"packages"`
	New        *int   `json:"new"`
	Updated    *int   `json:"updated"`
	Gone       *int   `json:"gone"`
}

type jsonWhy struct {
	Pkgver    string     `json:"pkgver"`
	Requested bool       `json:"requested"`
	NeededBy  [][]string `json:"needed_by"`
}

func jsonChangeList(cs []history.Change) []jsonChange {
	out := []jsonChange{}
	for _, c := range cs {
		out = append(out, jsonChange{c.Name, c.Old, c.New})
	}
	return out
}

// jsonOp describes an entry; known says whether prev is the state
// before it. For the oldest entry of a record nothing is before it,
// and what it changed is not known: changes is null.
func jsonOp(en *history.Entry, prev history.State, known bool) jsonOperation {
	cmd := en.Command
	if cmd == nil {
		cmd = []string{}
	}
	op := jsonOperation{
		ID: en.ID, Date: en.Date.UTC().Format("2006-01-02T15:04:05Z"), Type: en.Type, Status: en.Status,
		Command: cmd, Packages: len(en.State),
	}
	if known {
		c := toJSONChanges(history.Diff(prev, en.State))
		op.Changes = &c
	}
	for _, u := range en.Repos {
		j := jsonRepoUpdate{Repository: u.URL, Before: u.Before, After: u.After}
		if u.Packages >= 0 {
			j.Packages = &u.Packages
		}
		if u.Compared {
			j.New, j.Updated, j.Gone = &u.New, &u.Updated, &u.Gone
		}
		op.Repositories = append(op.Repositories, j)
	}
	return op
}

// jsonInfo is one package of "info": where the record is from and
// the record itself, with the names XBPS gives its properties.
type jsonInfo struct {
	Pkgver     string         `json:"pkgver"`
	Source     string         `json:"source"` // "installed" or "repository"
	Properties map[string]any `json:"properties"`
}

// jsonValue turns a property into what encoding/json writes: a
// dictionary becomes an object, whose keys are written sorted, and
// data base64.
func jsonValue(o plist.Object) any {
	switch v := o.(type) {
	case plist.String:
		return string(v)
	case plist.Bool:
		return bool(v)
	case plist.Number:
		if v.Unsigned {
			return v.U
		}
		return v.S
	case plist.Data:
		return base64.StdEncoding.EncodeToString(v)
	case *plist.Array:
		list := make([]any, 0, v.Len())
		for _, it := range v.Items() {
			list = append(list, jsonValue(it))
		}
		return list
	case *plist.Dict:
		m := make(map[string]any, v.Len())
		for _, k := range v.Keys() {
			m[k] = jsonValue(v.Get(k))
		}
		return m
	}
	return nil
}

// jsonInfoOf finds the records of the packages named: the installed
// one, or the one of the repositories when it is not installed or
// --available is given. One that is nowhere is said, and is the status;
// the list, nil when nothing could be looked for, has the others.
func jsonInfoOf(e *env, pkgs []string) ([]jsonInfo, int) {
	h, err := e.handle()
	if err != nil {
		e.errorf("%v", err)
		return nil, exitFailure
	}
	list := []jsonInfo{}
	status := exitOK
	for _, pkg := range pkgs {
		d, installed, _ := e.packageOf(h, pkg)
		if d == nil {
			status = e.noPackage(pkg)
			continue
		}
		source := "repository"
		if installed {
			source = "installed"
		}
		props := jsonValue(d).(map[string]any)
		if repo, ok := props["repository"].(string); ok {
			props["repository"] = redactURL(repo)
		}
		// Where it comes from is the file, not the repository made
		// of it for this run.
		if file := e.fromFile[pkg]; file != "" {
			source = "file"
			props["repository"] = file
		}
		if want := strings.Join(e.opts["property"], ","); e.opts.has("property") {
			// Those named, where the package has them.
			only := map[string]any{}
			for _, k := range strings.Split(want, ",") {
				if v, ok := props[k]; ok {
					only[k] = v
				}
			}
			props = only
		}
		list = append(list, jsonInfo{Pkgver: d.Str("pkgver"), Source: source, Properties: props})
	}
	return list, status
}

func jsonInfoRun(e *env, pkgs []string) int {
	list, status := jsonInfoOf(e, pkgs)
	if list == nil {
		return status
	}
	return e.jsonFound(list, status)
}

// jsonFound writes the document of a command that was given several
// names: what it has of those that are something, an empty list for none.
// The others were said on standard error, and are the status.
func (e *env) jsonFound(list any, status int) int {
	if rv := e.jsonOut(list); rv != exitOK {
		return rv
	}
	return status
}
