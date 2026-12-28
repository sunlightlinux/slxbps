package xbps

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// scriptHandle is a handle whose root is /, so that scripts run where
// the test is and not chrooted.
func scriptHandle(t *testing.T) *Handle {
	t.Chdir(t.TempDir()) // PkgExecBuffer changes directory; this puts it back
	return &Handle{Rootdir: "/", NativeArch: "testarch"}
}

func TestPkgExecBuffer(t *testing.T) {
	h := scriptHandle(t)
	tmp := t.TempDir()
	out := filepath.Join(tmp, "out")
	t.Setenv("TMPDIR", tmp)
	t.Setenv("OUT", out)
	old := syscall.Umask(0o077)
	defer syscall.Umask(old)

	script := []byte("echo \"$0|$*|$(pwd)|$(umask)\" > \"$OUT\"\n")
	if rv := h.PkgExecBuffer(script, "foo-1.2_3", "post", true); rv != 0 {
		t.Fatalf("rv = %d", rv)
	}
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	f := strings.Split(strings.TrimSpace(string(b)), "|")
	if len(f) != 4 {
		t.Fatalf("script said %q", b)
	}
	if want := tmp + "/.xbps-script-"; !strings.HasPrefix(f[0], want) || len(f[0]) != len(want)+6 {
		t.Errorf("script path %q, want %sXXXXXX", f[0], want)
	}
	if f[1] != "post foo 1.2_3 yes no testarch" {
		t.Errorf("arguments %q", f[1])
	}
	if f[2] != "/" {
		t.Errorf("ran in %q, want the root directory", f[2])
	}
	if f[3] != "0022" {
		t.Errorf("umask %q, want 0022 whatever the caller's", f[3])
	}
	if _, err := os.Stat(f[0]); !os.IsNotExist(err) {
		t.Errorf("the script file was left behind: %v", err)
	}
	if got := syscall.Umask(0o077); got != 0o077 {
		t.Errorf("the caller's umask became %o", got)
	}
}

func TestPkgExecBufferStatus(t *testing.T) {
	h := scriptHandle(t)
	t.Setenv("TMPDIR", t.TempDir())
	for _, c := range []struct {
		script string
		want   int
	}{
		{"exit 0", 0},
		{"exit 3", 3},
		{"exit 127", 127},
		{"kill -9 $$", -1}, // killed: not an exit status
	} {
		if rv := h.PkgExecBuffer([]byte(c.script+"\n"), "foo-1_1", "post", false); rv != c.want {
			t.Errorf("%q: rv = %d, want %d", c.script, rv, c.want)
		}
	}
}

// Without TMPDIR the script goes to /tmp; with an empty TMPDIR to the
// root directory, as upstream, which only asks whether it is set.
func TestPkgExecBufferTmpdir(t *testing.T) {
	h := scriptHandle(t)
	out := filepath.Join(t.TempDir(), "out")
	t.Setenv("OUT", out)
	script := []byte("echo \"$0\" > \"$OUT\"\n")

	t.Setenv("TMPDIR", "/nonexistent-dir")
	if rv := h.PkgExecBuffer(script, "foo-1_1", "post", false); rv != int(syscall.ENOENT) {
		t.Errorf("TMPDIR that does not exist: rv = %d, want ENOENT", rv)
	}

	os.Unsetenv("TMPDIR")
	if rv := h.PkgExecBuffer(script, "foo-1_1", "post", false); rv != 0 {
		t.Fatalf("no TMPDIR: rv = %d", rv)
	}
	if b, _ := os.ReadFile(out); !strings.HasPrefix(string(b), "/tmp/.xbps-script-") {
		t.Errorf("no TMPDIR: script at %q", b)
	}

	os.Setenv("TMPDIR", "")
	rv := h.PkgExecBuffer(script, "foo-1_1", "post", false)
	// Root may write there, but not the root of a user namespace, whose
	// / is still of the system's.
	if unix.Access("/", unix.W_OK) != nil {
		if rv != int(syscall.EACCES) && rv != int(syscall.EROFS) {
			t.Errorf("empty TMPDIR, / not writable: rv = %d, want a refusal to write in /", rv)
		}
		return
	}
	if b, _ := os.ReadFile(out); rv != 0 || !strings.HasPrefix(string(b), "/.xbps-script-") {
		t.Errorf("empty TMPDIR: rv %d, script at %q", rv, b)
	}
}

func TestPkgExecBufferTargetArch(t *testing.T) {
	h := scriptHandle(t)
	h.TargetArch = "aarch64"
	if rv := h.PkgExecBuffer([]byte("exit 9\n"), "foo-1_1", "post", false); rv != 0 {
		t.Errorf("a script was run for another architecture: rv = %d", rv)
	}
}

func TestPkgExecScript(t *testing.T) {
	h := scriptHandle(t)
	t.Setenv("TMPDIR", t.TempDir())
	d := plist.NewDict()
	d.SetString("pkgver", "foo-1_1")
	if rv := h.PkgExecScript(d, "install-script", "post", false); rv != 0 {
		t.Errorf("no script: rv = %d", rv)
	}
	d.Set("install-script", plist.Data("[ \"$1\" = post ] && exit 5\n"))
	if rv := h.PkgExecScript(d, "install-script", "post", false); rv != 5 {
		t.Errorf("install-script: rv = %d, want 5", rv)
	}
	if rv := h.PkgExecScript(d, "remove-script", "pre", false); rv != 0 {
		t.Errorf("remove-script that is not there: rv = %d", rv)
	}
}
