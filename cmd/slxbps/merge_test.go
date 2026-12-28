package main

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// confRoot is a root where the package sshd has two configuration
// files, /etc/ssh/sshd_config with two new versions waiting and
// /etc/ssh/moduli with one.
func confRoot(t *testing.T) string {
	t.Helper()
	r := root(t)
	os.WriteFile(filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist"), []byte(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict>
<key>sshd</key><dict><key>conf_files</key><array><string>/etc/ssh/sshd_config</string><string>/etc/ssh/moduli</string></array><key>pkgver</key><string>sshd-9.10_1</string><key>state</key><string>installed</string></dict>
</dict></plist>
`), 0o644)
	os.WriteFile(filepath.Join(r, "var/db/xbps/.sshd-files.plist"), []byte(`<?xml version="1.0" encoding="UTF-8"?>
<plist version="1.0"><dict><key>conf_files</key><array>
<dict><key>file</key><string>/etc/ssh/sshd_config</string></dict>
<dict><key>file</key><string>/etc/ssh/moduli</string></dict>
</array></dict></plist>
`), 0o644)
	etc := filepath.Join(r, "etc/ssh")
	os.MkdirAll(etc, 0o755)
	for name, data := range map[string]string{
		"sshd_config":           "Port 22\nPermitRootLogin no\n",
		"sshd_config.new-9.9_1": "Port 22\n",
		// 9.10 is newer than 9.9, as XBPS compares versions.
		"sshd_config.new-9.10_1": "Port 22\nPermitRootLogin prohibit-password\n",
		"moduli":                 "old moduli\n",
		"moduli.new-9.10_1":      "new moduli\n",
	} {
		os.WriteFile(filepath.Join(etc, name), []byte(data), 0o644)
	}
	return r
}

func readConf(t *testing.T, r, file string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r, file))
	if err != nil {
		return "(none)"
	}
	return string(b)
}

func TestMergeConfList(t *testing.T) {
	r := confRoot(t)
	got := compact(jsonOf(t, &fake{}, 0, "-r", r, "merge-conf"))
	want := `[{"file":"/etc/ssh/sshd_config","new":["/etc/ssh/sshd_config.new-9.10_1","/etc/ssh/sshd_config.new-9.9_1"],"newest":"/etc/ssh/sshd_config.new-9.10_1","package":"sshd"},` +
		`{"file":"/etc/ssh/moduli","new":["/etc/ssh/moduli.new-9.10_1"],"newest":"/etc/ssh/moduli.new-9.10_1","package":"sshd"}]`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	// No terminal to ask on: the changes are shown, nothing changed.
	out, _, rv := slx(t, &fake{}, "-r", r, "merge-conf", "/etc/ssh/sshd_config")
	if rv != 0 || !strings.Contains(out, "--- /etc/ssh/sshd_config\n+++ /etc/ssh/sshd_config.new-9.10_1\n") ||
		!strings.Contains(out, "-PermitRootLogin no\n+PermitRootLogin prohibit-password\n") || !strings.Contains(out, "\nNothing was changed:") ||
		readConf(t, r, "etc/ssh/sshd_config") != "Port 22\nPermitRootLogin no\n" {
		t.Errorf("shown: status %d\n%s", rv, out)
	}
	if _, stderr, rv := slx(t, &fake{}, "-r", r, "merge-conf", "/etc/fstab"); rv != int(syscall.ENOENT) || !strings.Contains(stderr, "/etc/fstab has no new version waiting") {
		t.Errorf("not waiting: status %d, %q", rv, stderr)
	}
	if _, _, rv := slx(t, &fake{}, "-r", r, "merge-conf", "-k", "-u"); rv != exitUsage {
		t.Errorf("both: status %d", rv)
	}
}

func TestMergeConfUseNew(t *testing.T) {
	r := confRoot(t)
	before, _ := os.Stat(filepath.Join(r, "etc/ssh/sshd_config"))
	if out, _, _ := slx(t, &fake{}, "-r", r, "-n", "merge-conf", "-u"); !strings.Contains(out, "/etc/ssh/sshd_config: /etc/ssh/sshd_config.new-9.10_1 would take its place, yours kept as /etc/ssh/sshd_config.old.\n") ||
		readConf(t, r, "etc/ssh/sshd_config") != "Port 22\nPermitRootLogin no\n" {
		t.Errorf("dry run:\n%s", out)
	}
	out, stderr, rv := slx(t, &fake{}, "-r", r, "merge-conf", "--use-new", "/etc/ssh/sshd_config")
	if rv != 0 || out != "/etc/ssh/sshd_config: the new version is in place; yours is /etc/ssh/sshd_config.old.\n" {
		t.Fatalf("status %d, %q, %q", rv, out, stderr)
	}
	old, _ := os.Stat(filepath.Join(r, "etc/ssh/sshd_config.old"))
	if readConf(t, r, "etc/ssh/sshd_config") != "Port 22\nPermitRootLogin prohibit-password\n" ||
		readConf(t, r, "etc/ssh/sshd_config.old") != "Port 22\nPermitRootLogin no\n" || !os.SameFile(before, old) ||
		readConf(t, r, "etc/ssh/sshd_config.new-9.9_1") != "(none)" || readConf(t, r, "etc/ssh/sshd_config.new-9.10_1") != "(none)" {
		t.Errorf("after: the old one is yours %v", os.SameFile(before, old))
	}
	// The other file was not named: still waiting.
	if readConf(t, r, "etc/ssh/moduli.new-9.10_1") != "new moduli\n" {
		t.Errorf("moduli was merged too")
	}
}

func TestMergeConfKeep(t *testing.T) {
	r := confRoot(t)
	out, _, rv := slx(t, &fake{}, "-r", r, "merge-conf", "-k")
	if rv != 0 || !strings.Contains(out, "/etc/ssh/moduli: yours is kept; /etc/ssh/moduli.new-9.10_1 removed.\n") {
		t.Errorf("status %d\n%s", rv, out)
	}
	if readConf(t, r, "etc/ssh/sshd_config") != "Port 22\nPermitRootLogin no\n" || readConf(t, r, "etc/ssh/moduli") != "old moduli\n" ||
		readConf(t, r, "etc/ssh/moduli.new-9.10_1") != "(none)" || readConf(t, r, "etc/ssh/sshd_config.new-9.9_1") != "(none)" {
		t.Errorf("after --keep")
	}
	if out, _, _ := slx(t, &fake{}, "-r", r, "merge-conf"); out != "No configuration file has a new version waiting.\n" {
		t.Errorf("none left: %q", out)
	}
}

// On a terminal each file is asked about.
func TestMergeConfAsks(t *testing.T) {
	r := confRoot(t)
	defer func(f func(io.Reader) bool) { stdinTerminal = f }(stdinTerminal)
	stdinTerminal = func(io.Reader) bool { return true }
	var out, errb strings.Builder
	rv := dispatch(&env{stdin: strings.NewReader("u\n\n"), stdout: &out, stderr: &errb, run: (&fake{}).run}, []string{"-r", r, "merge-conf"})
	if rv != 0 || !strings.Contains(errb.String(), "/etc/ssh/sshd_config: keep yours (k), use the new one (u), or leave both (l)? [l] ") || !strings.Contains(out.String(), "/etc/ssh/sshd_config: the new version is in place") ||
		!strings.Contains(out.String(), "/etc/ssh/moduli: both are left.\n") || strings.Contains(out.String(), "Nothing was changed") {
		t.Errorf("status %d\n%s%s", rv, out.String(), errb.String())
	}
	if readConf(t, r, "etc/ssh/moduli.new-9.10_1") != "new moduli\n" || readConf(t, r, "etc/ssh/sshd_config") != "Port 22\nPermitRootLogin prohibit-password\n" {
		t.Errorf("after the answers")
	}
}

// A configuration file that is a link is not replaced through it.
func TestMergeConfLink(t *testing.T) {
	r := confRoot(t)
	p := filepath.Join(r, "etc/ssh/moduli")
	os.Remove(p)
	os.Symlink("/etc/passwd", p)
	_, stderr, rv := slx(t, &fake{}, "-r", r, "merge-conf", "-u", "/etc/ssh/moduli")
	if rv != exitFailure || !strings.Contains(stderr, "/etc/ssh/moduli is not a regular file") {
		t.Errorf("status %d, %q", rv, stderr)
	}
	if l, _ := os.Readlink(p); l != "/etc/passwd" || readConf(t, r, "etc/ssh/moduli.new-9.10_1") != "new moduli\n" {
		t.Errorf("the link was touched")
	}
}

// What the review found: nothing of the admin's may be lost.
func TestMergeConfKeepsAdminFiles(t *testing.T) {
	r := confRoot(t)
	etc := filepath.Join(r, "etc/ssh")
	// A copy the admin made of a new version is not one; an .old of
	// theirs stays; the mode of theirs is kept.
	os.WriteFile(filepath.Join(etc, "sshd_config.new-9.10_1.bak"), []byte("admin copy\n"), 0o644)
	os.WriteFile(filepath.Join(etc, "sshd_config.old"), []byte("admin old\n"), 0o644)
	os.Chmod(filepath.Join(etc, "sshd_config"), 0o600)
	// Named twice: merged once.
	out, stderr, rv := slx(t, &fake{}, "-r", r, "merge-conf", "-u", "/etc/ssh/sshd_config", "/etc/ssh/sshd_config")
	if rv != 0 || out != "/etc/ssh/sshd_config: the new version is in place; yours is /etc/ssh/sshd_config.old.1.\n" {
		t.Fatalf("status %d, %q, %q", rv, out, stderr)
	}
	fi, _ := os.Stat(filepath.Join(etc, "sshd_config"))
	if readConf(t, r, "etc/ssh/sshd_config.new-9.10_1.bak") != "admin copy\n" || readConf(t, r, "etc/ssh/sshd_config.old") != "admin old\n" ||
		readConf(t, r, "etc/ssh/sshd_config.old.1") != "Port 22\nPermitRootLogin no\n" ||
		readConf(t, r, "etc/ssh/sshd_config") != "Port 22\nPermitRootLogin prohibit-password\n" || fi.Mode().Perm() != 0o600 {
		t.Errorf("after: mode %v", fi.Mode().Perm())
	}
	if got := newVersion.MatchString("9.10_1"); !got || newVersion.MatchString("9.10_1.bak") || newVersion.MatchString("9.10_1~") || newVersion.MatchString("x-1_1") {
		t.Errorf("newVersion")
	}
}

// An answer that is none of k, u, l is asked again.
func TestMergeConfAsksAgain(t *testing.T) {
	r := confRoot(t)
	defer func(f func(io.Reader) bool) { stdinTerminal = f }(stdinTerminal)
	stdinTerminal = func(io.Reader) bool { return true }
	var out, errb strings.Builder
	rv := dispatch(&env{stdin: strings.NewReader("yes\nk\nl\n"), stdout: &out, stderr: &errb, run: (&fake{}).run}, []string{"-r", r, "merge-conf"})
	if rv != 0 || strings.Count(errb.String(), "/etc/ssh/sshd_config: keep yours (k)") != 2 || !strings.Contains(out.String(), "/etc/ssh/sshd_config: yours is kept") {
		t.Errorf("status %d\n%s", rv, out.String())
	}
}

// lateAnswer gives the answer after doing something, as time passes
// between the question and it.
type lateAnswer struct {
	do   func()
	text string
}

func (a *lateAnswer) Read(p []byte) (int, error) {
	if a.do == nil {
		return 0, io.EOF
	}
	a.do()
	a.do = nil
	return copy(p, a.text), nil
}

// The new version was looked at before the question; when somebody who
// may write in its directory puts a link in its place meanwhile, the
// mode and owner of yours are not given to what the link points to.
func TestMergeConfNewSwapped(t *testing.T) {
	defer func(f func(io.Reader) bool) { stdinTerminal = f }(stdinTerminal)
	stdinTerminal = func(io.Reader) bool { return true }
	r := confRoot(t)
	yours, newer := filepath.Join(r, "etc/ssh/moduli"), filepath.Join(r, "etc/ssh/moduli.new-9.10_1")
	os.Chmod(yours, 0o666)
	victim := filepath.Join(t.TempDir(), "shadow")
	os.WriteFile(victim, []byte("host\n"), 0o600)
	in := &lateAnswer{text: "u\n", do: func() {
		os.Remove(newer)
		os.Symlink(victim, newer)
	}}
	var out, errb strings.Builder
	rv := dispatch(&env{stdin: in, stdout: &out, stderr: &errb, run: (&fake{}).run}, []string{"-r", r, "merge-conf", "/etc/ssh/moduli"})
	if fi, err := os.Stat(victim); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the mode of a file elsewhere was changed: %v, %v", fi.Mode().Perm(), err)
	}
	if fi, err := os.Lstat(yours); err != nil || !fi.Mode().IsRegular() || readConf(t, r, "etc/ssh/moduli") != "old moduli\n" {
		t.Errorf("yours was replaced: %v, %v", fi.Mode(), err)
	}
	if _, err := os.Lstat(yours + ".old"); rv != exitFailure || err == nil || !strings.Contains(errb.String(), "/etc/ssh/moduli.new-9.10_1") {
		t.Errorf("status %d, .old there: %v\n%s%s", rv, err == nil, out.String(), errb.String())
	}
}

// A hard link in the place of the new version is a regular file, and
// opens without following anything: the file elsewhere it is does not
// get the mode and owner of yours either.
func TestMergeConfNewHardLink(t *testing.T) {
	defer func(f func(io.Reader) bool) { stdinTerminal = f }(stdinTerminal)
	stdinTerminal = func(io.Reader) bool { return true }
	r := confRoot(t)
	yours, newer := filepath.Join(r, "etc/ssh/moduli"), filepath.Join(r, "etc/ssh/moduli.new-9.10_1")
	os.Chmod(yours, 0o666)
	// On the file system of the root: a hard link does not cross one.
	victim := filepath.Join(r, "shadow")
	os.WriteFile(victim, []byte("host\n"), 0o600)
	in := &lateAnswer{text: "u\n", do: func() {
		os.Remove(newer)
		if err := os.Link(victim, newer); err != nil {
			t.Fatal(err)
		}
	}}
	var out, errb strings.Builder
	rv := dispatch(&env{stdin: in, stdout: &out, stderr: &errb, run: (&fake{}).run}, []string{"-r", r, "merge-conf", "/etc/ssh/moduli"})
	if fi, err := os.Stat(victim); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("the mode of a file elsewhere was changed through a hard link: %v, %v", fi.Mode().Perm(), err)
	}
	if _, err := os.Lstat(yours + ".old"); rv != exitFailure || err == nil || readConf(t, r, "etc/ssh/moduli") != "old moduli\n" ||
		!strings.Contains(errb.String(), "/etc/ssh/moduli.new-9.10_1 is a hard link, the same file as one elsewhere, and is left as it is: copy it over yours by hand to use it\n") {
		t.Errorf("status %d, .old there: %v\n%s%s", rv, err == nil, out.String(), errb.String())
	}
}

// The directory of the file was found in the root directory before the
// question; when it is moved aside meanwhile and a link out of the root
// directory put in its place, the answer is not carried out where the
// link leads.
func TestMergeConfDirSwapped(t *testing.T) {
	defer func(f func(io.Reader) bool) { stdinTerminal = f }(stdinTerminal)
	stdinTerminal = func(io.Reader) bool { return true }
	for _, answer := range []string{"u\n", "k\n"} {
		r := confRoot(t)
		host := filepath.Join(t.TempDir(), "ssh")
		os.Mkdir(host, 0o755)
		os.WriteFile(filepath.Join(host, "moduli"), []byte("host moduli\n"), 0o600)
		os.WriteFile(filepath.Join(host, "moduli.new-9.10_1"), []byte("planted\n"), 0o644)
		in := &lateAnswer{text: answer, do: func() {
			os.Rename(filepath.Join(r, "etc/ssh"), filepath.Join(r, "etc/ssh.aside"))
			os.Symlink(host, filepath.Join(r, "etc/ssh"))
		}}
		var out, errb strings.Builder
		rv := dispatch(&env{stdin: in, stdout: &out, stderr: &errb, run: (&fake{}).run}, []string{"-r", r, "merge-conf", "/etc/ssh/moduli"})
		b, _ := os.ReadFile(filepath.Join(host, "moduli"))
		n, _ := os.ReadFile(filepath.Join(host, "moduli.new-9.10_1"))
		if ents, _ := os.ReadDir(host); string(b) != "host moduli\n" || string(n) != "planted\n" || len(ents) != 2 {
			t.Errorf("%q: changed out of the root directory: %v, moduli %q, new %q (status %d)\n%s%s", answer, ents, b, n, rv, out.String(), errb.String())
		}
		// It is carried out in the directory that was asked about.
		want := map[string]string{"u\n": "new moduli\n", "k\n": "old moduli\n"}[answer]
		if got := readConf(t, r, "etc/ssh.aside/moduli"); rv != exitOK || got != want || readConf(t, r, "etc/ssh.aside/moduli.new-9.10_1") != "(none)" {
			t.Errorf("%q: status %d, the file asked about is %q\n%s%s", answer, rv, got, out.String(), errb.String())
		}
	}
}

// Under -r, a directory of the root that is a link out of it takes no
// merge to the files there.
func TestMergeConfStaysInRoot(t *testing.T) {
	for _, how := range []string{"-k", "-u"} {
		r := confRoot(t)
		host := filepath.Join(t.TempDir(), "ssh")
		if err := os.Rename(filepath.Join(r, "etc/ssh"), host); err != nil {
			t.Fatal(err)
		}
		os.Symlink(host, filepath.Join(r, "etc/ssh"))
		_, stderr, rv := slx(t, &fake{}, "-r", r, "merge-conf", how)
		ents, _ := os.ReadDir(host)
		b, _ := os.ReadFile(filepath.Join(host, "moduli"))
		if len(ents) != 5 || string(b) != "old moduli\n" {
			t.Errorf("%s: changed out of the root directory: %v, moduli %q", how, ents, b)
		}
		if rv != exitFailure || !strings.Contains(stderr, "/etc/ssh/moduli is out of the root directory, through a link") {
			t.Errorf("%s: status %d, %q", how, rv, stderr)
		}
		// A link within the root directory is followed.
		os.Remove(filepath.Join(r, "etc/ssh"))
		os.Rename(host, filepath.Join(r, "etc/real"))
		os.Symlink("real", filepath.Join(r, "etc/ssh"))
		if _, stderr, rv := slx(t, &fake{}, "-r", r, "merge-conf", how); rv != exitOK {
			t.Errorf("%s: within the root directory: status %d, %q", how, rv, stderr)
		}
	}
}

// posixACL is an access list as the kernel keeps it: of tag,
// permissions and id each.
func posixACL(entries ...[3]uint32) []byte {
	acl := binary.LittleEndian.AppendUint32(nil, 2)
	for _, e := range entries {
		acl = binary.LittleEndian.AppendUint16(acl, uint16(e[0]))
		acl = binary.LittleEndian.AppendUint16(acl, uint16(e[1]))
		acl = binary.LittleEndian.AppendUint32(acl, e[2])
	}
	return acl
}

// Yours has no access list and the directory has a default one: the new
// version, made there, got a list from it, and does not keep it in the
// place of yours.
func TestMergeConfNoACLOfTheDirectory(t *testing.T) {
	r := confRoot(t)
	dir := filepath.Join(r, "etc/ssh")
	yours, newer := filepath.Join(dir, "moduli"), filepath.Join(dir, "moduli.new-9.10_1")
	// The group reads yours; user 33, who is not in it, does not.
	os.Chmod(yours, 0o640)
	// user::rwx, user:UID:r-x, group::r-x, mask::r-x, other::---
	def := posixACL([3]uint32{0x01, 7, 0xffffffff}, [3]uint32{0x02, 5, uint32(os.Getuid())}, [3]uint32{0x04, 5, 0xffffffff}, [3]uint32{0x10, 5, 0xffffffff}, [3]uint32{0x20, 0, 0xffffffff})
	if err := unix.Setxattr(dir, "system.posix_acl_default", def, 0); err != nil {
		t.Skipf("no access lists on this file system: %v", err)
	}
	os.Remove(newer)
	os.WriteFile(newer, []byte("new moduli\n"), 0o644)
	buf := make([]byte, 256)
	if _, err := unix.Getxattr(newer, "system.posix_acl_access", buf); err != nil {
		t.Skipf("the new version got no list from the directory: %v", err)
	}
	if out, stderr, rv := slx(t, &fake{}, "-r", r, "merge-conf", "-u", "/etc/ssh/moduli"); rv != exitOK {
		t.Fatalf("status %d, %q, %q", rv, out, stderr)
	}
	fi, _ := os.Stat(yours)
	if n, err := unix.Getxattr(yours, "system.posix_acl_access", buf); err == nil || fi.Mode().Perm() != 0o640 || readConf(t, r, "etc/ssh/moduli") != "new moduli\n" {
		t.Errorf("the new version in place has mode %v and the list %x: user 33 reads it, and could not read yours", fi.Mode().Perm(), buf[:max(n, 0)])
	}
}

// With an access list (ACL) on yours, the group's bits of its mode are
// the mask: the new version gets the list too, not a mode that lets
// the file's group in.
func TestMergeConfKeepsACL(t *testing.T) {
	r := confRoot(t)
	yours := filepath.Join(r, "etc/ssh/moduli")
	os.Chmod(yours, 0o600)
	// user::rw-, user:UID:rw-, group::---, mask::rw-, other::---
	acl := binary.LittleEndian.AppendUint32(nil, 2)
	for _, e := range [][3]uint32{{0x01, 6, 0xffffffff}, {0x02, 6, uint32(os.Getuid())}, {0x04, 0, 0xffffffff}, {0x10, 6, 0xffffffff}, {0x20, 0, 0xffffffff}} {
		acl = binary.LittleEndian.AppendUint16(acl, uint16(e[0]))
		acl = binary.LittleEndian.AppendUint16(acl, uint16(e[1]))
		acl = binary.LittleEndian.AppendUint32(acl, e[2])
	}
	if err := unix.Setxattr(yours, "system.posix_acl_access", acl, 0); err != nil {
		t.Skipf("no access lists on this file system: %v", err)
	}
	if fi, _ := os.Stat(yours); fi.Mode().Perm() != 0o660 {
		t.Fatalf("the mode with the list is %v", fi.Mode().Perm())
	}
	if out, stderr, rv := slx(t, &fake{}, "-r", r, "merge-conf", "-u", "/etc/ssh/moduli"); rv != exitOK {
		t.Fatalf("status %d, %q, %q", rv, out, stderr)
	}
	got := make([]byte, 256)
	n, err := unix.Getxattr(yours, "system.posix_acl_access", got)
	if err != nil || !bytes.Equal(got[:n], acl) {
		fi, _ := os.Stat(yours)
		t.Errorf("the new version has mode %v and no list, or another: the group of the file was kept out by yours (%v, %x)", fi.Mode().Perm(), err, got[:max(n, 0)])
	}
	if readConf(t, r, "etc/ssh/moduli") != "new moduli\n" || readConf(t, r, "etc/ssh/moduli.old") != "old moduli\n" {
		t.Errorf("not merged")
	}
	if n, err := unix.Getxattr(yours+".old", "system.posix_acl_access", got); err != nil || !bytes.Equal(got[:n], acl) {
		t.Errorf("yours lost its list: %v", err)
	}
}

// The new version is a regular file when it is listed; a pipe put in
// its place before it is compared, while an earlier question waits,
// does not have diff wait for somebody to write into it.
func TestMergeConfPipeNotCompared(t *testing.T) {
	defer func(f func(io.Reader) bool) { stdinTerminal = f }(stdinTerminal)
	stdinTerminal = func(io.Reader) bool { return true }
	r := confRoot(t)
	newer := filepath.Join(r, "etc/ssh/moduli.new-9.10_1")
	in := &lateAnswer{text: "l\n", do: func() {
		os.Remove(newer)
		if err := unix.Mkfifo(newer, 0o644); err != nil {
			t.Fatal(err)
		}
	}}
	var out, errb strings.Builder
	done := make(chan int, 1)
	go func() {
		done <- dispatch(&env{stdin: in, stdout: &out, stderr: &errb, run: (&fake{}).run}, []string{"-r", r, "merge-conf"})
	}()
	select {
	case rv := <-done:
		if rv != exitOK || !strings.Contains(out.String(), "/etc/ssh/moduli: cannot be compared with /etc/ssh/moduli.new-9.10_1 here (/etc/ssh/moduli.new-9.10_1 is not a regular file)") ||
			!strings.Contains(out.String(), "/etc/ssh/moduli: both are left.\n") {
			t.Errorf("status %d\n%s%s", rv, out.String(), errb.String())
		}
	case <-time.After(5 * time.Second):
		// Let the diff that waits go, and the test end.
		if f, err := os.OpenFile(newer, os.O_WRONLY|unix.O_NONBLOCK, 0); err == nil {
			f.Close()
		}
		<-done
		t.Errorf("merge-conf waited for a pipe in the place of the new version")
	}
}

// What diff prints of the two files goes to a terminal with its
// control characters, but the tab, as "?"; into a pipe as it is.
func TestMergeConfDiffOnTerminal(t *testing.T) {
	r := confRoot(t)
	os.WriteFile(filepath.Join(r, "etc/ssh/moduli.new-9.10_1"), []byte("new\tmoduli\x1b[2J\x1b]0;title\a\n"), 0o644)
	if out, _, _ := slx(t, &fake{}, "-r", r, "merge-conf", "/etc/ssh/moduli"); !strings.Contains(out, "+new\tmoduli\x1b[2J\x1b]0;title\a\n") {
		t.Errorf("in a pipe: %q", out)
	}
	onTerminal(t, 0)
	out, _, _ := slx(t, &fake{}, "-r", r, "--no-color", "merge-conf", "/etc/ssh/moduli")
	if strings.ContainsAny(out, "\x1b\a") || !strings.Contains(out, "-old moduli\n+new\tmoduli?[2J?]0;title?\n") {
		t.Errorf("on a terminal: %q", out)
	}
}

// aclRoot is confRoot with an access list on /etc/ssh/moduli that keeps
// its group out and lets a named user in: its mode reads 0660.
func aclRoot(t *testing.T) string {
	t.Helper()
	r := confRoot(t)
	yours := filepath.Join(r, "etc/ssh/moduli")
	os.Chmod(yours, 0o600)
	acl := posixACL([3]uint32{0x01, 6, 0xffffffff}, [3]uint32{0x02, 6, uint32(os.Getuid())}, [3]uint32{0x04, 0, 0xffffffff}, [3]uint32{0x10, 6, 0xffffffff}, [3]uint32{0x20, 0, 0xffffffff})
	if err := unix.Setxattr(yours, "system.posix_acl_access", acl, 0); err != nil {
		t.Skipf("no access lists on this file system: %v", err)
	}
	return r
}

// When the access list of yours cannot be given to the new version, the
// new version is not left with the mode of yours, whose group bits are
// the mask of the list: open to a group that yours keeps out.
func TestMergeConfACLFailsClosed(t *testing.T) {
	defer func(f func(int, []byte) error) { setACL = f }(setACL)
	setACL = func(int, []byte) error { return unix.EPERM }
	r := aclRoot(t)
	_, stderr, rv := slx(t, &fake{}, "-r", r, "merge-conf", "-u", "/etc/ssh/moduli")
	if rv != exitFailure || !strings.Contains(stderr, "its access list (ACL) cannot be given to /etc/ssh/moduli.new-9.10_1") {
		t.Errorf("status %d, %q", rv, stderr)
	}
	if fi, err := os.Stat(filepath.Join(r, "etc/ssh/moduli.new-9.10_1")); err != nil {
		t.Errorf("the new version is gone: %v", err)
	} else if fi.Mode().Perm()&0o070 != 0 {
		t.Errorf("the new version is left with mode %v: its group may read and write it", fi.Mode().Perm())
	}
	if readConf(t, r, "etc/ssh/moduli") != "old moduli\n" {
		t.Errorf("yours was replaced")
	}
}

// A merge that stops before the new version is in place leaves the two
// files as they were: no FILE.old, and not one more for each try.
func TestMergeConfFailureLeavesNoOld(t *testing.T) {
	defer func(f func(int, []byte) error) { setACL = f }(setACL)
	setACL = func(int, []byte) error { return unix.EPERM }
	r := aclRoot(t)
	for range 2 {
		if _, stderr, rv := slx(t, &fake{}, "-r", r, "merge-conf", "-u", "/etc/ssh/moduli"); rv != exitFailure {
			t.Fatalf("status %d, %q", rv, stderr)
		}
	}
	ents, _ := os.ReadDir(filepath.Join(r, "etc/ssh"))
	var names []string
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), "moduli") {
			names = append(names, e.Name())
		}
	}
	if strings.Join(names, " ") != "moduli moduli.new-9.10_1" || readConf(t, r, "etc/ssh/moduli") != "old moduli\n" {
		t.Errorf("left after two merges that failed: %v", names)
	}
}

// A directory on the way that the user may pass but not read is said
// as that, not as a link out of the root directory.
func TestMergeConfDirectoryNotReadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads any directory")
	}
	r := confRoot(t)
	etc := filepath.Join(r, "etc")
	os.Chmod(etc, 0o311)
	defer os.Chmod(etc, 0o755)
	_, stderr, rv := slx(t, &fake{}, "-r", r, "merge-conf", "-u", "/etc/ssh/moduli")
	if rv != exitFailure || strings.Contains(stderr, "out of the root directory") || !strings.Contains(stderr, "/etc/ssh/moduli: ") || !strings.Contains(stderr, "permission denied") {
		t.Errorf("status %d, %q", rv, stderr)
	}
	if readConf(t, r, "etc/ssh/moduli") != "old moduli\n" {
		t.Errorf("merged all the same")
	}
}
