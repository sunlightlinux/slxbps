package main

import "testing"

// A -c with a component of eopkg is refused however it is written: with
// the switches before it in one word, or with its value beside it.
// Taken for --cachedir, "upgrade -yc system.base" upgrades everything.
func TestComponentIsRefusedInACluster(t *testing.T) {
	for _, c := range []struct {
		args    []string
		refused bool
	}{
		{[]string{"-c", "system.base"}, true},
		{[]string{"-yc", "system.base"}, true},
		{[]string{"-ycsystem.base"}, true},
		{[]string{"-csystem.base"}, true},
		{[]string{"-y", "-nc", "desktop.kde.core"}, true},
		{[]string{"-yc", "pkgcache"}, false},
		{[]string{"-c./system.base"}, false},
		{[]string{"--cachedir", "system.base"}, false},
		{[]string{"-r", "-c", "system.base"}, false}, // -c is the root directory
		{[]string{"--", "-c", "system.base"}, false},
	} {
		if err := eopkgComponent("upgrade", c.args, globalFlags); (err != nil) != c.refused {
			t.Errorf("upgrade %q: %v", c.args, err)
		}
	}
}
