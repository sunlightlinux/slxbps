package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// xbps-pkgdb and xbps-reconfigure end with status 0 when they could not
// write the package database, on a full disk: the stand-in here does
// the same. That is a failure of the command, and what it noted to do
// later stays noted.
func TestDatabaseNotWritten(t *testing.T) {
	defer func(f func(*env, string, []string) int) { modeSet = f }(modeSet)
	modeSet = readMarks
	for _, c := range []struct{ line, says string }{
		{"hold a", "-m hold changed nothing for a: "},
		{"hold a b", "-m hold changed nothing for a: "}, // b is
		{"unhold a b", "-m unhold changed nothing for b: "},
		{"repolock a", "-m repolock changed nothing for a: "},
		{"repounlock b", "-m repounlock changed nothing for b: "},
		{"mark auto a", "-m auto changed nothing for a: "},
		{"mark manual b-1.0_1", "-m manual changed nothing for b-1.0_1: "},
		{"configure-pending", "still not configured: b\n"},
		{"configure-pending b", "still not configured: b\n"},
		{"hold b", ""}, {"unhold a", ""}, {"mark manual a", ""}, {"mark auto b", ""}, {"repolock b", ""},
		{"configure-pending a", ""}, {"configure-pending --ignore b", ""}, {"configure-pending -i b-1.0_1", ""},
	} {
		r := root(t, "a-1.0_1", "b-1.0_1 +auto")
		db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
		data, _ := os.ReadFile(db)
		at := strings.Index(string(data), "<key>b</key><dict>") + len("<key>b</key><dict>")
		b := strings.Replace(string(data[at:]), "<string>installed<", "<string>unpacked<", 1)
		os.WriteFile(db, []byte(string(data[:at])+"<key>hold</key><true/><key>repolock</key><true/>"+b), 0o644)
		_, stderr, rv := slx(t, &fake{}, append([]string{"-r", r}, strings.Fields(c.line)...)...)
		if c.says == "" && (rv != 0 || stderr != "") || c.says != "" && (rv != exitFailure || !strings.Contains(stderr, c.says) || !strings.Contains(stderr, db+" was not written")) {
			t.Errorf("%s: status %d, %q", c.line, rv, stderr)
		}
	}

	// The hold of upgrade --exclude, which is put on and not taken off.
	r := root(t, "a-1.0_1", "b-1.0_1")
	db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
	data, _ := os.ReadFile(db)
	var errb strings.Builder
	e := &env{stdin: strings.NewReader(""), stdout: io.Discard, stderr: &errb, run: func(tool string, args []string, _ io.Writer) int {
		if strings.Contains(strings.Join(args, " "), "-m hold") {
			os.WriteFile(db, []byte(strings.Replace(string(data), "<key>a</key><dict>", "<key>a</key><dict><key>hold</key><true/>", 1)), 0o644)
		}
		return 0
	}}
	rv := dispatch(e, []string{"-r", r, "-R", "/repo", "-y", "upgrade", "--exclude", "a"})
	if note, _ := os.ReadFile(filepath.Join(r, heldNotePath)); rv != exitFailure || string(note) != "a\n" || !strings.Contains(errb.String(), "these packages are still on hold, from an exclude: a") {
		t.Errorf("upgrade --exclude: status %d, noted %q\n%s", rv, note, errb.String())
	}
}
