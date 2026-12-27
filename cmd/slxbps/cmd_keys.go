package main

import (
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// The keys of repositories that were accepted are files of the
// package database's directory, <metadir>/keys/<fingerprint>.plist,
// written when the question "import this key?" is answered yes. A
// package is installed when its signature was made with the key its
// repository declares and that key is here. No tool of XBPS lists
// them or takes one away.

// jsonKey is an accepted key.
type jsonKey struct {
	Fingerprint string `json:"fingerprint"` // the name of its file: as XBPS shows it
	SHA256      string `json:"sha256"`      // of the key itself; empty when it cannot be read
	Bits        int    `json:"bits"`
	SignedBy    string `json:"signed_by"`
	// State is "ok"; "mismatch" when the key in the file is not the
	// one its name says, which XBPS does not look at; "too-short", of
	// less than 1024 bits, which verifies nothing; "unreadable".
	State        string   `json:"state"`
	Repositories []string `json:"repositories"` // those enabled whose index declares it
}

// maxKeyFile is how large a key file is read: one of an RSA key of
// 16384 bits is under 4 KiB.
const maxKeyFile = 64 << 10

var fingerprintRE = regexp.MustCompile(`^[0-9a-f]{2}(:[0-9a-f]{2}){15}$`)

// readKey reads the key file of a fingerprint.
func readKey(dir, fp string) jsonKey {
	k := jsonKey{Fingerprint: fp, State: "unreadable", Repositories: []string{}}
	// Read as the tools read it, a link followed and a compressed
	// file taken: a key they would use is not to be called unreadable
	// here.
	path := filepath.Join(dir, fp+".plist")
	if fi, err := os.Stat(path); err != nil || !fi.Mode().IsRegular() || fi.Size() > maxKeyFile {
		return k
	}
	d, err := plist.DictFromFile(path)
	if err != nil {
		return k
	}
	k.SignedBy, _ = d.GetString("signature-by")
	pemKey, _ := d.Get("public-key").(plist.Data)
	block, _ := pem.Decode(pemKey)
	if block == nil {
		return k
	}
	pub, err := x509.ParsePKIXPublicKey(block.Bytes)
	if err != nil {
		return k
	}
	key, ok := pub.(*rsa.PublicKey)
	if !ok {
		return k
	}
	sum := sha256.Sum256(block.Bytes)
	k.SHA256, k.Bits = hex.EncodeToString(sum[:]), key.N.BitLen()
	k.State = "ok"
	if k.Bits < xbps.MinRSABits {
		k.State = "too-short"
	}
	if xbps.Pubkey2fp(pemKey) != fp {
		k.State = "mismatch"
	}
	return k
}

// acceptedKeys lists the key files, by fingerprint, each with the
// enabled repositories whose index, as last fetched, declares it.
func acceptedKeys(h *xbps.Handle) ([]jsonKey, error) {
	dir := filepath.Join(h.Metadir, "keys")
	entries, err := os.ReadDir(dir)
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	used := map[string][]string{}
	h.RpoolForeach(func(r *xbps.Repo, _ *bool) int {
		if declared, ok := r.Idxmeta.Get("public-key").(plist.Data); ok {
			if fp := xbps.Pubkey2fp(declared); fp != "" {
				used[fp] = append(used[fp], redactURL(r.URI))
			}
		}
		return 0
	})
	keys := []jsonKey{}
	for _, en := range entries {
		fp, ok := strings.CutSuffix(en.Name(), ".plist")
		if !ok || !fingerprintRE.MatchString(fp) {
			continue
		}
		k := readKey(dir, fp)
		if u := used[fp]; u != nil {
			k.Repositories = u
		}
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i].Fingerprint < keys[j].Fingerprint })
	return keys, nil
}

