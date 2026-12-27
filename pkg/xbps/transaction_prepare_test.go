package xbps

import (
	"strings"
	"testing"

	"github.com/sunlightlinux/slxbps/pkg/plist"
)

// poolOf makes a handle with nothing installed and one repository per
// index; an index is a list of "pkgver dependency...".
func poolOf(t *testing.T, indexes ...[]string) *Handle {
	t.Helper()
	h := &Handle{Rootdir: t.TempDir(), pkgdb: plist.NewDict(), vpkgd: plist.NewDict()}
	for i, index := range indexes {
		uri := "/repository/" + string(rune('a'+i))
		idx := plist.NewDict()
		for _, e := range index {
			f := strings.Fields(e)
			d := plist.NewDict()
			d.SetString("pkgver", f[0])
			d.SetString("architecture", "noarch")
			if len(f) > 1 {
				d.Set("run_depends", strArray(f[1:]...))
			}
			name, _ := PkgName(f[0])
			idx.Set(name, d)
		}
		h.Repositories = append(h.Repositories, uri)
		h.rpool = append(h.rpool, &Repo{h: h, URI: uri, Idx: idx})
	}
	return h
}

func transactionPkgvers(h *Handle) []string {
	var got []string
	for _, o := range h.transd.GetArray("packages").Items() {
		d, _ := o.(*plist.Dict)
		got = append(got, d.Str("pkgver"))
	}
	return got
}

// The first repository has bb-1.0_1 and the second bb-3.0_1; a
// dependency needs bb>=1.5_1, so that the bb-1.0_1 found for the user's
// "bb" leaves the transaction for bb-3.0_1. Whatever else was asked for
// still has its dependencies resolved and comes after them, the package
// is there once, and it stays one the user asked for.
func TestPrepareAskedPackageSupersededByADependency(t *testing.T) {
	for _, c := range []struct {
		name  string
		asked []string
		want  string
	}{
		{"by a dependency of its own", []string{"bb"}, "bb-3.0_1 aa-1.0_1"},
		{"by a dependency of its own, another asked after it", []string{"bb", "zz"}, "bb-3.0_1 aa-1.0_1 cc-1.0_1 zz-1.0_1"},
		{"by a dependency of one asked before it", []string{"zz", "bb"}, "bb-3.0_1 cc-1.0_1 zz-1.0_1"},
		{"by a dependency of one asked before it, another after it", []string{"zz", "bb", "yy"}, "bb-3.0_1 cc-1.0_1 zz-1.0_1 dd-1.0_1 yy-1.0_1"},
		{"by a dependency of one asked after it", []string{"ee", "ff", "yy"}, "ee-2.0_1 ff-1.0_1 dd-1.0_1 yy-1.0_1"},
		{"installed automatically", []string{"-A", "zz", "bb"}, "bb-3.0_1 cc-1.0_1 zz-1.0_1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := poolOf(t,
				[]string{"aa-1.0_1 bb>=1.5_1", "bb-1.0_1 aa>=0", "cc-1.0_1 bb>=1.5_1", "zz-1.0_1 cc>=0", "dd-1.0_1", "yy-1.0_1 dd>=0",
					"ee-1.0_1", "ff-1.0_1 ee>=2"},
				[]string{"bb-3.0_1", "ee-2.0_1"})
			automatic := c.asked[0] == "-A"
			if automatic {
				h.Flags |= FlagInstallAuto
				c.asked = c.asked[1:]
			}
			for _, pkg := range c.asked {
				if rv := h.TransactionInstallPkg(pkg, false); rv != 0 {
					t.Fatalf("TransactionInstallPkg(%s) = %d", pkg, rv)
				}
			}
			if rv := h.TransactionPrepare(); rv != 0 {
				t.Fatalf("TransactionPrepare = %d", rv)
			}
			if got := strings.Join(transactionPkgvers(h), " "); got != c.want {
				t.Errorf("the transaction is %q, want %q", got, c.want)
			}
			for _, o := range h.transd.GetArray("packages").Items() {
				d, _ := o.(*plist.Dict)
				auto, _ := d.GetBool("automatic-install")
				asked := false
				for _, a := range c.asked {
					asked = asked || a == d.Str("pkgname")
				}
				if auto == (asked && !automatic) {
					t.Errorf("%s: automatic-install %v, asked for %v", d.Str("pkgver"), auto, asked)
				}
			}
		})
	}
}

// Without a package that is superseded the order is upstream's: the
// dependencies of each package asked for, then the package.
func TestPrepareOrderOfAskedPackages(t *testing.T) {
	h := poolOf(t, []string{"aa-1.0_1 bb>=0", "bb-1.0_1 cc>=0", "cc-1.0_1", "dd-1.0_1 cc>=0 ee>=0", "ee-1.0_1"})
	for _, pkg := range []string{"dd", "aa", "cc"} {
		if rv := h.TransactionInstallPkg(pkg, false); rv != 0 {
			t.Fatalf("TransactionInstallPkg(%s) = %d", pkg, rv)
		}
	}
	if rv := h.TransactionPrepare(); rv != 0 {
		t.Fatalf("TransactionPrepare = %d", rv)
	}
	if got, want := strings.Join(transactionPkgvers(h), " "), "ee-1.0_1 dd-1.0_1 bb-1.0_1 aa-1.0_1 cc-1.0_1"; got != want {
		t.Errorf("the transaction is %q, want %q", got, want)
	}
}
