package main

import (
	"os/exec"
	"strings"
	"testing"
)

// -s and -k take a value in alternatives and history only: after the
// switch of the same letter in another command, the bash completion
// goes on to the operands.
func TestBashCompletionAfterSwitch(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	const script = `source ../../completions/slxbps.bash
xbps-query() { echo "ii vim-1.0_1 an editor"; }
slxbps() { echo '    "file": "/etc/vim.conf",'; }
COMP_WORDS=(slxbps "$@" "") COMP_CWORD=$(($# + 1))
_slxbps
echo "${COMPREPLY[*]}"`
	for _, c := range []struct{ line, want string }{
		{"info -s", "vim"},
		{"merge-conf -k", "/etc/vim.conf"},
		// These take the value.
		{"history -k", ""},
		{"alternatives -s", "vim"},
	} {
		args := append([]string{"-c", script, "bash"}, strings.Fields(c.line)...)
		out, err := exec.Command(bash, args...).Output()
		if err != nil {
			t.Fatalf("%s: %v", c.line, err)
		}
		if got := strings.TrimSpace(string(out)); got != c.want {
			t.Errorf("after %q: completes %q, not %q", c.line, got, c.want)
		}
	}
}
