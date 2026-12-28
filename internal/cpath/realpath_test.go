package cpath

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// The cases are those of uchroot.cases, run against glibc 2.41 in the
// reference container; here they run against a tree in a temporary
// directory.
func TestRealpath(t *testing.T) {
	d := t.TempDir()
	d, _ = filepath.EvalSymlinks(d)
	os.Mkdir(d+"/dir", 0755)
	os.WriteFile(d+"/file", nil, 0644)
	os.Symlink("/", d+"/root")
	os.Symlink("dir", d+"/rel")
	os.Symlink("lp2", d+"/lp1")
	os.Symlink("lp1", d+"/lp2")
	os.Symlink("nonexistent", d+"/dangling")
	os.MkdirAll(d+"/other/sub", 0755)
	os.Symlink("other/sub", d+"/far")
	t.Chdir(d)
	for _, c := range []struct {
		in    string
		out   string
		errno syscall.Errno // left behind on success
		err   syscall.Errno
	}{
		{"", "", 0, syscall.ENOENT},
		{"far/..", d + "/other", syscall.EINVAL, 0},
		{"/", "/", 0, 0},
		{"//", "/", 0, 0},
		{"/.", "/", 0, 0},
		{"/./", "/", 0, 0},
		{d + "/..", filepath.Dir(d), syscall.EINVAL, 0},
		{"/tmp/..", "/", syscall.EINVAL, 0},
		{"dir", d + "/dir", syscall.EINVAL, 0},
		{"dir/", d + "/dir", syscall.EINVAL, 0},
		{"rel", d + "/dir", syscall.EINVAL, 0},
		{"root", "/", 0, 0},
		{".", d, 0, 0},
		{"file", d + "/file", syscall.EINVAL, 0},
		{"file/", "", 0, syscall.ENOTDIR},
		{"file/.", "", 0, syscall.ENOTDIR},
		{"file/x", "", 0, syscall.ENOTDIR},
		{"nonexistent/..", "", 0, syscall.ENOENT},
		{"lp1", "", 0, syscall.ELOOP},
		{"dangling", "", 0, syscall.ENOENT},
	} {
		out, errno, err := RealpathErrno(c.in)
		if out != c.out || errno != c.errno || err != c.err {
			t.Errorf("realpath(%q) = %q, %v, %v; want %q, %v, %v",
				c.in, out, errno, err, c.out, c.errno, c.err)
		}
	}
}

func TestSuffixRequiresDirCheck(t *testing.T) {
	for in, want := range map[string]bool{
		"": false, "/": true, "//": true, "/.": true, "/..": true,
		"/./": true, "/../x": true, "/x": false, "/.x": false, "/./x": false,
		"x": false,
	} {
		if got := suffixRequiresDirCheck(in); got != want {
			t.Errorf("suffixRequiresDirCheck(%q) = %v", in, got)
		}
	}
}
