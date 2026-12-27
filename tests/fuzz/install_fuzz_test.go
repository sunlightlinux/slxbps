package fuzz

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// filesList is a files.plist made of lines: a type, a path and a link
// target, a space between them.
func filesList(lines string) *plist.Dict {
	d := plist.NewDict()
	for _, line := range strings.Split(lines, "\n") {
		p := strings.SplitN(line, " ", 3)
		if len(p) < 2 {
			continue
		}
		key := map[string]string{"f": "files", "c": "conf_files", "s": "links", "d": "dirs"}[p[0]]
		if key == "" {
			continue
		}
		e := plist.NewDict()
		e.SetString("file", strings.TrimPrefix(p[1], "."))
		e.SetString("sha256", "2d711642b726b04401627ca9fbac32f5c8530fb1903cc4db02258717921a4881")
		if len(p) == 3 {
			e.SetString("target", p[2])
		}
		a := d.GetArray(key)
		if a == nil {
			a = plist.NewArray()
			d.Set(key, a)
		}
		a.Add(e)
	}
	return d
}

// FuzzInstall: a whole transaction with a package of any members and
// any files list, over an installed package of any files list, or
// beside it, changes nothing outside the root directory.
func FuzzInstall(f *testing.F) {
	f.Add("f ./usr/bin/a\ns ./usr/lib/l ../bin/a", "f ./usr/bin/a\nf ./usr/bin/old", false)
	f.Add("s ./l ../outside\nf ./l/secret\nc ./etc/c", "f ./out/secret\ns ./usr/up/outside/secret x\nd ./out", true)
	f.Add("d ./usr\ns ./usr/x /etc\nf ./usr/x/passwd", "d ./usr/x\nf ./usr/x/passwd\nc ./out/secret", true)
	f.Add("f ./usr/bin/b\nf ./etc/c", "f ./etc/c\nf ./../outside/secret", false)
	f.Fuzz(func(t *testing.T, members, old string, update bool) {
		all := members + old
		if strings.ContainsRune(all, 0) || len(all) > 1024 ||
			// Scripts are run.
			strings.Contains(all, "INSTALL") || strings.Contains(all, "REMOVE") {
			return
		}
		top := t.TempDir()
		outside := filepath.Join(top, "outside")
		if err := os.Mkdir(outside, 0o755); err != nil {
			t.Fatal(err)
		}
		secret := filepath.Join(outside, "secret")
		if err := os.WriteFile(secret, []byte("s"), 0o600); err != nil {
			t.Fatal(err)
		}

		name := "a"
		if !update {
			name = "n"
		}
		props := plist.NewDict()
		props.SetString("pkgver", name+"-2_1")
		props.SetString("architecture", "noarch")

		var buf bytes.Buffer
		tw := tar.NewWriter(&buf)
		add := func(hdr *tar.Header, body []byte) bool {
			hdr.Size = int64(len(body))
			if tw.WriteHeader(hdr) != nil {
				return false
			}
			tw.Write(body)
			return true
		}
		add(&tar.Header{Typeflag: tar.TypeReg, Name: "./props.plist", Mode: 0o644}, plist.Externalize(props))
		add(&tar.Header{Typeflag: tar.TypeReg, Name: "./files.plist", Mode: 0o644}, plist.Externalize(filesList(members)))
		for _, line := range strings.Split(members, "\n") {
			p := strings.SplitN(line, " ", 3)
			if len(p) < 2 {
				continue
			}
			hdr := &tar.Header{Name: p[1], Mode: 0o4755}
			if len(p) == 3 {
				hdr.Linkname = p[2]
			}
			var body []byte
			switch p[0] {
			case "f", "c":
				hdr.Typeflag, body = tar.TypeReg, []byte("x")
			case "s":
				hdr.Typeflag = tar.TypeSymlink
			case "h":
				hdr.Typeflag = tar.TypeLink
			case "d":
				hdr.Typeflag = tar.TypeDir
			default:
				continue
			}
			if !add(hdr, body) {
				return
			}
		}
		tw.Close()
		sum := sha256.Sum256(buf.Bytes())
		entry := props.Copy()
		entry.SetString("filename-sha256", hex.EncodeToString(sum[:]))
		index, pkgdb := plist.NewDict(), plist.NewDict()
		index.Set(name, entry)
		inst := plist.NewDict()
		inst.SetString("pkgver", "a-1_1")
		inst.SetString("architecture", "noarch")
		inst.SetString("state", "installed")
		pkgdb.Set("a", inst)

		h := openSystem(t, plist.Externalize(pkgdb), plist.Externalize(index), nil, "", 0)
		root := h.Rootdir
		os.WriteFile(filepath.Join(root, "repo", name+"-2_1.noarch.xbps"), buf.Bytes(), 0o644)
		os.MkdirAll(filepath.Join(root, "usr/bin"), 0o755)
		os.Symlink(outside, filepath.Join(root, "out"))
		rel, _ := filepath.Rel(filepath.Join(root, "usr"), top)
		os.Symlink(rel, filepath.Join(root, "usr/up"))
		os.WriteFile(filepath.Join(h.Metadir, ".a-files.plist"), plist.Externalize(filesList(old)), 0o644)
		t.Chdir(root)

		if h.PkgdbLock() != nil {
			return
		}
		defer h.End()
		if h.PkgdbInit() != 0 || h.TransactionInstallPkg(name, false) != 0 && h.TransactionUpdatePkg(name, false) != 0 {
			return
		}
		if h.TransactionPrepare() != 0 {
			return
		}
		h.TransactionCommit()

		ents, err := os.ReadDir(outside)
		if err != nil || len(ents) != 1 || ents[0].Name() != "secret" {
			t.Fatalf("outside the root: %v %v", ents, err)
		}
		var st syscall.Stat_t
		if err := syscall.Lstat(secret, &st); err != nil || st.Mode&0o7777 != 0o600 || st.Nlink != 1 {
			t.Fatalf("the file outside changed: mode %o, %d links, %v", st.Mode&0o7777, st.Nlink, err)
		}
		if b, _ := os.ReadFile(secret); string(b) != "s" {
			t.Fatalf("the file outside was written: %q", b)
		}
	})
}
