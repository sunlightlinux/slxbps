package main

import (
	"bufio"
	"os"
	"strings"
	"testing"
)

// (int)strtol(s, NULL, 0), as -j reads its argument.
func TestStrtol(t *testing.T) {
	for _, tc := range []struct {
		s    string
		want int
	}{
		{"4", 4}, {"0", 0}, {"", 0}, {"x", 0}, {"-3", -3}, {"+3", 3}, {" \t7", 7},
		{"4x", 4}, {"0x10", 16}, {"0X1f", 31}, {"010", 8}, {"08", 0}, {"0x", 0}, {"0xg", 0},
		{"1e3", 1}, {"- 1", 0},
		{"2147483647", 2147483647}, {"2147483648", -2147483648}, {"4294967297", 1},
		{"9223372036854775807", -1}, {"9223372036854775808", -1}, {"99999999999999999999999", -1},
		{"-9223372036854775808", 0}, {"-99999999999999999999999", 0},
	} {
		if got := strtol(tc.s); got != tc.want {
			t.Errorf("strtol(%q) = %d, want %d", tc.s, got, tc.want)
		}
	}
}

// fgets() with a buffer of 1024: a longer line comes in pieces, and a
// NUL byte ends what the caller sees of one.
func TestFgets(t *testing.T) {
	long := strings.Repeat("a", 1500)
	r := bufio.NewReader(strings.NewReader("one\n\n" + long + "\nx\x00y\nlast"))
	var got []string
	for {
		line, ok := fgets(r, 1024)
		if !ok {
			break
		}
		got = append(got, string(line))
	}
	want := []string{"one\n", "\n", long[:1023], long[1023:] + "\n", "x", "last"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestSnprintf(t *testing.T) {
	if got := snprintf("abcdef", 4); got != "abc" {
		t.Errorf("snprintf cut to %q", got)
	}
	if got := snprintf("abc", 4); got != "abc" {
		t.Errorf("snprintf cut to %q", got)
	}
}

// In a loop of dependencies every package fails once with the one that
// fails, and the log names what failed first.
func TestFailureInALoop(t *testing.T) {
	defer func(l string) { logDir = l }(logDir)
	logDir = t.TempDir()
	if err := os.Mkdir(logDir+"/deps", 0o755); err != nil {
		t.Fatal(err)
	}
	bad, one, two := &item{pkgn: "bad", status: xrun, xcode: 1}, &item{pkgn: "one"}, &item{pkgn: "two"}
	addDepn(one, bad)
	addDepn(one, two)
	addDepn(two, one)
	addDepn(two, two)
	start := nFinished
	processCompletion(bad)
	if n := nFinished - start; n != 3 {
		t.Errorf("%d packages finished, want 3", n)
	}
	for _, it := range []*item{one, two} {
		if it.status != xdone || it.xcode != 1 {
			t.Errorf("%s: status %v, code %d", it.pkgn, it.status, it.xcode)
		}
	}
	for name, want := range map[string]string{"one": "bad\n", "two": "one\n"} {
		if got, _ := os.ReadFile(logDir + "/deps/" + name + ".txt"); string(got) != want {
			t.Errorf("deps/%s.txt: %q, want %q", name, got, want)
		}
	}
}
