// Package statefile reads the files that slxbps keeps under a root
// directory, those of /var/db/slxbps and etc/slxbps.conf, and has the
// names of the first on the disk (SyncDir). The root directory may be one
// that another user can write, a container's say: what stands there under
// the name of such a file is not always one.
package statefile

import (
	"errors"
	"fmt"
	"io"
	"os"
	"syscall"
)

// Open opens a regular file to read, and nothing else: a FIFO, which
// nobody may ever write to, is not waited on. No link is followed, one
// that root made neither: the files of the state are replaced whole, by
// a new file of the same name, so that a link would be gone, and what
// it led to left behind, with the first change. The directories may be
// links of root's, to another disk say.
func Open(path string) (*os.File, error) {
	return OpenLinked(path, func(string) bool { return false })
}

// OpenLinked is Open for a file that somebody else than slxbps writes,
// and may keep elsewhere: it is read through a link that follow takes.
func OpenLinked(path string, follow func(path string) bool) (*os.File, error) {
	const flags = os.O_RDONLY | syscall.O_NONBLOCK
	f, err := os.OpenFile(path, flags|syscall.O_NOFOLLOW, 0)
	if errors.Is(err, syscall.ELOOP) && follow(path) {
		f, err = os.OpenFile(path, flags, 0)
	}
	// The first is a link, the second a socket.
	if errors.Is(err, syscall.ELOOP) || errors.Is(err, syscall.ENXIO) {
		return nil, fmt.Errorf("%s: not a regular file", path)
	}
	if err != nil {
		return nil, err
	}
	fi, err := f.Stat()
	if err == nil && !fi.Mode().IsRegular() {
		err = fmt.Errorf("%s: not a regular file", path)
	}
	if err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// Read reads such a file, of at most max bytes.
func Read(path string, max int64) ([]byte, error) {
	f, err := Open(path)
	return readAll(path, max, f, err)
}

// ReadLinked is Read of a file that OpenLinked opens.
func ReadLinked(path string, max int64, follow func(path string) bool) ([]byte, error) {
	f, err := OpenLinked(path, follow)
	return readAll(path, max, f, err)
}

func readAll(path string, max int64, f *os.File, err error) ([]byte, error) {
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > max {
		return nil, fmt.Errorf("%s: larger than %d bytes", path, max)
	}
	return data, nil
}

// SyncDir has the names in a directory written to the disk: until then
// a file that was made, replaced or removed there may be, after a power
// loss, as it was before. A file system that cannot do it fails
// nothing.
func SyncDir(dir string) {
	if d, err := os.Open(dir); err == nil {
		d.Sync()
		d.Close()
	}
}
