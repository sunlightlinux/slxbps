package xbps

import (
	"math/rand"
	"strconv"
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
		// ee-1.0_1 has had its turn when ff brings ee-2.0_1 and kk
		// then ee-4.0_1: no older ee is left behind.
		{"twice, by dependencies of two asked after it", []string{"ee", "ff", "kk"}, "ff-1.0_1 ee-4.0_1 kk-1.0_1"},
		{"twice, asked for last", []string{"ff", "kk", "ee"}, "ff-1.0_1 ee-4.0_1 kk-1.0_1"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := poolOf(t,
				[]string{"aa-1.0_1 bb>=1.5_1", "bb-1.0_1 aa>=0", "cc-1.0_1 bb>=1.5_1", "zz-1.0_1 cc>=0", "dd-1.0_1", "yy-1.0_1 dd>=0",
					"ee-1.0_1", "ff-1.0_1 ee>=2", "kk-1.0_1 ee>=4"},
				[]string{"bb-3.0_1", "ee-2.0_1"},
				[]string{"ee-4.0_1"})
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

// randomPool makes a handle with up to three repositories of packages
// that depend on each other, in versions that grow with the repository
// most of the time, and names some of them to ask for.
func randomPool(t *testing.T, r *rand.Rand) (*Handle, []string) {
	t.Helper()
	names := []string{"aa", "bb", "cc", "dd", "ee", "ff", "gg", "hh"}[:3+r.Intn(6)]
	versions := []string{"1.0_1", "2.0_1", "3.0_1", "4.0_1"}
	indexes := make([][]string, 1+r.Intn(3))
	for i := range indexes {
		for _, name := range names {
			if i > 0 && r.Intn(2) == 0 {
				continue
			}
			version := versions[i]
			if r.Intn(4) == 0 {
				version = versions[r.Intn(len(versions))]
			}
			entry := name + "-" + version
			for n := r.Intn(4) - 1; n > 0; n-- {
				dep := names[r.Intn(len(names))]
				if dep == name {
					continue
				}
				entry += " " + dep + []string{">=0", ">=0", ">=1.5_1", ">=2.0_1", ">=3.0_1", ">=4.0_1", "<3.0_1", "-1.0_1"}[r.Intn(8)]
			}
			indexes[i] = append(indexes[i], entry)
		}
	}
	var asked []string
	for _, i := range r.Perm(len(names))[:1+r.Intn(min(4, len(names)))] {
		asked = append(asked, names[i])
	}
	return poolOf(t, indexes...), asked
}

// However the packages asked for and their dependencies replace each
// other by newer versions, a package is in the transaction once.
func TestPrepareHasEveryPackageOnce(t *testing.T) {
	const seeds = 20000
	twice := 0
	for seed := int64(1); seed <= seeds; seed++ {
		h, asked := randomPool(t, rand.New(rand.NewSource(seed)))
		for _, pkg := range asked {
			h.TransactionInstallPkg(pkg, false)
		}
		if h.transd == nil {
			continue
		}
		h.TransactionPrepare()
		if h.transd == nil {
			continue
		}
		seen := map[string]string{}
		for _, o := range h.transd.GetArray("packages").Items() {
			d, _ := o.(*plist.Dict)
			name, _ := PkgName(d.Str("pkgver"))
			if other, ok := seen[name]; ok {
				if twice++; twice <= 5 {
					t.Errorf("seed %d, asked for %v: %s and %s are both in the transaction (%s)",
						seed, asked, other, d.Str("pkgver"), strings.Join(transactionPkgvers(h), " "))
				}
			}
			seen[name] = d.Str("pkgver")
		}
	}
	if twice > 0 {
		t.Errorf("%d of %s transactions have a package twice", twice, strconv.Itoa(seeds))
	}
}

// dd-1.0_1 is installed and the new ee needs dd>1.0_1, which the
// repositories have only as a virtual package of cc. cc is not
// installed: it is installed, automatically, and not updated.
func TestPrepareProviderOfAnInstalledPackageIsInstalled(t *testing.T) {
	h := poolOf(t, []string{"ee-2.0_1 dd>1.0_1", "cc-2.0_1"}, []string{"dd-1.0_1", "ee-1.0_1"})
	h.rpool[0].Idx.GetDict("cc").Set("provides", strArray("dd-9_1"))
	for _, pkgver := range []string{"dd-1.0_1", "ee-1.0_1"} {
		name, _ := PkgName(pkgver)
		d := plist.NewDict()
		d.SetString("pkgname", name)
		d.SetString("pkgver", pkgver)
		d.SetString("architecture", "noarch")
		d.SetString("state", "installed")
		h.pkgdb.Set(name, d)
	}
	if rv := h.TransactionUpdatePackages(); rv != 0 {
		t.Fatalf("TransactionUpdatePackages = %d", rv)
	}
	if rv := h.TransactionPrepare(); rv != 0 {
		t.Fatalf("TransactionPrepare = %d", rv)
	}
	if got, want := strings.Join(transactionPkgvers(h), " "), "cc-2.0_1 ee-2.0_1"; got != want {
		t.Fatalf("the transaction is %q, want %q", got, want)
	}
	cc, _ := h.transd.GetArray("packages").Get(0).(*plist.Dict)
	if tt := TransactionPkgType(cc); tt != TransInstall {
		t.Errorf("cc-2.0_1 is of type %d, want an installation (%d)", tt, TransInstall)
	}
	if auto, _ := cc.GetBool("automatic-install"); !auto {
		t.Error("cc-2.0_1 is not an automatic installation")
	}
}
