package main

import (
	"encoding/json"

	"github.com/sunlightlinux/slxbps/internal/history"
)

// --json gives the result of a listing as one JSON document on
// standard output, and nothing else there: the tables and sentences
// are for people and change; this is what a script reads. Field names
// are not renamed once released, new ones may be added.

// jsonOut writes v. A nil slice is written as an empty list.
func (e *env) jsonOut(v any) int {
	enc := json.NewEncoder(e.stdout)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		e.errorf("%v", err)
		return exitFailure
	}
	return exitOK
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

type jsonUpgrade struct {
	Name       string `json:"name"`
	Installed  string `json:"installed"` // empty when it is not
	New        string `json:"new"`
	Action     string `json:"action"`
	Repository string `json:"repository"`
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
	Removed    []jsonChange `json:"removed"`
	Marked     []jsonChange `json:"marked"`
}

type jsonOperation struct {
	ID       int          `json:"id"`
	Date     string       `json:"date"` // RFC 3339, UTC
	Type     string       `json:"type"`
	Status   int          `json:"status"`
	Command  []string     `json:"command"`
	Packages int          `json:"packages"`
	Changes  *jsonChanges `json:"changes"`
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
		c := history.Diff(prev, en.State)
		op.Changes = &jsonChanges{
			Installed: jsonChangeList(c.Installed), Upgraded: jsonChangeList(c.Upgraded),
			Downgraded: jsonChangeList(c.Downgraded), Removed: jsonChangeList(c.Removed),
			Marked: jsonChangeList(c.Marked),
		}
	}
	return op
}
