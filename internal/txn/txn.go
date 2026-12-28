// Package txn is what xbps-install and xbps-remove share: showing a
// transaction, asking, and running it. Port of
// bin/xbps-install/transaction.c, util.c and question.c, which upstream
// compiles into both tools. The options of the two are here as well:
// slxbps, which runs them, reads its command lines for them with these.
package txn

import (
	"fmt"
	"os"
	"strings"
	"syscall"

	"github.com/sunlightlinux/slxbps/internal/cstdio"
	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// question is question(): the prompt goes to stderr, the first
// character of the line read decides, an empty line is the preset.
func question(preset bool, format string, a ...any) bool {
	fmt.Fprintf(os.Stderr, format, a...)
	if preset {
		fmt.Fprint(os.Stderr, " [Y/n] ")
	} else {
		fmt.Fprint(os.Stderr, " [y/N] ")
	}
	rv := false
	c, err := cstdio.In.ReadByte()
	switch {
	case err != nil:
		return false
	case c == '\n':
		rv = preset
	case c == 'y' || c == 'Y':
		rv = true
	}
	for err == nil && c != '\n' {
		c, err = cstdio.In.ReadByte()
	}
	return rv
}

// Yesno is yesno().
func Yesno(format string, a ...any) bool { return question(true, format, a...) }

// Ttype2str is ttype2str().
func Ttype2str(pkgd *plist.Dict) string {
	if _, ok := pkgd.GetNumber("transaction"); !ok {
		return "(null)"
	}
	switch xbps.TransactionPkgType(pkgd) {
	case xbps.TransInstall:
		return "install"
	case xbps.TransReinstall:
		return "reinstall"
	case xbps.TransUpdate:
		return "update"
	case xbps.TransRemove:
		return "remove"
	case xbps.TransConfigure:
		return "configure"
	case xbps.TransHold:
		return "hold"
	case xbps.TransDownload:
		return "download"
	}
	return "unknown"
}

// transaction is struct transaction.
type transaction struct {
	h    *xbps.Handle
	d    *plist.Dict
	pkgs []*plist.Dict

	inst, up, cf, rm, dl, hold uint64

	// The state of print_package_line().
	cols  int
	first bool
}

// printPackageLine is print_package_line(): names fill lines of the
// terminal's width. Without a terminal the width is 0 and every name is
// on a line of its own, after an empty first line.
func (t *transaction) printPackageLine(str string, maxcols int) {
	t.cols += len(str) + 4
	if t.cols <= maxcols {
		if !t.first {
			cstdio.Printf("  ")
			t.first = true
		}
	} else {
		cstdio.Printf("\n  ")
		t.cols = len(str) + 4
	}
	cstdio.Printf("%s ", str)
}

func pad(n, width int) string {
	if n >= width {
		return ""
	}
	return strings.Repeat(" ", width-n)
}

// printTransColmode is print_trans_colmode(): the transaction as a
// table, when the terminal is wide enough for it.
func (t *transaction) printTransColmode(cols int) bool {
	max := 0
	for _, obj := range t.pkgs {
		if n, ok := obj.GetString("pkgname"); ok && (max == 0 || len(n) > max) {
			max = len(n)
		}
	}
	pnamelen := max + 1
	if cols <= pnamelen+61 {
		return false
	}
	cstdio.Printf("\nName ")
	if pnamelen < 5 {
		pnamelen = 5
	}
	cstdio.Printf("%sAction    Version           New version            Download size\n", pad(5, pnamelen))
	var dlsize uint64 // as upstream's, it keeps the last size read
	for _, obj := range t.pkgs {
		pkgver, pkgname := obj.Str("pkgver"), obj.Str("pkgname")
		if n, ok := obj.GetNumber("filename-size"); ok {
			dlsize = n.Uint64()
		}
		dload, _ := obj.GetBool("download")
		replaced, _ := obj.GetBool("replaced")
		ttype := xbps.TransactionPkgType(obj)
		tract := Ttype2str(obj)
		if replaced {
			tract = "replaced"
		}
		ipkgd := t.h.PkgdbGetPkg(pkgname)
		if t.h.Flags&xbps.FlagDownloadOnly != 0 {
			tract = "download"
			ipkgd = nil
		}
		iver, haveIver := "", false
		if ipkgd != nil {
			iver, haveIver = xbps.PkgVersion(ipkgd.Str("pkgver"))
		}
		ver, _ := xbps.PkgVersion(pkgver)
		if haveIver && xbps.Cmpver(iver, ver) == 1 && ttype != xbps.TransHold {
			tract = "downgrade"
		}
		cstdio.Printf("%s%s", pkgname, pad(len(pkgname), pnamelen))
		cstdio.Printf("%s %s", tract, pad(len(tract), 9))
		if !haveIver {
			iver = "-"
		}
		cstdio.Printf("%s %s", iver, pad(len(iver), 17))
		if ttype == xbps.TransRemove {
			ver = "-"
		}
		size := "-"
		if dload {
			size = xbps.HumanizeNumber(int64(dlsize))
		}
		cstdio.Printf("%s %s", ver, pad(len(ver), 22))
		cstdio.Printf("%s \n", size)
	}
	return true
}

// showPackageList is show_package_list(): the packages of one kind.
func (t *transaction) showPackageList(ttype xbps.TransType, cols int) {
	for _, obj := range t.pkgs {
		pkgver, pkgname := obj.Str("pkgver"), obj.Str("pkgname")
		dload, _ := obj.GetBool("download")
		var tt xbps.TransType
		if ttype == xbps.TransDownload && dload {
			tt = xbps.TransDownload
		} else {
			tt = xbps.TransactionPkgType(obj)
			if ttype == xbps.TransInstall && tt == xbps.TransReinstall {
				tt = xbps.TransInstall
			}
		}
		line := pkgver
		if tt == xbps.TransUpdate {
			version, _ := xbps.PkgVersion(pkgver)
			iversion, _ := xbps.PkgVersion(t.h.PkgdbGetPkg(pkgname).Str("pkgver"))
			line = pkgname + " (" + iversion + " -> " + version + ")"
		}
		if ttype == tt {
			t.printPackageLine(line, cols)
		}
	}
	t.cols, t.first = 0, false
}

func count(d *plist.Dict, key string) uint64 {
	n, _ := d.GetNumber(key)
	return n.Uint64()
}

// showTransactionSizes is show_transaction_sizes().
func (t *transaction) showTransactionSizes(cols int) {
	t.dl = count(t.d, "total-download-pkgs")
	t.inst = count(t.d, "total-install-pkgs")
	t.up = count(t.d, "total-update-pkgs")
	t.cf = count(t.d, "total-configure-pkgs")
	t.rm = count(t.d, "total-remove-pkgs")
	t.hold = count(t.d, "total-hold-pkgs")
	if !t.printTransColmode(cols) {
		for _, l := range []struct {
			n     uint64
			what  string
			ttype xbps.TransType
		}{
			{t.dl, "will be downloaded", xbps.TransDownload},
			{t.inst, "will be installed", xbps.TransInstall},
			{t.up, "will be updated", xbps.TransUpdate},
			{t.cf, "will be configured", xbps.TransConfigure},
			{t.rm, "will be removed", xbps.TransRemove},
			{t.hold, "are on hold", xbps.TransHold},
		} {
			if l.n == 0 {
				continue
			}
			s := "s"
			if l.n == 1 {
				s = ""
			}
			cstdio.Printf("%d package%s %s:\n", l.n, s, l.what)
			t.showPackageList(l.ttype, cols)
			cstdio.Printf("\n")
		}
	}
	dlsize := count(t.d, "total-download-size")
	instsize := count(t.d, "total-installed-size")
	rmsize := count(t.d, "total-removed-size")
	free := count(t.d, "disk-free-size")
	if dlsize != 0 || instsize != 0 || rmsize != 0 || free != 0 {
		cstdio.Printf("\n")
	}
	for _, l := range []struct {
		n    uint64
		what string
	}{
		{dlsize, "Size to download:             "},
		{instsize, "Size required on disk:        "},
		{rmsize, "Size freed on disk:           "},
		{free, "Space available on disk:      "},
	} {
		if l.n != 0 {
			cstdio.Printf("%s%6s\n", l.what, xbps.HumanizeNumber(int64(l.n)))
		}
	}
	cstdio.Printf("\n")
}

// showTransactionMessages is show_transaction_messages(): the
// install-msg of what is installed, or updated when it changed, and the
// remove-msg of what is removed.
func (t *transaction) showTransactionMessages() {
	for _, obj := range t.pkgs {
		var key string
		var pkgdbPkg *plist.Dict
		switch xbps.TransactionPkgType(obj) {
		case xbps.TransRemove:
			key = "remove-msg"
		case xbps.TransUpdate:
			if pkgname, ok := obj.GetString("pkgname"); ok {
				pkgdbPkg = t.h.PkgdbGetPkg(pkgname)
			}
			key = "install-msg"
		case xbps.TransInstall:
			key = "install-msg"
		default:
			continue
		}
		msg, ok := obj.Get(key).(plist.Data)
		if !ok || len(msg) == 0 {
			continue
		}
		if pkgdbPkg != nil {
			if old, ok := pkgdbPkg.Get(key).(plist.Data); ok && string(old) == string(msg) {
				continue
			}
		}
		pkgname, ok := obj.GetString("pkgname")
		if !ok {
			pkgname = "?"
		}
		cstdio.Printf("[*] %s %s message:\n", pkgname, Ttype2str(obj))
		cstdio.Out.Write(msg)
		cstdio.Printf("\n\n")
	}
}

func printArray(a *plist.Array) {
	for _, s := range a.Strings() {
		fmt.Fprintf(xbps.Stderr, "%s\n", s)
	}
}

func cStrerror(rv int) string {
	if rv < 0 {
		return fmt.Sprintf("Unknown error %d", rv)
	}
	return xbps.Strerror(syscall.Errno(rv))
}

// Exec is exec_transaction(): prepare the transaction that was put
// together, show it, ask unless yes, and run it. With drun it is only
// listed, one package a line. The result is the tool's exit status.
func Exec(h *xbps.Handle, maxcols int, yes, drun bool) int {
	rv := h.TransactionPrepare()
	if rv == 0 && !drun {
		rv = h.TransactionNeedsPkgdb()
	}
	transd := h.Transd()
	if rv != 0 {
		switch syscall.Errno(rv) {
		case syscall.ENODEV:
			if a := transd.GetArray("missing_deps"); a.Len() != 0 {
				printArray(a)
				xbps.Errorf("Transaction aborted due to unresolved dependencies.\n")
			}
			return rv
		case syscall.ENOEXEC:
			if a := transd.GetArray("missing_shlibs"); a.Len() != 0 {
				printArray(a)
				xbps.Errorf("Transaction aborted due to unresolved shlibs.\n")
			}
			return rv
		case syscall.EAGAIN:
			printArray(transd.GetArray("conflicts"))
			xbps.Errorf("Transaction aborted due to conflicting packages.\n")
			return rv
		case syscall.ENOSPC:
			xbps.Errorf("Transaction aborted due to insufficient disk space (need %s, got %s free).\n",
				xbps.HumanizeNumber(int64(count(transd, "total-installed-size"))),
				xbps.HumanizeNumber(int64(count(transd, "disk-free-size"))))
			if !drun {
				return rv
			}
		default:
			xbps.Errorf("Unexpected error: %s (%d)\n", cStrerror(rv), rv)
			return rv
		}
	}
	t := &transaction{h: h, d: transd}
	allOnHold := true
	for _, o := range transd.GetArray("packages").Items() {
		d, _ := o.(*plist.Dict)
		t.pkgs = append(t.pkgs, d)
		if xbps.TransactionPkgType(d) != xbps.TransHold {
			allOnHold = false
		}
	}
	if drun {
		// show_dry_run_actions()
		for _, obj := range t.pkgs {
			arch, ok := obj.GetString("architecture")
			if !ok {
				arch = "-"
			}
			repoloc, ok := obj.GetString("repository")
			if !ok {
				repoloc = "-"
			}
			cstdio.Printf("%s %s %s %s %d %d\n", obj.Str("pkgver"), Ttype2str(obj), arch, repoloc,
				count(obj, "installed_size"), count(obj, "filename-size"))
		}
		return rv
	}
	if allOnHold {
		return rv
	}
	t.showTransactionSizes(maxcols)
	t.showTransactionMessages()
	cstdio.Flush()
	if !yes && !Yesno("Do you want to continue?") {
		cstdio.Printf("Aborting!\n")
		return rv
	}
	if rv = h.TransactionCommit(); rv == 0 {
		cstdio.Printf("\n%d downloaded, %d installed, %d updated, %d configured, %d removed, %d on hold.\n",
			t.dl, t.inst, t.up, t.cf+t.inst+t.up, t.rm, t.hold)
	} else {
		xbps.Errorf("Transaction failed! see above for errors.\n")
	}
	return rv
}
