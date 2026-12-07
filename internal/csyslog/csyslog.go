// Package csyslog sends a message to the system log the way glibc's
// syslog(3) does after openlog(tag, 0, LOG_USER): no pid, local time.
// The standard library's log/syslog adds the pid to the tag.
package csyslog

import (
	"fmt"
	"net"
	"time"
)

const notice = 1<<3 | 5 // LOG_USER | LOG_NOTICE

// Notice is syslog(LOG_NOTICE, "%s", msg). Like syslog(3) it reports
// nothing: a system without a log daemon is not an error.
func Notice(tag, msg string) {
	line := fmt.Sprintf("<%d>%s %s: %s", notice, time.Now().Format(time.Stamp), tag, msg)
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
