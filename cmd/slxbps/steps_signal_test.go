package main

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// A command of several steps that is asked to stop in one of them, or as
// one ends, runs no further step, and no tool but what puts back the marks
// it took off. A step ended by a signal that did not come here fails.
func TestSignalInACommandOfSteps(t *testing.T) {
	// Each run is written down. The first that has $WHEN in it, after one
	// that has $AFTER, is ended, or ends as slxbps gets the signal.
	const tool = `#!/bin/sh
line="${0##*/} $*"
seen=y
[ -z "$AFTER" ] || grep -q -e "$AFTER" $R/calls 2>/dev/null || seen=
echo "$line" >>$R/calls
case " $line " in
*"$WHEN"*)
	if [ "$seen" ] && [ ! -e $R/once ]; then
		: >$R/once
		case $TO in
		slxbps) (exec >/dev/null 2>&1; sleep 0.05; kill -$NR $PPID) & ;;
		both) (exec >/dev/null 2>&1; sleep 0.05; kill -$NR $$; sleep 0.1; kill -$NR $PPID) & ;;
		tool) (exec >/dev/null 2>&1; sleep 0.05; kill -$NR $$) & ;;
		esac
		[ $TO = over ] || exec sleep $SLEEP >/dev/null 2>&1
	fi ;;
esac
eval "$DO"
exit 0
`
	const there = `case $line in xbps-query*"-p pkgver"*) for a; do :; done; echo "$a" ;; esac`
	held := func(t *testing.T, r, pkgver string) string {
		db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
		data, _ := os.ReadFile(db)
		os.WriteFile(db, []byte(strings.Replace(string(data), "<key>pkgver</key><string>"+pkgver, "<key>hold</key><true/><key>pkgver</key><string>"+pkgver, 1)), 0o644)
		return r
	}
	// To go back, a, on hold, and b change their version, n is removed and
	// a marked automatic.
	back := func(t *testing.T) string {
		r := root(t, "a-1.0_1 +auto", "b-1.0_1 a")
		if _, stderr, rv := slx(t, &fake{}, "-r", r, "history", "--snapshot"); rv != 0 {
			t.Fatal(stderr)
		}
		setPkgdb(t, r, "a-1.1_1", "b-1.1_1 a", "n-1.0_1 a")
		return held(t, r, "a-1.1_1")
	}
	alts := func(t *testing.T) string {
		r := root(t, "a-1.0_1", "b-1.0_1")
		db := filepath.Join(r, "var/db/xbps/pkgdb-0.38.plist")
		data, _ := os.ReadFile(db)
		os.WriteFile(db, []byte(strings.Replace(string(data), "<dict>", "<dict><key>_XBPS_ALTERNATIVES_</key><dict>"+
			"<key>F</key><array><string>a</string><string>b</string></array><key>G</key><array><string>a</string><string>b</string></array></dict>", 1)), 0o644)
		os.WriteFile(filepath.Join(r, "sel"), []byte("package a\npackage b\nalternative F b\nalternative G b\n"), 0o644)
		return r
	}
	rsaKey, err := rsa.GenerateKey(rand.Reader, 1024)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XBPS_ARCH", "x86_64")
	repo := func(t *testing.T) string {
		r := root(t, "a-1.0_1")
		dir := filepath.Join(r, "repo")
		os.Mkdir(dir, 0o755)
		indexDir(t, dir, "gone-1_1", "a-1.0_1")
		for _, p := range []string{"a-1.0_1", "new-1_1"} {
			binpkg(t, filepath.Join(dir, p+".noarch.xbps"), p, "noarch")
		}
		os.WriteFile(filepath.Join(r, "key.pem"), pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(rsaKey)}), 0o600)
		return r
	}
	// One whose index is right, the package without a signature.
	unsigned := func(t *testing.T) string {
		r := repo(t)
		dir := filepath.Join(r, "repo")
		os.Remove(filepath.Join(dir, "new-1_1.noarch.xbps"))
		digest, _ := fileDigest(filepath.Join(dir, "a-1.0_1.noarch.xbps"))
		fixtureSums = map[string]string{"a-1.0_1": hex.EncodeToString(digest[:])}
		defer func() { fixtureSums = nil }()
		pub, _ := x509.MarshalPKIXPublicKey(&rsaKey.PublicKey)
		meta := plist.NewDict()
		meta.Set("public-key", plist.Data(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: pub})))
		writeRepoMeta(t, dir, plist.Externalize(meta), "a-1.0_1")
		return r
	}
	const update = `case $line in *" -n "*xbps) echo "xbps-1.1_1 update noarch /repo 1 1" ;; *" -u "*) : >$R/self ;; xbps-install*) [ -e $R/self ] || exit 16 ;; esac`
	const (
		takeback = "history|--takeback|1"
		index    = "index|--sign-key|ROOT/key.pem|--signed-by|Me|ROOT/repo"
	)
	for _, c := range []struct {
		what, line  string
		root        func(*testing.T) string
		do          string
		when, after string
		stopped     string // the tools run, by a word of each
		over        string // those when the step had done its part
		alone       string // those when only the tool was ended
	}{
		{"takeback, asking which goes first", takeback, back, there, " -n ", "", "-p pkgver -- a-|-p pkgver -- b-|install -n", "", ""},
		{"takeback, taking the hold off", takeback, back, there, " unhold ", "", "-p pkgver -- a-|-p pkgver -- b-|install -n|-m unhold|-m hold", "", ""},
		{"takeback, the first step", takeback, back, there, "install -r", "", "-p pkgver -- a-|-p pkgver -- b-|install -n|-m unhold|install -r|-m hold", "", ""},
		{"takeback, the second step", takeback, back, there, "remove -r", "", "-p pkgver -- a-|-p pkgver -- b-|install -n|-m unhold|install -r|remove -r|-m hold", "-p pkgver -- a-|-p pkgver -- b-|install -n|-m unhold|install -r|remove -r|-m auto|-m unhold", ""},
		{"takeback, the marks", takeback, back, there, " auto ", "", "-p pkgver -- a-|-p pkgver -- b-|install -n|-m unhold|install -r|remove -r|-m auto|-m unhold", "-p pkgver -- a-|-p pkgver -- b-|install -n|-m unhold|install -r|remove -r|-m auto|-m unhold", ""},
		{"undo, the first step", "history|--undo", back, there, "install -r", "", "-p pkgver -- a-|-p pkgver -- b-|install -n|-m unhold|install -r|-m hold", "", ""},
		{"revert, its step", "history|--revert|4", revertRoot, there, "install -r", "", "-p pkgver -- a-|install -r", "", ""},
		{"revert, asking whether the removal can be", "history|--revert|2", revertRoot, there, "remove -n", "", "remove -n", "", ""},
		{"downgrade, the index of the file kept", "downgrade|a", versionsRoot, "", "rindex", "", "-p pkgver -- a-|rindex -a", "", ""},
		{"downgrade, its step", "downgrade|a", versionsRoot, "", "install -r", "", "-p pkgver -- a-|rindex -a|-m unhold|install -r|-m hold", "-p pkgver -- a-|rindex -a|-m unhold|install -r", ""},
		{"import, the first alternative", "import|ROOT/sel", alts, "", " F ", "", "-g F ", "", "-g F |-g G "},
		{"check --reinstall, installing", "check|--reinstall", func(t *testing.T) string { return held(t, root(t, "a-1.0_1", "b-1.0_1"), "a-1.0_1") },
			there + `; case $line in *" -a") echo "ERROR: a: files check FAILED." >&2; exit 1 ;; esac`, "install -r", "", "pkgdb -r R -a|-p pkgver -- a-|-m unhold|install -r|-m hold", "", ""},
		{"index, what is gone", index, repo, "", " -c ", "", " -c ", "", ""},
		{"index, what is new", index, repo, "", " -a ", "", " -c | -a ", "", ""},
		{"index, signing it", index, repo, "", " -s ", "", " -c | -a | -s ", "", ""},
		{"index, signing the packages", index, unsigned, "", " -S ", "", " -s | -S ", "", ""},
		{"self-update, the first run", "-R|/repo|install|b", nil, update, " b ", "", " b ", "", ""},
		{"self-update, whether there is one", "-R|/repo|install|b", nil, update, " -n ", "", " b | -n ", "", ""},
		{"self-update", "-R|/repo|install|b", nil, update, " -u xbps ", "", " b | -n | -u ", "", ""},
		{"self-update, the run after it", "-R|/repo|install|b", nil, update, " b ", "-u xbps", " b | -n | -u | b ", "", ""},
		{"configure-pending", "configure-pending", nil, "", "reconfigure", "", "reconfigure", "", ""},
	} {
		for _, sig := range []syscall.Signal{syscall.SIGTERM, syscall.SIGHUP} {
			for _, to := range []string{"slxbps", "both", "over", "tool"} {
				var r string
				if c.root != nil {
					r = c.root(t)
				} else {
					r = root(t, "a-1.0_1")
				}
				tools := t.TempDir()
				for _, n := range []string{"xbps-query", "xbps-install", "xbps-remove", "xbps-pkgdb", "xbps-rindex", "xbps-alternatives", "xbps-reconfigure"} {
					os.WriteFile(filepath.Join(tools, n), []byte(tool), 0o755)
				}
				cmd := exec.Command(os.Args[0], "-test.run=^TestSignalEndsAListOfTools$")
				cmd.Env = append(os.Environ(), "SLXBPS_TEST_LIST=-r|"+r+"|-y|"+strings.ReplaceAll(c.line, "ROOT", r), "SLXBPS_TOOLS="+tools, "R="+r,
					"NR="+fmt.Sprint(int(sig)), "WHEN="+c.when, "AFTER="+c.after, "DO="+c.do, "TO="+to, "SLEEP=20")
				if c.when == " auto " {
					// It is not told of the signal, and gets to its end.
					cmd.Env = append(cmd.Env, "SLEEP=1")
				}
				start := time.Now()
				said, _ := cmd.CombinedOutput()
				what := fmt.Sprintf("%s, %v to %s", c.what, sig, to)
				data, _ := os.ReadFile(filepath.Join(r, "calls"))
				calls := strings.Split(strings.TrimSpace(strings.ReplaceAll(string(data), r, "R")), "\n")
				want := map[string]string{"tool": c.alone, "over": c.over}[to]
				if want == "" {
					want = c.stopped
				}
				words := strings.Split(want, "|")
				right := len(calls) == len(words)
				for i := 0; right && i < len(calls); i++ {
					right = strings.Contains(calls[i]+" ", words[i])
				}
				if !right {
					t.Errorf("%s: ran %q, want %q; said %q", what, calls, words, said)
				}
				// Ended by the signal itself, or with the status for it.
				st := cmd.ProcessState.Sys().(syscall.WaitStatus)
				if !(st.Signaled() && st.Signal() == sig || st.ExitStatus() == 128+int(sig) || to == "tool" && st.ExitStatus() == exitFailure && strings.Contains(string(said), "xbps-rindex failed with")) {
					t.Errorf("%s: %v, said %q", what, cmd.ProcessState, said)
				}
				if d := time.Since(start); d > 15*time.Second {
					t.Errorf("%s: ended after %v", what, d)
				}
			}
		}
	}
}

