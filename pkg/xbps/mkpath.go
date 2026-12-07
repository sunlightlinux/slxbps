package xbps

import (
	"strings"
	"syscall"
)

// Mkpath is xbps_mkpath(): mkdir -p. The last component gets mode,
// the ones before it mode with u+rx and o+rx added; both are subject
// to the umask. It returns 0, or the errno upstream leaves when it
// returns -1: mkdir(2)'s when the component is not there afterwards,
// ENOTDIR when something else than a directory is.
func Mkpath(path string, mode uint32) syscall.Errno {
	if mode == 0 {
		um := syscall.Umask(0)
		syscall.Umask(um)
		mode = 0o777 &^ uint32(um)
	}
	dirMode := mode | 0o500 | 0o005

	i := 0
	for {
		for i < len(path) && path[i] == '/' {
			i++
		}
		if j := strings.IndexByte(path[i:], '/'); j >= 0 {
			i += j
		} else {
			i = len(path)
		}
		done := i == len(path)
		m := dirMode
		if done {
			m = mode
		}
		if err := syscall.Mkdir(path[:i], m); err != nil {
			var st syscall.Stat_t
			if syscall.Stat(path[:i], &st) != nil {
				return err.(syscall.Errno)
			}
			if st.Mode&syscall.S_IFMT != syscall.S_IFDIR {
				return syscall.ENOTDIR
			}
		}
		if done {
			return 0
		}
	}
}
