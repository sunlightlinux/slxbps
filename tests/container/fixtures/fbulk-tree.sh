#!/bin/sh
# Print the path of a new void-packages tree for the xbps-fbulk cases,
# with an xbps-src that builds nothing. It answers "show-build-deps PKG"
# with the lines of deps/PKG, and "-E -N -t pkg PKG" by exiting with the
# status in rc/PKG (0 without one, "kill": it kills itself); it writes
# how it was called to the file "calls" and, for a build, to its output,
# which xbps-fbulk keeps as the log.
#
#   a      needs b and c          f      fails
#   b      needs d                g      needs f
#   c      needs d and two        h      needs g
#          things without a       s      exits 2, "skipped"
#          template               t      needs s
#   d, e   need nothing           k      killed by a signal
#   loop1, loop2   need each other
#   self   needs itself
#
# and, not packages: lnk (a symbolic link to a), .hidden (a directory
# with a template), notemplate (one without), README (a file).
#
# With names as arguments only those packages are made.
#
# A build does not end before every package was asked for its
# dependencies (as many as the file "checks" says, or $FBULK_CHECKS),
# and a moment more for the first: otherwise whether "Finished" comes
# before or after the last "Checking" would be a matter of timing, for
# the C tool as for the Go one. A build of a package with a file
# now/PKG does not wait; "show-build-deps PKG" with a file wait/PKG
# answers after the build of the package named in it has ended. A build
# sleeps the seconds in delay/PKG before it ends.
set -e
d=$(mktemp -d)
mkdir -p "$d/srcpkgs" "$d/masterdir" "$d/deps" "$d/rc" "$d/wait" "$d/now" "$d/done" "$d/delay"
: > "$d/masterdir/.xbps_chroot_init"
: > "$d/calls"
all="a b c d e f g h s t k loop1 loop2 self"
[ $# -eq 0 ] || all="$*"
n=0
for p in $all; do
	mkdir "$d/srcpkgs/$p"
	echo "pkgname=$p" > "$d/srcpkgs/$p/template"
	n=$((n + 1))
	case $p in
	a) printf '=> xbps-src: a message\nb\nc\n' ;;
	b) echo d ;;
	c) printf 'd\nvirtual-pkg\nd-32bit\n\n.\n' ;;
	g) echo f ;;
	h) echo g ;;
	t) echo s ;;
	loop1) echo loop2 ;;
	loop2) echo loop1 ;;
	self) echo self ;;
	esac > "$d/deps/$p"
	case $p in
	f) echo 1 ;;
	s) echo 2 ;;
	k) echo kill ;;
	*) echo 0 ;;
	esac > "$d/rc/$p"
done
echo $n > "$d/checks"
# b and c are built at the same time when there are two jobs. If they
# also ended at the same time, the C tool could leave without building
# a (see the end of main() in cmd/xbps-fbulk); b takes longer.
echo 0.2 > "$d/delay/b"
if [ $# -eq 0 ]; then
	ln -s a "$d/srcpkgs/lnk"
	mkdir "$d/srcpkgs/.hidden" "$d/srcpkgs/notemplate"
	echo "pkgname=hidden" > "$d/srcpkgs/.hidden/template"
	echo "not a package" > "$d/srcpkgs/README"
fi
cat > "$d/xbps-src" <<'EOS'
#!/bin/sh
case $0 in
./xbps-src) here=$PWD ;;
*) here=${0%/xbps-src} ;;
esac
if [ "$1" = show-build-deps ]; then
	echo "deps $2" >> "$here/calls"
	if [ -e "$here/wait/$2" ]; then
		i=0
		while [ ! -e "$here/done/$(cat "$here/wait/$2")" ] && [ $i -lt 500 ]; do
			sleep 0.02
			i=$((i + 1))
		done
		sleep 0.1
	fi
	cat "$here/deps/$2" 2>/dev/null
	exit 0
fi
echo "build $*" >> "$here/calls"
echo "xbps-src $*"
echo "stdin: $(readlink /proc/$$/fd/0)" >&2
for last; do :; done
if [ ! -e "$here/now/$last" ]; then
	want=${FBULK_CHECKS:-$(cat "$here/checks")}
	i=0
	while [ "$(grep -c '^deps' "$here/calls")" -lt "$want" ] && [ $i -lt 500 ]; do
		sleep 0.02
		i=$((i + 1))
	done
	if mkdir "$here/first" 2>/dev/null; then
		sleep 0.3
	fi
fi
sleep "$(cat "$here/delay/$last" 2>/dev/null || echo 0)"
: > "$here/done/$last"
rc=$(cat "$here/rc/$last" 2>/dev/null || echo 0)
[ "$rc" != kill ] || kill -9 $$
exit "$rc"
EOS
chmod +x "$d/xbps-src"
echo "$d"
