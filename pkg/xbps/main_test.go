package xbps

import (
	"os"
	"path/filepath"
	"testing"
)

// The directories of the tests are named as Init has them, whatever
// TMPDIR is: without a ".." or a link on the way.
func TestMain(m *testing.M) {
	if dir, err := filepath.EvalSymlinks(os.TempDir()); err == nil {
		os.Setenv("TMPDIR", dir)
	}
	os.Exit(m.Run())
}
