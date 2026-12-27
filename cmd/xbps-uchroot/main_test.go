package main

import "testing"

// The child acts on what its parent wrote only when all of it is
// there: a parent that was killed before it wrote leaves an empty
// message, and the mounts would be made on "" + "/proc" and on the
// caller's destinations counted from /.
func TestParseHandoff(t *testing.T) {
	root, td, ok := parseHandoff(handoff("/a/b", "/a/b.XXXX"))
	if !ok || root != "/a/b" || td != "/a/b.XXXX" {
		t.Errorf("with -O: %q %q %v", root, td, ok)
	}
	root, td, ok = parseHandoff(handoff("/a/b", ""))
	if !ok || root != "/a/b" || td != "" {
		t.Errorf("without -O: %q %q %v", root, td, ok)
	}
	whole := handoff("/a/b", "/a/b.XXXX")
	for n := 0; n < len(whole); n++ {
		if root, td, ok := parseHandoff(whole[:n]); ok {
			t.Errorf("accepted %q as %q, %q", whole[:n], root, td)
		}
	}
	for _, msg := range []string{"", "\x00", "\x00\x00", "/\x00\x00", "a/b\x00\x00", "/a\x00rel\x00",
		"/a\x00\x00x", "/a\x00/t\x00\x00", "/a", "/a\x00/t"} {
		if _, _, ok := parseHandoff([]byte(msg)); ok {
			t.Errorf("accepted %q", msg)
		}
	}
}
