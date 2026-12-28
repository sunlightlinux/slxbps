package txn

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// archive is a tar archive of names and contents, in turn.
func archive(t *testing.T, members ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w := tar.NewWriter(&buf)
	for i := 0; i < len(members); i += 2 {
		w.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: members[i], Mode: 0o644, Size: int64(len(members[i+1]))})
		io.WriteString(w, members[i+1])
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// tree is what there is below dir, with what the files hold.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	m := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		m[p] = d.Type().String()
		if d.Type().IsRegular() {
			b, err := os.ReadFile(p)
			m[p] = string(b)
			return err
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// A package database that is there and cannot be read ends a
// transaction before it does anything: what it unpacked would belong to
// no package. One that is not there is an empty one.
func TestExecUnreadablePkgdb(t *testing.T) {
	stderr := xbps.Stderr
	xbps.Stderr = io.Discard
	defer func() { xbps.Stderr = stderr }()

	str := func(kv ...string) *plist.Dict {
		d := plist.NewDict()
		for i := 0; i < len(kv); i += 2 {
			d.SetString(kv[i], kv[i+1])
		}
		return d
	}
	sum := func(b []byte) string { return fmt.Sprintf("%x", sha256.Sum256(b)) }
	props := str("pkgver", "new-1_1", "architecture", "noarch")
	files, list := plist.NewDict(), plist.NewArray()
	list.Add(str("file", "/usr/new", "sha256", sum([]byte("x"))))
	files.Set("files", list)
	pkg := archive(t, "./props.plist", string(plist.Externalize(props)), "./files.plist", string(plist.Externalize(files)), "./usr/new", "x")
	entry := props.Copy()
	entry.SetString("filename-sha256", sum(pkg))
	index := plist.NewDict()
	index.Set("new", entry)

	const (
		damaged  = `<plist version="1.0"><dict><key>a</key><dict><key>x</key><data>YWJ</data></dict></dict></plist>`
		tooLarge = `<plist version="1.0"><dict><key>a</key><dict><key>x</key><integer>99999999999999999999</integer></dict></dict></plist>`
		missing  = ""
	)
	for _, c := range []struct {
		what, pkgdb string
		flags       xbps.Flags
		drun        bool
		want        int
		installed   bool
	}{
		{"damaged", damaged, 0, false, int(syscall.EINVAL), false},
		{"damaged, unpack only", damaged, xbps.FlagUnpackOnly, false, int(syscall.EINVAL), false},
		{"a number too large", tooLarge, 0, false, int(syscall.ERANGE), false},
		{"damaged, a dry run", damaged, 0, true, int(syscall.EINVAL), false},
		{"missing", missing, 0, false, 0, true},
		{"missing, unpack only", missing, xbps.FlagUnpackOnly, false, 0, true},
	} {
		t.Run(c.what, func(t *testing.T) {
			top := t.TempDir()
			root, repo := filepath.Join(top, "root"), filepath.Join(top, "repo")
			meta := filepath.Join(root, "var/db/xbps")
			os.MkdirAll(repo, 0o755)
			os.MkdirAll(meta, 0o755)
			os.WriteFile(filepath.Join(repo, "new-1_1.noarch.xbps"), pkg, 0o644)
			os.WriteFile(filepath.Join(repo, "x86_64-repodata"),
				archive(t, "index.plist", string(plist.Externalize(index)), "index-meta.plist", "", "stage.plist", ""), 0o644)
			if c.pkgdb != missing {
				os.WriteFile(filepath.Join(meta, xbps.PkgdbFile), []byte(c.pkgdb), 0o644)
			}
			h := &xbps.Handle{Rootdir: root, Confdir: top, Sysconfdir: top, NativeArch: "x86_64",
				Flags: c.flags | xbps.FlagDisableSyslog | xbps.FlagIgnoreConfRepos}
			if rv := h.Init(); rv != 0 {
				t.Fatal(rv)
			}
			defer h.End()
			h.RepoStore(repo)
			// (The transaction changes to the root directory.)
			t.Chdir(top)
			if rv := h.TransactionInstallPkg("new", false); rv != 0 {
				t.Fatal(rv)
			}
			before := tree(t, root)
			if rv := Exec(h, 80, true, c.drun); rv != c.want {
				t.Errorf("status %d, want %d", rv, c.want)
			}
			after := tree(t, root)
			if c.installed {
				if after[filepath.Join(root, "usr/new")] != "x" {
					t.Errorf("not installed: %q", after)
				}
			} else if !maps.Equal(before, after) {
				t.Errorf("the root changed:\n%q\nit was\n%q", after, before)
			}
		})
	}
}
