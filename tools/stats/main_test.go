package main

import (
	"strings"
	"testing"
)

func TestCountSteps(t *testing.T) {
	script := `t() {
    steps=$((steps + 1))
}
t 0 true
mk x; t 1 false
for c in "files X" "info -f X"; do
    t 2 $S $c
    is <<'X'
done
t 0 is output, not a step
X
done
for v in 1 2 3; do (make $v); done
# t 0 a comment
t 0 true`
	got, err := countSteps(strings.Split(script, "\n"))
	if err != nil || got != 5 {
		t.Errorf("countSteps = %d, %v; want 5", got, err)
	}
	for _, loop := range []string{"for f in *.x; do", "while read l; do"} {
		if _, err := countSteps([]string{loop, "t 0 true", "done"}); err == nil {
			t.Errorf("%s: a step in it was counted", loop)
		}
	}
}

func TestTestMainIsNoTest(t *testing.T) {
	if !testMain.MatchString("func TestMain(m *testing.M) {") {
		t.Error("TestMain is counted as a test")
	}
	if testMain.MatchString("func TestMain(t *testing.T) {") {
		t.Error("a test named TestMain is not counted")
	}
}
