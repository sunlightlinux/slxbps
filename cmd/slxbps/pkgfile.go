package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"strings"
	"sync"
	"syscall"

	"github.com/sunlightlinux/slxbps/internal/statefile"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// A package file of the cache, or one that slxbps kept, is opened by
// openPackage: another user may write the cache in use, and a FIFO in
// the place of the file that was there a moment ago is not waited on,
// nor is a link followed that was not there either.
func openPackage(file string) (*os.File, error) { return statefile.Open(file) }

// fileID is a file as it was at a moment: one that is written to since,
// or replaced, has another. The time of the change is the kernel's, and
// is not for a user to set.
type fileID struct {
	dev, ino     uint64
	size         int64
	mtime, ctime syscall.Timespec
}

// remembered is what find makes of the file: read once in a run of this
// command, however often it is asked.
func remembered[T any](seen *sync.Map, f *os.File, find func(io.Reader) T) (T, error) {
	var none T
	fi, err := f.Stat()
	if err != nil {
		return none, err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return find(f), nil
	}
	id := fileID{uint64(st.Dev), st.Ino, st.Size, st.Mtim, st.Ctim}
	if v, ok := seen.Load(id); ok {
		return v.(T), nil
	}
	v := find(f)
	seen.Store(id, v)
	return v, nil
}

var digests, damages sync.Map

type digestOf struct {
	sum [sha256.Size]byte
	err error
}

// packageDigest is the SHA-256 of such a file.
func packageDigest(file string) ([sha256.Size]byte, error) {
	f, err := openPackage(file)
	if err != nil {
		return [sha256.Size]byte{}, err
	}
	defer f.Close()
	d, err := remembered(&digests, f, func(r io.Reader) (d digestOf) {
		s := sha256.New()
		_, d.err = io.Copy(s, r)
		s.Sum(d.sum[:0])
		return d
	})
	if err == nil {
		err = d.err
	}
	return d.sum, err
}

// hasDigest says whether such a file is there and has the SHA-256 sum,
// in hexadecimal.
func hasDigest(file, sum string) bool {
	d, err := packageDigest(file)
	return err == nil && hex.EncodeToString(d[:]) == sum
}

// readWhole reads such a file to its end, as the unpacking of it does,
// and says why that cannot be done. The properties and the list of files
// are at the start, and tell nothing of what follows them.
func readWhole(file string) error {
	f, err := openPackage(file)
	if err != nil {
		return err
	}
	defer f.Close()
	return damageOf(f)
}

// whyUnreadable is the reason of an error of readWhole, for the user:
// the words of libarchive where there are any, and not the text of an
// errno, which is about something else ("Invalid argument").
func whyUnreadable(err error) string {
	if text := xbps.ArchiveErrorText(err); text != "" {
		return text
	}
	if errors.Is(err, fs.ErrPermission) {
		return "permission denied"
	}
	return "it is not a package that can be read"
}

// damaged says whether the file is there and no package any more. One
// that is not for this user to read may be as it should.
func damaged(file string) bool {
	err := readWhole(file)
	return err != nil && !errors.Is(err, fs.ErrPermission) && !errors.Is(err, fs.ErrNotExist)
}

type damage struct{ err error }

func damageOf(f *os.File) error {
	d, err := remembered(&damages, f, func(r io.Reader) damage { return damage{readArchive(r)} })
	if err == nil {
		err = d.err
	}
	return err
}

func readArchive(r io.Reader) error {
	a, err := xbps.NewArchive(r)
	if err != nil {
		return err
	}
	defer a.Close()
	props := false
	for {
		hdr, err := a.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		props = props || strings.TrimPrefix(hdr.Name, ".") == "/props.plist"
		if _, err := io.Copy(io.Discard, a); err != nil {
			return err
		}
	}
	if !props {
		return errors.New("it has no props.plist")
	}
	return nil
}
