package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const downloadError = "ERROR: [trans] failed to download `a-1.0_1' package from `https://e.org/r': Connection refused\n"

// retryRun runs args with an xbps-install that fails with what fails
// lists, a run each, and then ends with 0. It gives the calls of
// xbps-install, the waits, standard error and the status.
func retryRun(t *testing.T, r string, fails []struct {
	stderr string
	rv     int
}, args ...string) ([]string, []time.Duration, string, int) {
	t.Helper()
	var waits []time.Duration
	old := sleep
	sleep = func(d time.Duration) { waits = append(waits, d) }
	t.Cleanup(func() { sleep = old })
	var calls []string
	var out, errb bytes.Buffer
	e := &env{stdin: strings.NewReader(""), stdout: &out, stderr: &errb, run: func(tool string, a []string, w io.Writer) int {
		if tool != "xbps-install" {
			return 0
		}
		calls = append(calls, strings.Join(a, " "))
		if n := len(calls) - 1; n < len(fails) {
			io.WriteString(w, fails[n].stderr)
			return fails[n].rv
		}
		return 0
	}}
	rv := dispatch(e, append([]string{"-r", r}, args...))
	return calls, waits, errb.String(), rv
}

type failure = struct {
	stderr string
	rv     int
}

func TestRetryDownload(t *testing.T) {
	two := []failure{{downloadError, 1}, {"ERROR: [trans] failed to download `a-1.0_1' signature from `https://e.org/r': timeout\n", 1}}
	for _, c := range []struct {
		name    string
		conf    string
		args    []string
		fails   []failure
		calls   int
		waits   []time.Duration
		rv      int
		says    string
		saysNot string
	}{
		{"none asked: one run", "", []string{"install", "a"}, two, 1, nil, 1, "", "trying again"},
		{"--retry 2: the third run ends it", "", []string{"--retry", "2", "install", "a"}, two, 3, []time.Duration{2 * time.Second, 4 * time.Second}, 0,
			"a download failed; trying again in 2s (1 of 2)", ""},
		{"--retry 1: not enough", "", []string{"install", "--retry=1", "a"}, two, 2, []time.Duration{2 * time.Second}, 1, "(1 of 1)", "(2 of"},
		{"the setting", "download-retries=3\n", []string{"-R", "/r", "upgrade", "--no-sync"}, two, 3, []time.Duration{2 * time.Second, 4 * time.Second}, 0, "(2 of 3)", ""},
		{"--retry 0 over the setting", "download-retries=3\n", []string{"--retry", "0", "install", "a"}, two, 1, nil, 1, "", "trying again"},
		// A download, then something else: what the first said is not
		// taken for the second.
		{"then another failure", "", []string{"--retry", "3", "install", "a"}, []failure{{downloadError, 1}, {"ERROR: a-1.0_1: broken\n", 19}}, 2,
			[]time.Duration{2 * time.Second}, 19, "(1 of 3)", "(2 of 3)"},
		// Not a download: run once, whatever is asked.
		{"another failure", "", []string{"--retry", "5", "install", "a"}, []failure{{"ERROR: a-1.0_1: broken, unresolvable shlib `libx.so'\n", 19}}, 1, nil, 19, "", "trying again"},
		{"a failure to unpack", "", []string{"--retry", "5", "install", "a"}, []failure{{"ERROR: a-1.0_1: [unpack] failed to extract file `./usr/bin/a': No space left on device\n", 28}}, 1, nil, 28, "", "trying again"},
	} {
		r := root(t)
		if c.conf != "" {
			os.MkdirAll(filepath.Join(r, "etc"), 0o755)
			os.WriteFile(filepath.Join(r, "etc/slxbps.conf"), []byte(c.conf), 0o644)
		}
		calls, waits, stderr, rv := retryRun(t, r, c.fails, append([]string{"--no-history", "-y"}, c.args...)...)
		if len(calls) != c.calls || !reflect.DeepEqual(waits, c.waits) || rv != c.rv || !strings.Contains(stderr, c.says) ||
			(c.saysNot != "" && strings.Contains(stderr, c.saysNot)) {
			t.Errorf("%s: status %d, %d runs %q, waits %v\n%s", c.name, rv, len(calls), calls, waits, stderr)
		}
		// Every run is the same, but for -y: the question was
		// answered, and is not asked again.
		noY := func(s string) string { return strings.Replace(" "+s+" ", " -y ", " ", 1) }
		for i := 1; i < len(calls); i++ {
			call := calls[i]
			if !strings.Contains(" "+call+" ", " -y ") || noY(call) != noY(calls[0]) {
				t.Errorf("%s: %q after %q", c.name, call, calls[0])
			}
		}
	}
	// A command that downloads nothing: told, not ignored.
	for _, args := range [][]string{{"--retry", "2", "update-repo"}, {"search", "--retry=1", "vim"}} {
		calls, _, stderr, rv := retryRun(t, root(t), nil, args...)
		if rv != exitUsage || len(calls) != 0 || !strings.Contains(stderr, "downloads no package: --retry is for check, downgrade, fetch, history, import, install, upgrade") {
			t.Errorf("%q: status %d, %q", args, rv, stderr)
		}
	}
	// The setting is for what downloads, and nothing else minds it.
	r := root(t)
	os.MkdirAll(filepath.Join(r, "etc"), 0o755)
	os.WriteFile(filepath.Join(r, "etc/slxbps.conf"), []byte("download-retries=3\n"), 0o644)
	if _, _, stderr, rv := retryRun(t, r, nil, "list-installed"); rv != 0 {
		t.Errorf("setting: status %d, %q", rv, stderr)
	}
	for _, bad := range []string{"-1", "11", "x", "+1", ""} {
		if _, _, stderr, rv := retryRun(t, root(t), nil, "--retry", bad, "install", "a"); rv != exitUsage || !strings.Contains(stderr, "--retry is a number from 0 to 10") {
			t.Errorf("--retry %q: status %d, %q", bad, rv, stderr)
		}
	}
}

func TestRetryWait(t *testing.T) {
	var got []time.Duration
	for try := 1; try <= 10; try++ {
		got = append(got, retryWait(try))
	}
	want := []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 32 * time.Second,
		time.Minute, time.Minute, time.Minute, time.Minute, time.Minute}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%v", got)
	}
}

// Without -y the tool asks, and the first run had the answer: a run
// tried again is not asked again, of an input read to its end.
func TestRetryAsksOnce(t *testing.T) {
	calls, _, _, rv := retryRun(t, root(t), []failure{{downloadError, 1}}, "--no-history", "--retry", "1", "install", "a")
	if rv != 0 || len(calls) != 2 || strings.Contains(" "+calls[0]+" ", " -y ") || !strings.HasPrefix(calls[1], "-y ") {
		t.Errorf("status %d, runs %q", rv, calls)
	}
}
