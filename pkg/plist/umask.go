package plist

import (
	"sync"
	"syscall"
)

var umaskMu sync.Mutex

// umask returns the process umask. Linux has no call that reads it
// without setting it, so it is set and put back under a lock.
func umask() uint32 {
	umaskMu.Lock()
	defer umaskMu.Unlock()
	m := syscall.Umask(0)
	syscall.Umask(m)
	return uint32(m)
}
