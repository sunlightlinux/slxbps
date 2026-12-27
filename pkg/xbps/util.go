package xbps

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"

	"golang.org/x/sys/unix"

	"github.com/sunlightlinux/slxbps/internal/fnmatch"
	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// Debug and Verbose mirror xbps_debug_level and xbps_verbose_level.
var (
	Debug   bool
	Verbose bool
)

// Stderr is where diagnostics go; tests replace it.
var Stderr io.Writer = os.Stderr

// Dbgf prints a "[DEBUG] " line when debugging is on.
func Dbgf(format string, a ...any) {
	if Debug {
		fmt.Fprintf(Stderr, "[DEBUG] "+format, a...)
	}
}

// Verbosef prints when verbose mode is on.
func Verbosef(format string, a ...any) {
	if Verbose {
		fmt.Fprintf(Stderr, format, a...)
	}
}

// Errorf prints an "ERROR: " line.
func Errorf(format string, a ...any) { fmt.Fprintf(Stderr, "ERROR: "+format, a...) }

// Warnf prints a "WARNING: " line.
func Warnf(format string, a ...any) { fmt.Fprintf(Stderr, "WARNING: "+format, a...) }

// FileSHA256 returns the lowercase hex SHA-256 of a file, like
// xbps_file_sha256().
func FileSHA256(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := copyData(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// copyBuffers are the buffers of copyData that are not in use.
var copyBuffers = sync.Pool{New: func() any { return new([64 << 10]byte) }}

// copyData is io.Copy(), which makes a buffer of 32 KiB for each file it
// is called for: with the files of a whole system, thousands of them,
// most smaller than that. And what r gives in pieces, as an archive does
// where a block of it ends, is not written in as many.
func copyData(w io.Writer, r io.Reader) (written int64, err error) {
	buf := copyBuffers.Get().(*[64 << 10]byte)
	defer copyBuffers.Put(buf)
	for err == nil {
		n := 0
		for n < len(buf) && err == nil {
			var m int
			m, err = r.Read(buf[n:])
			n += m
		}
		if n > 0 {
			m, werr := w.Write(buf[:n])
			written += int64(m)
			if werr == nil && m < n {
				werr = io.ErrShortWrite
			}
			if werr != nil {
				return written, werr
			}
		}
	}
	if err == io.EOF {
		err = nil
	}
	return written, err
}

// HumanizeNumber formats a byte count the way xbps_humanize_number()
// does: NetBSD humanize_number(buf, 7, n, "B", HN_AUTOSCALE,
// HN_DECIMAL|HN_NOSPACE), i.e. powers of 1024, at most three
// significant digits, one decimal below 10 ("1.5KB", "12MB", "512B").
func HumanizeNumber(n int64) string {
	const prefixes = "\x00KMGTPE"
	const divisor = 1024
	const buflen = 7
	sign := int64(1)
	baselen := 2 // digit, prefix
	// The C code multiplies by 100 in int64 and lets it wrap; so do we.
	bytes := n * 100
	if n < 0 {
		sign = -1
		bytes = n * -100
		baselen = 3
	}
	baselen++ // suffix "B"

	max := int64(100)
	for i := buflen - baselen; i > 0; i-- {
		max *= 10
	}
	i := 0
	for ; bytes >= max-50 && i < 7; i++ {
		bytes /= divisor
	}
	prefix := ""
	if i > 0 && i < len(prefixes) {
		prefix = string(prefixes[i])
	}
	if bytes < 995 && i > 0 {
		b := (int(bytes) + 5) / 10
		return strconv.Itoa(int(sign)*(b/10)) + "." + strconv.Itoa(b%10) + prefix + "B"
	}
	// Above 2^63/100 the product has wrapped, which C leaves
	// undefined. The xbps of Void then divides it as an unsigned
	// number, the compiler having taken it for one that cannot be
	// negative, and snprintf() cuts what is printed to the six
	// characters the buffer of seven has room for: "need 999999" for
	// an installed_size of 99999999999999999 in a repository index.
	out := strconv.FormatInt(sign*int64(uint64(bytes+50)/100), 10) + prefix + "B"
	if len(out) > buflen-1 {
		out = out[:buflen-1]
	}
	return out
}

// PatternsMatch is xbps_patterns_match(): gitignore-like evaluation
// where the last matching pattern wins and a leading '!' negates.
func PatternsMatch(patterns *plist.Array, path string) bool {
	match := false
	for _, p := range patterns.Strings() {
		negate := false
		if len(p) > 0 && (p[0] == '!' || p[0] == '\\') {
			negate = p[0] == '!'
			p = p[1:]
		}
		if fnmatch.Match(p, path, 0) {
			match = !negate
		}
	}
	return match
}

// PkgReverts is xbps_pkg_reverts(): whether pkg lists the version of
// pkgver in its "reverts" array.
func PkgReverts(pkg *plist.Dict, pkgver string) bool {
	reverts := pkg.GetArray("reverts")
	if reverts.Len() == 0 {
		return false
	}
	version, ok := PkgVersion(pkgver)
	if !ok {
		return false
	}
	return MatchStringInArray(reverts, version)
}

// Strerror is strerror(3) as glibc words it. Go's errno strings are the
// glibc ones with the first letter lowered, and these messages are part
// of the tools' output. Go has no text for some, and a script can exit
// with a status that is no errno at all.
func Strerror(e syscall.Errno) string {
	switch e {
	case 0:
		return "Success"
	case unix.EHWPOISON:
		return "Memory page has hardware error"
	}
	s := e.Error()
	if strings.HasPrefix(s, "errno ") {
		return "Unknown error " + strconv.Itoa(int(e))
	}
	if s != "" && s[0] >= 'a' && s[0] <= 'z' {
		return string(s[0]-0x20) + s[1:]
	}
	return s
}

// dbgAppendf is xbps_dbg_printf_append(): more of a debug line, without
// the prefix.
func dbgAppendf(format string, a ...any) {
	if Debug {
		fmt.Fprintf(Stderr, format, a...)
	}
}
