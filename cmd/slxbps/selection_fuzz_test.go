package main

import (
	"bytes"
	"reflect"
	"strings"
	"testing"
	"time"
)

// FuzzSelection: the file "import" reads may come from anyone. What is
// taken of it is what "export" would write.
func FuzzSelection(f *testing.F) {
	f.Add("# s\nrepository https://a/b\npackage a hold repolock automatic\npackage a\nalternative vi vim\n")
	f.Add("package b # hold\n\n\trepository\t/x\r\n")
	f.Add("alternative a/b c\npackage -x\nrepository x\x00")
	f.Fuzz(func(t *testing.T, text string) {
		sel, err := parseSelection(strings.NewReader(text), "f")
		if err != nil {
			return
		}
		var out bytes.Buffer
		sel.write(&out, time.Unix(0, 0))
		back, err := parseSelection(&out, "out")
		if err != nil || !reflect.DeepEqual(sel, back) {
			t.Fatalf("%q written is %q, read as %+v (%v), was %+v", text, out.String(), back, err, sel)
		}
	})
}
