// pkgtamper makes the hostile packages and repository indexes of the
// cases: what no tool of xbps writes, but an archive can hold.
//
//	pkgtamper IN OUT VARIANT [ARG]
//
// OUT is IN, a binary package, followed by the members of VARIANT:
//
//	dotdot            a FIFO named ./../outside/victim
//	escape            a symlink ./x to ARG and a FIFO ./x/victim
//	chmod             a symlink ./x to ARG and a regular file
//	                  ./x/victim, empty, mode 4777
//	hardlink-symlink  a symlink ./usr/share/t/lnk and a hard link to it
//	abslink           a hard link ./usr/share/t/abs to ARG
//	noprefix          a regular file usr/share/t/a.txt
//	oddtype           a member ./usr/share/t/odd of type 'Z', with data
//	global            a pax global header and a regular file
//	                  ./usr/share/t/after
//	members           the members ARG describes, separated by ";", each
//	                  "TYPE|NAME|LINK|MODE|DATA|UID|GID|UNAME|GNAME|FORMAT":
//	                  TYPE is f (file), l (symlink), h (hard link), p
//	                  (FIFO), c or b (a device, LINK "MAJOR,MINOR"), d
//	                  (directory) or any other character as the type
//	                  flag itself; NAME, LINK and DATA take the escapes
//	                  of a Go string ("\n", "\xff"); FORMAT is pax
//	                  (default), gnu or ustar, and "+xattr" after it
//	                  adds extended attributes to a pax header.
//	                  Fields at the end may be left out
//
// With VARIANT short and ARG "MEMBER:SIZE", OUT is IN up to MEMBER,
// whose header says SIZE bytes, with the data it has and nothing after
// it: an archive that ends inside a member.
//
// With VARIANT index-script, IN is a repository's repodata and OUT the
// same with ARG as the install-script of every package in its index.
// With index-short it is what short is for a package. With
// index-alternatives every package of the index gets an alternatives
// group "g" whose entries are the words of ARG. With index-set every
// package of the index gets the strings of ARG, words "key=value"; a
// word "@NAME" before them makes it the package NAME alone. With
// index-key and ARG "NEW=OLD" the entry of the package OLD is put under
// the key NEW, and is no longer under OLD. index-put is index-set with
// values of a type, words "key=T:value": T is s for a string, b for a
// boolean (true or false), n for a number, a for an array of the
// strings that commas separate (none for an empty value); "key=-"
// removes the key.
package main

import (
	"archive/tar"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

func die(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "pkgtamper:", err)
		os.Exit(1)
	}
}

