package cpath

import (
	"errors"
	"os"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// eloopThreshold is __eloop_threshold() of glibc.
const eloopThreshold = 40

// Realpath is realpath(3) of glibc. filepath.Abs with EvalSymlinks is
// not: Abs takes "link/.." out of a relative path before the link is
// followed, which names another directory.
func Realpath(name string) (string, error) {
	p, _, err := RealpathErrno(name)
	if err != 0 {
		return "", err
	}
	return p, nil
}

func errnoOf(err error) syscall.Errno {
	var e syscall.Errno
	if errors.As(err, &e) {
		return e
	}
	return syscall.EINVAL
}

// RealpathErrno is realpath(3) of glibc (stdlib/canonicalize.c). Besides the
// path it returns what errno holds afterwards on success: glibc calls
// readlink(2) on every component and a component that is not a symbolic
// link leaves EINVAL behind, which the "/ is not allowed" message
// prints ("/" says "Success", "/tmp/.." "Invalid argument").
func RealpathErrno(name string) (string, syscall.Errno, syscall.Errno) {
	if name == "" {
		return "", 0, syscall.ENOENT
	}
	var errno syscall.Errno
	rname := "/"
	if name[0] != '/' {
		buf := make([]byte, 1<<16)
		n, err := unix.Getcwd(buf)
		if err != nil {
			return "", 0, errnoOf(err)
		}
		rname = string(buf[:n-1])
	}
	links := 0
	for end := 0; end < len(name); {
		start := end
		for start < len(name) && name[start] == '/' {
			start++
		}
		end = start
		for end < len(name) && name[end] != '/' {
			end++
		}
		comp := name[start:end]
		switch comp {
		case "":
			continue
		case ".":
			continue
		case "..":
			rname = parentOf(rname)
			continue
		}
		if !strings.HasSuffix(rname, "/") {
			rname += "/"
		}
		rname += comp
		target, err := os.Readlink(rname)
		if err == nil {
			links++
			if links > eloopThreshold {
				return "", 0, syscall.ELOOP
			}
			name, end = target+name[end:], 0
			if strings.HasPrefix(target, "/") {
				rname = "/"
			} else {
				rname = parentOf(rname)
			}
			continue
		}
		errno = errnoOf(err)
		if suffixRequiresDirCheck(name[end:]) {
			// dir_check()
			if err := unix.Faccessat(unix.AT_FDCWD, rname+"/", unix.F_OK, unix.AT_EACCESS); err != nil {
				return "", 0, errnoOf(err)
			}
		} else if errno != syscall.EINVAL {
			return "", 0, errno
		}
	}
	return rname, errno, 0
}

// parentOf drops the last component of an absolute path, keeping "/".
func parentOf(p string) string {
	i := strings.LastIndexByte(strings.TrimSuffix(p, "/"), '/')
	if i <= 0 {
		return "/"
	}
	return p[:i]
}

// suffixRequiresDirCheck is suffix_requires_dir_check(): whether what
// follows a component makes it need to be a directory: trailing
// slashes, a trailing "/." or a "/.." anywhere.
func suffixRequiresDirCheck(end string) bool {
	for strings.HasPrefix(end, "/") {
		end = strings.TrimLeft(end, "/")
		if end == "" {
			return true
		}
		if end[0] != '.' {
			return false
		}
		end = end[1:]
		if end == "" || (end[0] == '.' && (len(end) == 1 || end[1] == '/')) {
			return true
		}
	}
	return false
}