func init() {
	register(&command{
		name: "list-keys", alias: "lk", group: "Repositories",
		summary: "List the repository keys that were accepted",
		long: "Lists the keys of repositories that were accepted on this system: a\n" +
			"package is installed from a remote repository when its signature was\n" +
			"made with one of them. Each with its fingerprint as XBPS shows it when\n" +
			"it asks, the size of the key, who it says it is, and the enabled\n" +
			"repositories whose index declares it. With --verbose, the SHA-256 of the\n" +
			"key as well.\n" +
			"\n" +
			"A key whose file holds another key than its name says is marked\n" +
			"\"mismatch\", and the command fails: XBPS does not look, and would verify\n" +
			"packages with whatever key the file has. So it does for one of less than\n" +
			"1024 bits, marked \"too-short\": xbps-install verifies nothing with it (that\n" +
			"of the C xbps does), and no package signed with it is installed.",
		json: true, reads: true,
		run: func(e *env, _ []string) int {
			h, err := e.handle()
			if err != nil {
				e.errorf("%v", err)
				return exitFailure
			}
			keys, err := acceptedKeys(h)
			if err != nil {
				e.errorf("%v", err)
				return exitFailure
			}
			rv := exitOK
			for _, k := range keys {
				if k.State != "ok" {
					rv = exitFailure
				}
			}
			if e.opts.has("json") {
				if jrv := e.jsonOut(keys); jrv != exitOK {
					return jrv
				}
				return rv
			}
			if len(keys) == 0 {
				e.printf("No key was accepted.\n")
				return rv
			}
			header := []string{"FINGERPRINT", "BITS", "STATE", "SIGNED BY", "REPOSITORIES"}
			if e.opts.has("verbose") {
				header = append(header, "SHA256")
			}
			rows := make([][]string, 0, len(keys))
			for _, k := range keys {
				bits, by := "-", strings.ReplaceAll(plain(xbps.SignerShown(k.SignedBy)), "\t", " ")
				if k.Bits > 0 {
					bits = strconv.Itoa(k.Bits)
				}
				if by == "" {
					by = "-"
				}
				row := []string{k.Fingerprint, bits, k.State, by, strconv.Itoa(len(k.Repositories))}
				if e.opts.has("verbose") {
					row = append(row, k.SHA256)
				}
				rows = append(rows, row)
			}
			e.table(header, rows)
			for _, k := range keys {
				for _, u := range k.Repositories {
					e.sayf("\n%s signs %s", k.Fingerprint, u)
				}
			}
			for _, k := range keys {
				if len(k.Repositories) > 0 {
					e.printf("\n")
					break
				}
			}
			return rv
		},
	}, &command{
		dry:  true,
		name: "remove-key", alias: "rk", group: "Repositories", operand: "FINGERPRINT",
		summary: "Stop trusting a repository key",
		long: "Removes an accepted key, named by its fingerprint as \"list-keys\" shows\n" +
			"it. Packages of a remote repository signed with it are then refused, cached\n" +
			"ones too, until the key is accepted again: XBPS asks when the index of\n" +
			"such a repository is next fetched.",
		min: 1, max: 1,
		run: func(e *env, a []string) int {
			fp := strings.ToLower(a[0])
			if !fingerprintRE.MatchString(fp) {
				e.errorf("remove-key: %s is not a fingerprint: 16 pairs of hexadecimal digits with colons between, as \"slxbps list-keys\" shows", a[0])
				return exitUsage
			}
			h, err := e.handle()
			if err != nil {
				e.errorf("%v", err)
				return exitFailure
			}
			if !e.opts.has("dry-run") {
				if rv := e.writable(h.Metadir); rv != exitOK {
					return rv
				}
				unlock, rv := e.lockForChange()
				if rv != exitOK {
					return rv
				}
				defer unlock()
			}
			keys, err := acceptedKeys(h)
			if err != nil {
				e.errorf("%v", err)
				return exitFailure
			}
			var key *jsonKey
			for i := range keys {
				if keys[i].Fingerprint == fp {
					key = &keys[i]
				}
			}
			if key == nil {
				e.errorf("remove-key: no accepted key %s", fp)
				return int(syscall.ENOENT)
			}
			// Of a local repository XBPS asks no signature.
			for _, u := range key.Repositories {
				if xbps.IsRemote(u) {
					e.sayf("%s is signed with it: its packages will be refused until the key is accepted again.\n", u)
				}
			}
			file := filepath.Join(h.Metadir, "keys", fp+".plist")
			if fi, err := os.Lstat(file); err == nil && fi.IsDir() {
				e.errorf("remove-key: %s is a directory, not a key", file)
				return exitFailure
			}
			if e.opts.has("dry-run") {
				e.printf("The key %s would be removed.\n", fp)
				return exitOK
			}
			if !confirm(e, "Remove the key "+fp+"?") {
				e.printf("Nothing was changed.\n")
				return exitOK
			}
			if err := os.Remove(file); err != nil {
				e.errorf("remove-key: %v", err)
				return exitFailure
			}
			e.printf("Removed the key %s.\n", fp)
			return exitOK
		},
	})
}