// A dry run that ends by itself with a status above 128, an error number
// or what a wrapper made of a signal, has answered: no. Only one that a
// signal ended has not.
func TestStatusAbove128IsAnAnswer(t *testing.T) {
	noToolEnded()
	t.Cleanup(noToolEnded)
	for _, c := range []struct{ end, ran string }{
		{"exit 129", "install -n|remove -n|remove -r|install -r"},
		{"kill -TERM $$", "install -n"},
	} {
		r := root(t, "a-1.0_1", "b-1.0_1 a")
		if _, stderr, rv := slx(t, &fake{}, "-r", r, "history", "--snapshot"); rv != 0 {
			t.Fatal(stderr)
		}
		setPkgdb(t, r, "a-1.1_1", "b-1.1_1 a", "n-1.0_1 a")
		dir := t.TempDir()
		for _, n := range []string{"xbps-query", "xbps-install", "xbps-remove", "xbps-pkgdb", "xbps-rindex", "xbps-reconfigure"} {
			os.WriteFile(filepath.Join(dir, n), []byte("#!/bin/sh\nline=\"${0##*/} $*\"\n"+
				"case $line in xbps-query*\"-p pkgver\"*) for a; do :; done; echo \"$a\"; exit ;; esac\n"+
				"echo \"$line\" >>"+r+"/calls\ncase $line in \"xbps-install -n\"*) "+c.end+" ;; esac\nexit 0\n"), 0o755)
		}
		t.Setenv("SLXBPS_TOOLS", dir)
		var errb strings.Builder
		e := &env{stdin: strings.NewReader(""), stdout: io.Discard, stderr: &errb, run: runTool}
		rv := dispatch(e, []string{"-r", r, "-y", "--no-history", "history", "--takeback", "1"})
		data, _ := os.ReadFile(filepath.Join(r, "calls"))
		calls, words := strings.Split(strings.TrimSpace(string(data)), "\n"), strings.Split(c.ran, "|")
		right := len(calls) == len(words)
		for i := 0; right && i < len(calls); i++ {
			right = strings.Contains(calls[i], words[i])
		}
		if !right || (c.end != "exit 129") != (rv == 128+int(syscall.SIGTERM)) {
			t.Errorf("%s: status %d, ran %q, want %q; %s", c.end, rv, calls, words, errb.String())
		}
	}
}
