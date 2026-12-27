package xbps

import (
	"archive/tar"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// FuzzUnpackMembers: whatever members a package has, in whatever
// order, unpacking it, and unpacking it again over what the first time
// left, changes nothing beside the root directory. spec is a member a
// line: a type, a name and a link target, a space between them.
func FuzzUnpackMembers(f *testing.F) {
	f.Add("s ./l ../outside\nf ./l/secret\n", uint8(0))
	f.Add("s ./d /etc\nd ./d\nf ./d/passwd\nh ./h ./d/passwd\n", uint8(1))
	f.Add("f ./a\ns ./a ../outside/secret\nf ./a\n", uint8(3))
	f.Add("s ./x/y ../../outside\nf ./x/y/secret\nc ./x/y/secret\n", uint8(2))
	f.Add("d ./u\ns ./u/v ..\nf ./u/v/v/outside/secret\np ./u/v/w\n", uint8(0))
	f.Fuzz(func(t *testing.T, spec string, obsolete uint8) {
		if strings.ContainsRune(spec, 0) {
			return
		}
		type member struct {
			typ        byte
			name, link string
		}
		var members []member
		for _, line := range strings.Split(spec, "\n") {
			p := strings.SplitN(line, " ", 3)
			if len(p) < 2 || len(p[0]) != 1 || len(members) == 6 {
				continue
			}
			m := member{typ: p[0][0], name: p[1]}
			if len(p) == 3 {
				m.link = p[2]
			}
			members = append(members, m)
		}

		outside := inRoot(t)
		root, _ := os.Getwd()
		secret := filepath.Join(outside, "secret")
		if err := os.WriteFile(secret, []byte("s"), 0o600); err != nil {
			t.Fatal(err)
		}

		filesd := plist.NewDict()
		lists := map[string]*plist.Array{}
		var obsoletes []string
		var buf bytes.Buffer
		tw := tar.NewWriter(&buf)
		var body bytes.Buffer
		bw := tar.NewWriter(&body)
		for i, m := range members {
			hdr := &tar.Header{Name: m.name, Mode: 0o4777, Linkname: m.link}
			list := "files"
			switch m.typ {
			case 'f', 'c':
				hdr.Typeflag, hdr.Size = tar.TypeReg, 1
				if m.typ == 'c' {
					list = "conf_files"
				}
			case 's':
				hdr.Typeflag, list = tar.TypeSymlink, "links"
			case 'h':
				hdr.Typeflag = tar.TypeLink
			case 'd':
				hdr.Typeflag, list = tar.TypeDir, "dirs"
			case 'p':
				hdr.Typeflag = tar.TypeFifo
			default:
				continue
			}
			if bw.WriteHeader(hdr) != nil {
				return
			}
			if hdr.Size == 1 {
				bw.Write([]byte("x"))
			}
			if lists[list] == nil {
				lists[list] = plist.NewArray()
				filesd.Set(list, lists[list])
			}
			d := plist.NewDict()
			d.SetString("file", strings.TrimPrefix(m.name, "."))
			// The SHA-256 of "x", which is what a member holds.
			d.SetString("sha256", "2d711642b726b04401627ca9fbac32f5c8530fb1903cc4db02258717921a4881")
			lists[list].Add(d)
			if obsolete&(1<<i) != 0 {
				obsoletes = append(obsoletes, m.name)
			}
		}
		bw.Close()
		b := plist.Externalize(filesd)
		tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: "./files.plist", Mode: 0o644, Size: int64(len(b))})
		tw.Write(b)
		tw.Flush()
		buf.Write(body.Bytes())

		check := func(when string) {
			ents, err := os.ReadDir(outside)
			if err != nil || len(ents) != 1 || ents[0].Name() != "secret" {
				t.Fatalf("outside the root after %s: %v %v", when, ents, err)
			}
			var st syscall.Stat_t
			if err := syscall.Lstat(secret, &st); err != nil || st.Mode&0o7777 != 0o600 || st.Nlink != 1 {
				t.Fatalf("the file outside changed after %s: mode %o, %d links, %v", when, st.Mode&0o7777, st.Nlink, err)
			}
			if b, _ := os.ReadFile(secret); string(b) != "s" {
				t.Fatalf("the file outside was written after %s: %q", when, b)
			}
			if top, err := os.ReadDir(filepath.Dir(root)); err != nil || len(top) != 2 {
				t.Fatalf("beside the root after %s: %v %v", when, top, err)
			}
		}
		unpack := func(force Flags) {
			ar, err := NewArchive(bytes.NewReader(buf.Bytes()))
			if err != nil {
				return
			}
			defer ar.Close()
			h := &Handle{Rootdir: root, Metadir: filepath.Join(root, "var/db/xbps"), Flags: force, transd: plist.NewDict()}
			if os.MkdirAll(h.Metadir, 0o755) != nil {
				return
			}
			list := plist.NewArray()
			for _, o := range obsoletes {
				list.AddString(o)
			}
			obsd := plist.NewDict()
			obsd.Set("T", list)
			h.transd.Set("obsolete_files", obsd)
			repod := plist.NewDict()
			repod.SetString("pkgname", "T")
			h.unpackArchive(repod, "T-1.0_1", "T-1.0_1.noarch.xbps", ar)
		}
		unpack(0)
		check("the first unpack")
		unpack(0)
		check("the second unpack")
		unpack(FlagForceUnpack)
		check("a forced unpack")
	})
}
