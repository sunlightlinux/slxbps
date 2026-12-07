package cpath

import "testing"

// Expected values are what upstream's normpath() and relpath() return,
// worked out from the C source; the odd ones are upstream's.
func TestNormpath(t *testing.T) {
	for _, c := range [][2]string{
		{"/usr/bin/sh", "/usr/bin/sh"},
		{"//usr/bin/sh", "/usr/bin/sh"},
		{"///usr/bin/sh", "//usr/bin/sh"},
		{"/usr//bin", "/usr/bin"},
		{"/usr/./bin", "/usr/bin"},
		{"/usr/bin/.", "/usr/bin"},
		{"/usr/bin/", "/usr/bin"},
		{"/usr/lib/../bin/sh", "/usr/bin/sh"},
		{"/usr/lib/..", "/usr"},
		{"/../x", "/x"},
		{"/a/b/../../c", "/c"},
	} {
		if got := Norm(c[0]); got != c[1] {
			t.Errorf("Norm(%q) = %q, want %q", c[0], got, c[1])
		}
	}
}

func TestRelpath(t *testing.T) {
	for _, c := range [][3]string{
		{"/usr/bin/sh", "/usr/bin/dash", "dash"},
		{"/usr/share/man/man1/sh.1", "/usr/share/man/man1/dash.1", "dash.1"},
		{"/usr/bin/java", "/usr/lib/jvm/bin/java", "../lib/jvm/bin/java"},
		{"/etc/alt", "/usr/bin/x", "../usr/bin/x"},
		{"/a/b/c/d", "/x", "../../../x"},
		// the common part ends inside the last component
		{"/usr/bin/sh", "/usr/bin/sh", "sh"},
		{"/usr/bin/shx", "/usr/bin/sh", "sh"},
	} {
		if got := Rel(c[0], c[1]); got != c[2] {
			t.Errorf("Rel(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

// Expected values are glibc's dirname(3).
func TestDirname(t *testing.T) {
	for _, c := range [][2]string{
		{"/usr/bin/dash", "/usr/bin"},
		{"/usr/bin/", "/usr"},
		{"/usr//bin", "/usr"},
		{"/usr", "/"},
		{"/", "/"},
		{"//", "/"},
		{"dash", "."},
		{"bin/dash", "bin"},
		{"", "."},
	} {
		if got := Dirname(c[0]); got != c[1] {
			t.Errorf("Dirname(%q) = %q, want %q", c[0], got, c[1])
		}
	}
}
