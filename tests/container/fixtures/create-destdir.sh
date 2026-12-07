#!/bin/sh
# Print the path of a new directory holding "pkg", a destdir for the
# xbps-create cases. Every time stamp is fixed, so that a package made
# from it without compression is the same file whoever makes it.
#
#   (default)  files, a configuration file, hard links, symbolic links
#              of every kind, an empty directory, scripts and messages,
#              and the files xbps-src leaves that must be ignored
#   plain      two files and a directory
#   long       names and link targets beyond what a ustar header holds
#   owners     files of other users and groups, set-id and sticky bits
#   times      time stamps with nanoseconds, before 1970 and after 2242
#   utf8       names that are not ASCII
set -e
d=$(mktemp -d)
p=$d/pkg
mkdir -p "$p"
case ${1:-default} in
default)
	mkdir -p "$p/usr/bin" "$p/usr/lib" "$p/etc/foo.d" "$p/usr/share/empty" "$p/var/empty dir"
	printf 'hello\n' > "$p/usr/bin/foo"; chmod 755 "$p/usr/bin/foo"
	ln "$p/usr/bin/foo" "$p/usr/bin/foo-hard"
	ln "$p/usr/bin/foo" "$p/usr/lib/foo-hard2"
	ln -s foo "$p/usr/bin/lnk"
	ln "$p/usr/bin/lnk" "$p/usr/bin/lnk-hard"
	ln -s ../../etc/foo.conf "$p/usr/bin/rel"
	ln -s ../lib/../lib/libfoo.so "$p/usr/bin/reldots"
	ln -s ./foo "$p/usr/bin/dot"
	ln -s ../nowhere/./x "$p/usr/bin/dangling"
	ln -s /etc/foo.conf "$p/usr/bin/abs"
	ln -s //etc///foo.conf "$p/usr/bin/abs-slashes"
	ln -s lib "$p/usr/lib64"
	printf 'conf\n' > "$p/etc/foo.conf"
	printf 'more\n' > "$p/etc/foo.d/more.conf"; chmod 600 "$p/etc/foo.d/more.conf"
	: > "$p/etc/empty"
	head -c 70000 /dev/zero | tr '\0' 'x' > "$p/usr/lib/libfoo.so"
	printf 'a file with a space\n' > "$p/usr/lib/with space"
	printf '#!/bin/sh\necho install $*\n' > "$p/INSTALL"; chmod 755 "$p/INSTALL"
	printf '#!/bin/sh\necho remove $*\n' > "$p/REMOVE"; chmod 755 "$p/REMOVE"
	printf 'An install message.\n' > "$p/INSTALL.msg"
	printf 'A remove message.\n' > "$p/REMOVE.msg"
	for f in props.plist files.plist flist rdeps shlib-provides shlib-requires; do
		echo ignored > "$p/$f"
	done
	;;
plain)
	mkdir -p "$p/usr/bin"
	printf 'one\n' > "$p/usr/bin/one"
	printf 'two\n' > "$p/usr/bin/two"
	;;
long)
	n100=$(printf '%0100d' 0) n60=$(printf '%060d' 0) n150=$(printf '%0150d' 0)
	mkdir -p "$p/$n60/$n60/$n60" "$p/$n150/sub" "$p/short"
	echo a > "$p/$n100"                      # 102 bytes with "./"
	echo b > "$p/${n100}1"                   # no '/' to split at
	echo c > "$p/$n60/$n60/file"             # splits into prefix and name
	echo d > "$p/$n60/$n60/$n60/${n100}"     # too long for both
	echo e > "$p/$n150/sub/f"                # prefix of 152
	echo f > "$p/$n150/sub/${n60}"
	ln -s "$n100$n60" "$p/short/longtarget"
	ln -s "$n100" "$p/short/target100"
	ln "$p/$n60/$n60/$n60/${n100}" "$p/short/hard-to-long"
	ln "$p/$n60/$n60/$n60/${n100}" "$p/zz-hard-to-long"
	;;
owners)
	mkdir -p "$p/usr/bin"
	for f in root user group big setuid setgid sticky; do echo $f > "$p/usr/bin/$f"; done
	chown 1234 "$p/usr/bin/user"
	chown 0:4321 "$p/usr/bin/group"
	chown 300000:262144 "$p/usr/bin/big"
	chown 262143:262143 "$p/usr/bin/sticky"
	chmod 4755 "$p/usr/bin/setuid"; chmod 2755 "$p/usr/bin/setgid"; chmod 1777 "$p/usr/bin/sticky"
	ln -s root "$p/usr/bin/lnk"; chown -h 77:88 "$p/usr/bin/lnk"
	;;
times)
	mkdir -p "$p/t"
	for f in nsec old far nsec-long-0000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000000; do
		echo $f > "$p/t/$f"
	done
	;;
utf8)
	mkdir -p "$p/usr/share"
	echo x > "$p/usr/share/$(printf 'caf\303\251')"
	ln -s "$(printf 'na\303\257ve')" "$p/usr/share/link"
	;;
esac
find "$p" -exec touch -h -d @1700000000 {} +
if [ "${1:-}" = times ]; then
	touch -d '2023-11-14 22:13:20.123456789 UTC' "$p/t/nsec" "$p"/t/nsec-long-*
	touch -d '2023-11-14 22:13:20.500000000 UTC' "$p/t"
	touch -d @-86400 "$p/t/old"
	touch -d @8589934592 "$p/t/far"
fi
echo "$d"
