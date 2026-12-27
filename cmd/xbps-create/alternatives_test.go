package main

import (
	"strings"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// The name of a group is a key of a dictionary, and proplib has none of
// more than 128 characters: with one in it the package could not be
// read again.
func TestAlternativesLongGroup(t *testing.T) {
	defer func(d *plist.Dict) { pkgPropsd = d }(pkgPropsd)
	pkgPropsd = plist.NewDict()
	fits := strings.Repeat("g", 128)
	processDictOfArrays(fits + ":a:/b " + fits + "x:a:/b ok:c:/d")
	got := pkgPropsd.GetDict("alternatives").Keys()
	if len(got) != 2 || got[0] != fits || got[1] != "ok" {
		t.Errorf("the groups are %q", got)
	}
	if _, err := plist.InternalizeDict(plist.Externalize(pkgPropsd)); err != nil {
		t.Error(err)
	}
}
