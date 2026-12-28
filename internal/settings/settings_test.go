package settings

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestParse(t *testing.T) {
	for _, c := range []struct {
		text string
		want Settings
		err  string
	}{
		{"", Settings{}, ""},
		{"# repack=true\n\n", Settings{}, ""},
		{"repack=true\n", Settings{Repack: true}, ""},
		{"  repack = true  \r\n", Settings{Repack: true}, ""},
		{"repack=true\nrepack=false\n", Settings{}, ""},
		{"repack=true\nhistory-keep=50", Settings{Repack: true, HistoryKeep: 50}, ""},
		{"history-keep=1\n", Settings{HistoryKeep: 1}, ""},
		{"download-retries=0\n", Settings{}, ""},
		{"download-retries=10\nrepack=true\n", Settings{Repack: true, DownloadRetries: 10}, ""},
		{"download-retries=11\n", Settings{}, `line 1: download-retries is a number from 0 to 10, not "11"`},
		{"download-retries=-1\n", Settings{}, `not "-1"`},
		{"bandwidth-limit=0\n", Settings{}, ""},
		{"bandwidth-limit=500\n", Settings{BandwidthLimit: 500}, ""},
		{"bandwidth-limit=10000001\n", Settings{}, `line 1: bandwidth-limit is a number of KB a second from 0 to 10000000, not "10000001"`},
		{"bandwidth-limit=+5\n", Settings{}, `not "+5"`},
		{"bandwidth-limit=5M\n", Settings{}, `not "5M"`},
		{"exclude=linux* firefox\n", Settings{Exclude: []string{"linux*", "firefox"}}, ""},
		{"exclude=a\nexclude = b\tc \n", Settings{Exclude: []string{"b", "c"}}, ""},
		{"exclude=a\nexclude=\n", Settings{}, ""},
		{"repack=true\nexclude=a [b\n", Settings{}, `line 2: exclude: "[b" is not a pattern`},
		{"exclude=d # not c\n", Settings{}, `line 1: exclude: "#" has a "#", which no name of a package has: a comment has a line of its own`},
		{"\nexclude=c, d\n", Settings{}, `line 2: exclude: "c," has a ",", which no name of a package has: patterns of names, with blanks between them`},
		{"exclude=\"c d\"\n", Settings{}, `line 1: exclude: "\"c" has a "\""`},
		{"exclude='c'\n", Settings{}, `line 1: exclude: "'c'" has a "'"`},
		{"exclude=c>=1.0\n", Settings{}, `line 1: exclude: "c>=1.0" has a ">"`},
		{"exclude=c<2\n", Settings{}, `line 1: exclude: "c<2" has a "<"`},
		{"exclude==c\n", Settings{}, `line 1: exclude: "=c" has a "="`},
		{"exclude=gtk+ lib[a-c]* perl-?.x_y\n", Settings{Exclude: []string{"gtk+", "lib[a-c]*", "perl-?.x_y"}}, ""},
		{"download-retries=two\n", Settings{}, `not "two"`},
		{"history-keep=1000000\n", Settings{HistoryKeep: 1000000}, ""},
		{"repack=yes\n", Settings{}, `line 1: repack is true or false, not "yes"`},
		{"\nrepak=true\n", Settings{}, `line 2: unknown setting "repak"`},
		{"repack\n", Settings{}, `line 1: not "key=value"`},
		{"repack=true # always\n", Settings{}, `line 1: repack is true or false, not "true # always"`},
		{"history-keep=0\n", Settings{}, `line 1: history-keep is a number from 1 to 1000000, not "0"`},
		{"history-keep=+5\n", Settings{}, `not "+5"`},
		{"history-keep=-5\n", Settings{}, `not "-5"`},
		{"history-keep=1000001\n", Settings{}, `not "1000001"`},
		{"history-keep=99999999999999999999\n", Settings{}, `history-keep is a number`},
		{"history-keep=\n", Settings{}, `not ""`},
		// What was read before the line that is wrong is not handed
		// out with the error.
		{"repack=true\nx\n", Settings{}, `line 2: not "key=value"`},
	} {
		s, err := Parse(c.text)
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		if !reflect.DeepEqual(s, c.want) || (c.err == "") != (err == nil) || !strings.Contains(msg, c.err) {
			t.Errorf("%q: %+v, %q", c.text, s, msg)
		}
	}
}

func TestRead(t *testing.T) {
	r := t.TempDir()
	if s, err := Read(r, anyLink); err != nil || !reflect.DeepEqual(s, Settings{}) {
		t.Fatalf("no file: %+v, %v", s, err)
	}
	os.MkdirAll(filepath.Join(r, "etc"), 0o755)
	path := filepath.Join(r, Path)
	os.WriteFile(path, []byte("repack=true\n"), 0o644)
	if s, err := Read(r, anyLink); err != nil || !s.Repack {
		t.Fatalf("%+v, %v", s, err)
	}
	os.WriteFile(path, []byte("x\n"), 0o644)
	if _, err := Read(r, anyLink); err == nil || err.Error() != path+`: line 1: not "key=value"` {
		t.Fatalf("%v", err)
	}
	// Larger than a settings file is: not read to the end.
	os.WriteFile(path, []byte(strings.Repeat("# comment\n", 1<<17)), 0o644)
	if _, err := Read(r, anyLink); err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Fatalf("large: %v", err)
	}
	os.Remove(path)
	os.Mkdir(path, 0o755)
	if _, err := Read(r, anyLink); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("a directory: %v", err)
	}
	// A link to nowhere is a file that cannot be read, not no file.
	os.Remove(path)
	os.Symlink(filepath.Join(r, "etc"), path)
	if _, err := Read(r, anyLink); err == nil {
		t.Fatal("a link to a directory was read")
	}
}

// A FIFO where the settings file goes is refused, not waited on.
func TestReadFIFO(t *testing.T) {
	r := t.TempDir()
	os.MkdirAll(filepath.Join(r, filepath.Dir(Path)), 0o755)
	if err := syscall.Mkfifo(filepath.Join(r, Path), 0o644); err != nil {
		t.Skip(err)
	}
	done := make(chan error, 1)
	go func() { _, err := Read(r, anyLink); done <- err }()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Errorf("%v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Read waits on a FIFO")
	}
}

func anyLink(string) bool { return true }

// The file may be a link, where the caller takes that one.
func TestReadLink(t *testing.T) {
	r := t.TempDir()
	path := filepath.Join(r, Path)
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(filepath.Join(r, "mine"), []byte("history-keep=7\n"), 0o644)
	os.Symlink(filepath.Join(r, "mine"), path)
	if s, err := Read(r, anyLink); err != nil || s.HistoryKeep != 7 {
		t.Errorf("%+v, %v", s, err)
	}
	asked := ""
	if s, err := Read(r, func(p string) bool { asked = p; return false }); err == nil || s.HistoryKeep != 0 || asked != path {
		t.Errorf("a link that is not taken: %+v, %v, asked of %q", s, err, asked)
	}
}