func main() {
	if len(os.Args) < 4 {
		fmt.Fprintln(os.Stderr, "usage: pkgtamper IN OUT VARIANT [ARG]")
		os.Exit(2)
	}
	variant, arg := os.Args[3], ""
	if len(os.Args) > 4 {
		arg = os.Args[4]
	}
	in, err := os.Open(os.Args[1])
	die(err)
	ar, err := xbps.NewArchive(in, in)
	die(err)
	out, err := os.Create(os.Args[2])
	die(err)
	zw := gzip.NewWriter(out)
	tw := tar.NewWriter(zw)
	when := time.Unix(1700000000, 0)
	add := func(h *tar.Header, data string) {
		h.ModTime, h.Format, h.Size = when, tar.FormatPAX, int64(len(data))
		die(tw.WriteHeader(h))
		_, err := io.WriteString(tw, data)
		die(err)
	}
	for {
		h, err := ar.Next()
		if err == io.EOF {
			break
		}
		die(err)
		if member, size, ok := strings.Cut(arg, ":"); ok && (variant == "short" || variant == "index-short") && h.Name == member {
			h.Size, err = strconv.ParseInt(size, 10, 64)
			die(err)
			h.Format = tar.FormatPAX
			die(tw.WriteHeader(h))
			_, err = io.Copy(tw, ar)
			die(err)
			// No end of the member, none of the archive.
			die(zw.Close())
			die(out.Close())
			return
		}
		if variant == "index-script" && h.Name == "index.plist" {
			buf, err := io.ReadAll(ar)
			die(err)
			idx, err := plist.InternalizeDict(buf)
			die(err)
			for _, k := range idx.Keys() {
				idx.GetDict(k).Set("install-script", plist.Data(arg))
			}
			buf = plist.Externalize(idx)
			h.Size = int64(len(buf))
			die(tw.WriteHeader(h))
			_, err = tw.Write(buf)
			die(err)
			continue
		}
		if variant == "index-key" && h.Name == "index.plist" {
			buf, err := io.ReadAll(ar)
			die(err)
			idx, err := plist.InternalizeDict(buf)
			die(err)
			to, from, _ := strings.Cut(arg, "=")
			entry := idx.GetDict(from)
			if entry == nil {
				die(fmt.Errorf("no package %q in the index", from))
			}
			idx.Remove(from)
			idx.Set(to, entry)
			buf = plist.Externalize(idx)
			h.Size = int64(len(buf))
			die(tw.WriteHeader(h))
			_, err = tw.Write(buf)
			die(err)
			continue
		}
		if variant == "index-set" && h.Name == "index.plist" {
			buf, err := io.ReadAll(ar)
			die(err)
			idx, err := plist.InternalizeDict(buf)
			die(err)
			words := strings.Fields(arg)
			only := ""
			if len(words) > 0 && strings.HasPrefix(words[0], "@") {
				only, words = words[0][1:], words[1:]
			}
			for _, k := range idx.Keys() {
				if only != "" && k != only {
					continue
				}
				for _, kv := range words {
					key, value, _ := strings.Cut(kv, "=")
					idx.GetDict(k).SetString(key, value)
				}
			}
			buf = plist.Externalize(idx)
			h.Size = int64(len(buf))
			die(tw.WriteHeader(h))
			_, err = tw.Write(buf)
			die(err)
			continue
		}
		if variant == "index-put" && h.Name == "index.plist" {
			buf, err := io.ReadAll(ar)
			die(err)
			idx, err := plist.InternalizeDict(buf)
			die(err)
			words := strings.Fields(arg)
			only := ""
			if len(words) > 0 && strings.HasPrefix(words[0], "@") {
				only, words = words[0][1:], words[1:]
			}
			for _, k := range idx.Keys() {
				if only != "" && k != only {
					continue
				}
				for _, kv := range words {
					key, value, _ := strings.Cut(kv, "=")
					t, v, _ := strings.Cut(value, ":")
					switch t {
					case "-":
						idx.GetDict(k).Remove(key)
					case "s":
						idx.GetDict(k).SetString(key, v)
					case "b":
						idx.GetDict(k).SetBool(key, v == "true")
					case "n":
						n, err := strconv.ParseUint(v, 10, 64)
						die(err)
						idx.GetDict(k).Set(key, plist.Uint(n))
					case "a":
						a := plist.NewArray()
						if v != "" {
							for _, e := range strings.Split(v, ",") {
								a.AddString(e)
							}
						}
						idx.GetDict(k).Set(key, a)
					default:
						die(fmt.Errorf("unknown type in %q", kv))
					}
				}
			}
			buf = plist.Externalize(idx)
			h.Size = int64(len(buf))
			die(tw.WriteHeader(h))
			_, err = tw.Write(buf)
			die(err)
			continue
		}
		if variant == "index-alternatives" && h.Name == "index.plist" {
			buf, err := io.ReadAll(ar)
			die(err)
			idx, err := plist.InternalizeDict(buf)
			die(err)
			for _, k := range idx.Keys() {
				g := plist.NewArray()
				for _, e := range strings.Fields(arg) {
					g.AddString(e)
				}
				alts := plist.NewDict()
				alts.Set("g", g)
				idx.GetDict(k).Set("alternatives", alts)
			}
			buf = plist.Externalize(idx)
			h.Size = int64(len(buf))
			die(tw.WriteHeader(h))
			_, err = tw.Write(buf)
			die(err)
			continue
		}
		die(tw.WriteHeader(h))
		_, err = io.Copy(tw, ar)
		die(err)
	}
	switch variant {
	case "index-script", "index-alternatives", "index-set", "index-put", "index-key":
	case "short", "index-short":
		die(fmt.Errorf("no member %q", arg))
	case "dotdot":
		add(&tar.Header{Name: "./../outside/victim", Typeflag: tar.TypeFifo, Mode: 0o644}, "")
	case "escape":
		add(&tar.Header{Name: "./x", Typeflag: tar.TypeSymlink, Linkname: arg, Mode: 0o777}, "")
		add(&tar.Header{Name: "./x/victim", Typeflag: tar.TypeFifo, Mode: 0o644}, "")
	case "chmod":
		add(&tar.Header{Name: "./x", Typeflag: tar.TypeSymlink, Linkname: arg, Mode: 0o777}, "")
		add(&tar.Header{Name: "./x/victim", Typeflag: tar.TypeReg, Mode: 0o4777}, "")
	case "hardlink-symlink":
		add(&tar.Header{Name: "./usr/share/t/lnk", Typeflag: tar.TypeSymlink, Linkname: "readme", Mode: 0o777}, "")
		add(&tar.Header{Name: "./usr/share/t/lnk2", Typeflag: tar.TypeLink, Linkname: "./usr/share/t/lnk"}, "")
	case "abslink":
		add(&tar.Header{Name: "./usr/share/t/abs", Typeflag: tar.TypeLink, Linkname: arg}, "")
	case "noprefix":
		add(&tar.Header{Name: "usr/share/t/a.txt", Typeflag: tar.TypeReg, Mode: 0o644}, "data\n")
	case "oddtype":
		h := &tar.Header{Name: "./usr/share/t/odd", Typeflag: 'Z', Mode: 0o644, ModTime: when, Format: tar.FormatUSTAR, Size: 5}
		die(tw.WriteHeader(h))
		_, err := io.WriteString(tw, "data\n")
		die(err)
	case "global":
		die(tw.WriteHeader(&tar.Header{Typeflag: tar.TypeXGlobalHeader, Name: "pax_global_header",
			PAXRecords: map[string]string{"comment": "x"}, Format: tar.FormatPAX}))
		add(&tar.Header{Name: "./usr/share/t/after", Typeflag: tar.TypeReg, Mode: 0o644}, "data\n")
	case "members":
		for _, spec := range strings.Split(arg, ";") {
			f := append(strings.Split(spec, "|"), make([]string, 10)...)
			str := func(v string) string {
				u, err := strconv.Unquote(`"` + strings.ReplaceAll(v, `"`, `\"`) + `"`)
				die(err)
				return u
			}
			num := func(v string, base int) int64 {
				if v == "" {
					return 0
				}
				n, err := strconv.ParseInt(v, base, 64)
				die(err)
				return n
			}
			h := &tar.Header{Name: str(f[1]), Linkname: str(f[2]), Mode: num(f[3], 8),
				Uid: int(num(f[5], 10)), Gid: int(num(f[6], 10)), Uname: f[7], Gname: f[8], ModTime: when}
			data := str(f[4])
			switch f[0] {
			case "f":
				h.Typeflag = tar.TypeReg
			case "l":
				h.Typeflag = tar.TypeSymlink
			case "h":
				h.Typeflag = tar.TypeLink
			case "p":
				h.Typeflag = tar.TypeFifo
			case "d":
				h.Typeflag = tar.TypeDir
			case "c", "b":
				h.Typeflag = tar.TypeChar
				if f[0] == "b" {
					h.Typeflag = tar.TypeBlock
				}
				major, minor, _ := strings.Cut(f[2], ",")
				h.Linkname, h.Devmajor, h.Devminor = "", num(major, 10), num(minor, 10)
			default:
				h.Typeflag = f[0][0]
			}
			format, xattr := strings.CutSuffix(f[9], "+xattr")
			switch format {
			case "", "pax":
				h.Format = tar.FormatPAX
			case "gnu":
				h.Format = tar.FormatGNU
			case "ustar":
				h.Format = tar.FormatUSTAR
			default:
				die(fmt.Errorf("unknown format %q", format))
			}
			if xattr {
				h.PAXRecords = map[string]string{
					"SCHILY.xattr.user.pkgtamper":      "v",
					"SCHILY.xattr.security.capability": "\x01\x00\x00\x02\x00\x20\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00",
				}
			}
			h.Size = int64(len(data))
			die(tw.WriteHeader(h))
			_, err := io.WriteString(tw, data)
			die(err)
		}
	default:
		die(fmt.Errorf("unknown variant %q", variant))
	}
	die(tw.Close())
	die(zw.Close())
	die(out.Close())
}
