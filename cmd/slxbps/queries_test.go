package main

import (
	"strings"
	"testing"
)

// A package on hold with a newer version is in the dry run of the
// tool, as "hold", and an upgrade does not change it.
func TestStatusDoesNotCountHeld(t *testing.T) {
	r := root(t, "a-1.0_1", "b-1.0_1")
	run := "xbps-install -r " + r + " --repository=/repo -u -n"
	f := &fake{answers: answers{run: {out: "a-1.1_1 hold noarch /repo 5 563\nb-1.1_1 update noarch /repo 4 559\n"}}}
	out, _, rv := slx(t, f, "-r", r, "-R", "/repo", "status")
	if rv != 0 || !strings.Contains(out, "Upgrades:      1 package would change") {
		t.Errorf("status %d:\n%s", rv, out)
	}
	if got := compact(jsonOf(t, f, 0, "-r", r, "-R", "/repo", "status")); !strings.Contains(got, `"upgrades":1`) {
		t.Errorf("json: %s", got)
	}
	f = &fake{answers: answers{run: {out: "a-1.1_1 hold noarch /repo 5 563\n"}}}
	if out, _, _ := slx(t, f, "-r", r, "-R", "/repo", "status"); !strings.Contains(out, "Upgrades:      none, ") {
		t.Errorf("only one on hold:\n%s", out)
	}
}
