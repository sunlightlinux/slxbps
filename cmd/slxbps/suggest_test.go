package main

import (
	"bytes"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

func TestEditDistance(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"firefox", "firefox", 0},
		{"fierfox", "firefox", 1}, // two letters swapped
		{"firefx", "firefox", 1},
		{"firefoxx", "firefox", 1},
		{"firafox", "firefox", 1},
		{"", "abc", 3},
		{"abc", "", 3},
		{"ca", "abc", 3}, // the swap is of letters next to each other only
		{"kitten", "sitting", 3},
		{"înţeles", "inteles", 2}, // letters, not bytes
	} {
		if got := editDistance(c.a, c.b); got != c.want {
			t.Errorf("editDistance(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
	}
}

func TestSimilarNames(t *testing.T) {
	names := []string{"firefox", "firefox-esr", "firefox-i18n", "htop", "btop", "atop", "vim", "vi", "gvim", "neovim", "Thunar", "libreoffice"}
	for _, c := range []struct {
		name string
		want []string
	}{
		{"fierfox", []string{"firefox"}},
		{"firefx", []string{"firefox"}},
		{"htopp", []string{"htop", "atop", "btop"}}, // the closest first, then by name
		{"vim", []string{"gvim", "vi"}},             // itself is no suggestion
		{"thunar", []string{"Thunar"}},              // case does not count
		{"libreofice", []string{"libreoffice"}},
		{"libreofficeXYZ", []string{"libreoffice"}}, // three in a long name
		{"libreofXYZ", nil},                         // three in a shorter one
		{"vm", []string{"vi", "vim"}},
		{"qwerty", nil},
		{"x", nil},               // one edit from nothing: "vi" is two
		{"v€m", []string{"vim"}}, // a letter of three bytes: one edit
	} {
		if got := similarNames(c.name, names, 3); !slices.Equal(got, c.want) {
			t.Errorf("similarNames(%q) = %q, want %q", c.name, got, c.want)
		}
	}
	if got := similarNames("htopp", names, 1); !slices.Equal(got, []string{"htop"}) {
		t.Errorf("at most one: %q", got)
	}
	if got := orList([]string{"a", "b", "c"}); got != "a, b or c" {
		t.Errorf("orList: %q", got)
	}
}

// After a failure, the names that are no package get the ones they
// are close to: installed, or in the repositories too.
func TestDidYouMean(t *testing.T) {
	r := root(t, "firefox-1_1", "htop-3_1")
	repo := filepath.Join(t.TempDir(), "repo")
	// A virtual package is one: no name is meant instead of it.
	fixtureProvides = map[string][]string{"mpv-0.39_1": {"mpvx-0.39_1"}}
	defer func() { fixtureProvides = nil }()
	writeRepo(t, repo, "firefox-1_1", "firefox-esr-1_1", "firefly-1_1", "mpv-0.39_1", "htop-3_1")
	for _, c := range []struct {
		args string
		want string
	}{
		{"depends --tree mpvv", "slxbps: no package mpvv, installed or in the repositories\nslxbps: mpvv: did you mean mpv?\n"},
		// Installed only: mpv is not.
		{"why mpvv", "slxbps: mpvv is not installed\n"},
		{"why fierfox", "slxbps: fierfox is not installed\nslxbps: fierfox: did you mean firefox?\n"},
		// firefox-esr is too far.
		{"info --json firefo", "slxbps: no package firefo, installed or in the repositories\nslxbps: firefo: did you mean firefox or firefly?\n"},
		{"info --json qwerty", "slxbps: no package qwerty, installed or in the repositories\n"},
	} {
		_, stderr, rv := slx(t, &fake{}, append([]string{"-r", r, "-R", repo}, strings.Fields(c.args)...)...)
		if rv != int(syscall.ENOENT) || stderr != c.want {
			t.Errorf("%s: status %d\n got %q\nwant %q", c.args, rv, stderr, c.want)
		}
	}
	// install and remove: after the tool failed so; a pattern, a file
	// or a package that is there gets nothing.
	run := func(tool string, args []string, out io.Writer) int {
		if tool == "xbps-install" || tool == "xbps-remove" {
			return int(syscall.ENOENT)
		}
		return 0
	}
	for _, c := range []struct {
		args string
		want string
	}{
		{"-y install firefx mpv mpvx htop>=4", "slxbps: firefx: did you mean firefox or firefly?\n"},
		{"-y remove fierfox mpvv", "slxbps: fierfox: did you mean firefox?\n"},
	} {
		var out, errb bytes.Buffer
		e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: run}
		rv := dispatch(e, append([]string{"-r", r, "-R", repo, "--no-history"}, strings.Fields(c.args)...))
		if rv != int(syscall.ENOENT) || !strings.HasSuffix(errb.String(), c.want) || strings.Count(errb.String(), "did you mean") != 1 {
			t.Errorf("%s: status %d\n%s", c.args, rv, errb.String())
		}
	}
}

// A mistyped command, or option, that is as near to several gets them
// all, by name, and not the one that is registered first; two letters
// swapped are one mistake.
func TestSuggestNearest(t *testing.T) {
	was := commands
	defer func() { commands = was }()
	for range 2 {
		for s, want := range map[string][]string{
			"holp":     {"help", "hold"},
			"xdepends": {"depends", "rdepends"},
			"emport":   {"export", "import"},
			"hodl":     {"hold"},
			"isntall":  {"install"},
			"zzzz":     nil,
		} {
			if got := suggest(s); !slices.Equal(got, want) {
				t.Errorf("suggest(%q) = %q, want %q", s, got, want)
			}
		}
		commands = slices.Clone(commands)
		slices.Reverse(commands)
	}
	for _, flags := range [][]flag{{{long: "sort"}, {long: "size"}, {long: "last"}}, {{long: "last"}, {long: "size"}, {long: "sort"}}} {
		for name, want := range map[string]string{
			"sixe": "Did you mean \"--size\"?", "lsat": "Did you mean \"--last\"?", "sost": "Did you mean \"--sort\"?",
			"sirt": "Did you mean \"--sort\"?", "sizt": "Did you mean \"--size\"?", "sire": "Did you mean \"--size\"?",
			"sore": "Did you mean \"--sort\"?", "sote": "Did you mean one of: --size, --sort?", "sirz": "Did you mean one of: --size, --sort?",
		} {
			_, _, err := parse([]string{"--" + name}, flags, options{}, false)
			if err == nil || !strings.HasSuffix(err.Error(), "\n"+want) {
				t.Errorf("--%s: %v, want %s", name, err, want)
			}
		}
	}
}
