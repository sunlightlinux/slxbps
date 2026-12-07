// Package csyslog sends a message to the system log the way glibc's
// syslog(3) does after openlog(tag, 0, LOG_USER): no pid, local time.
// The standard library's log/syslog adds the pid to the tag.
package csyslog

import (
	"fmt"
	"net"
	"time"
)

const (
	user   = 1 << 3 // LOG_USER
	err    = 3      // LOG_ERR
	notice = 5      // LOG_NOTICE
)

// Notice is syslog(LOG_NOTICE, "%s", msg).
func Notice(tag, msg string) { send(user|notice, tag, msg) }

// Err is syslog(LOG_ERR, "%s", msg).
func Err(tag, msg string) { send(user|err, tag, msg) }

// send reports nothing, like syslog(3): a system without a log daemon
// is not an error.
func send(pri int, tag, msg string) {
	line := fmt.Sprintf("<%d>%s %s: %s", pri, time.Now().Format(time.Stamp), tag, msg)
	for _, network := range []string{"unixgram", "unix"} {
		c, err := net.Dial(network, "/dev/log")
		if err != nil {
			continue
		}
		c.Write([]byte(line))
		c.Close()
		return
	}
}
