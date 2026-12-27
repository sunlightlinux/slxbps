package statefile

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestReadRegularOnly(t *testing.T) {
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }
	os.WriteFile(at("file"), []byte("12345"), 0o644)
	os.Mkdir(at("dir"), 0o755)
	if err := syscall.Mkfifo(at("fifo"), 0o644); err != nil {
		t.Fatal(err)
	}
	os.Symlink("file", at("link"))
	names := []string{"dir", "fifo", "link"}
	// The path of a socket has a limit that a temporary directory may
	// pass.
	if l, err := net.Listen("unix", at("socket")); err == nil {
		defer l.Close()
		names = append(names, "socket")
	}
	for _, name := range names {
		done := make(chan error, 1)
		go func() { _, err := Read(at(name), 100); done <- err }()
		select {
		case err := <-done:
			if err == nil || !strings.Contains(err.Error(), "not a regular file") {
				t.Errorf("%s: %v", name, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: waited on", name)
		}
	}
	if b, err := Read(at("file"), 5); string(b) != "12345" || err != nil {
		t.Errorf("%q, %v", b, err)
	}
	if _, err := Read(at("file"), 4); err == nil || !strings.Contains(err.Error(), "larger than 4 bytes") {
		t.Errorf("a file that is too large: %v", err)
	}
	if _, err := Read(at("none"), 4); !os.IsNotExist(err) {
		t.Errorf("no file: %v", err)
	}
}
