package xbps

import (
	"syscall"
	"testing"
)

// The texts are those of glibc.
func TestStrerror(t *testing.T) {
	for e, want := range map[syscall.Errno]string{
		0:              "Success",
		syscall.ENOENT: "No such file or directory",
		41:             "Unknown error 41", // a gap in the list
		133:            "Memory page has hardware error",
		255:            "Unknown error 255", // what a script exits with
	} {
		if got := Strerror(e); got != want {
			t.Errorf("Strerror(%d) = %q, want %q", int(e), got, want)
		}
	}
}
