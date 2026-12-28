package main

import (
	"bytes"
	"context"
	"io"
	"net"
	"os"
	"strings"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// A command with a limit, whose tool asks twice for a host that has no
// address: slxbps says why, once, in the words of the tool without a
// limit.
func TestLimitSaysTheReason(t *testing.T) {
	needLoopback(t)
	t.Setenv("SOCKS_PROXY", "")
	r := root(t, "a-1.0_1")
	var errb bytes.Buffer
	e := &env{stdin: strings.NewReader(""), stdout: io.Discard, stderr: &errb, run: func(tool string, args []string, _ io.Writer) int {
		relay.inside = true
		relay.dial = func(context.Context, string) (net.Conn, error) {
			return nil, &net.DNSError{Err: "no such host", Name: "nowhere.example"}
		}
		env, err := limited(tool, args, nil)
		if err != nil || len(env) != 1 {
			t.Errorf("%q, %v", env, err)
			return 1
		}
		os.Setenv("SOCKS_PROXY", strings.TrimPrefix(env[0], "SOCKS_PROXY="))
		for range 2 {
			if c, err := xbps.FetchDial(context.Background(), "nowhere.example:80"); err == nil {
				c.Close()
				t.Error("connected")
			}
		}
		return 0
	}}
	dispatch(e, []string{"-r", r, "-R", "/r", "-L", "9", "--no-history", "update-repo"})
	if got := errb.String(); got != "slxbps: nowhere.example: No address record\n" {
		t.Errorf("said %q", got)
	}
}
