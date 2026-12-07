#!/bin/sh
# Print the path of a new root directory whose package database holds
# made-up packages, for the xbps-reconfigure cases:
#
#   ok        installed, script prints its arguments, directory and umask
#   unp       unpacked, same script
#   plain     unpacked, no script
#   dep       unpacked, depends on ok and unp
#   top       unpacked, depends on dep
#   zfail     installed, script exits 3      (only with "bad")
#   zkill     installed, script kills itself (only with "bad")
#   zbroken   state "broken"                 (only with "bad")
#   znostate  no state                       (only with "bad")
#
# With "chroot" the root also gets a shell, so that the scripts run
# chrooted into it.
set -e
d=$(mktemp -d)
mkdir -p "$d/var/db/xbps"
show='echo "args: $*"; echo "cwd: $(pwd)"; echo "umask: $(umask)"; echo "name: ${0%??????}"; [ ! -e /MARK ] || echo "root: $(cat /MARK)"; ls -a | grep -c xbps-script; stat -c %a "$0"'
pkg() { # name state script deps...
	name=$1 state=$2 script=$3; shift 3
	printf '\t<key>%s</key>\n\t<dict>\n' "$name"
	if [ -n "$script" ]; then
		printf '\t\t<key>install-script</key>\n\t\t<data>%s</data>\n' "$(printf '%s\n' "$script" | base64 -w0)"
	fi
	printf '\t\t<key>pkgver</key>\n\t\t<string>%s-1.0_1</string>\n' "$name"
	if [ $# -gt 0 ]; then
		printf '\t\t<key>run_depends</key>\n\t\t<array>\n'
		for dep; do printf '\t\t\t<string>%s</string>\n' "$dep"; done
		printf '\t\t</array>\n'
	fi
	[ -z "$state" ] || printf '\t\t<key>state</key>\n\t\t<string>%s</string>\n' "$state"
	printf '\t</dict>\n'
}
{
	printf '<?xml version="1.0" encoding="UTF-8"?>\n<!DOCTYPE plist PUBLIC "-//Apple Computer//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">\n<plist version="1.0">\n<dict>\n'
	pkg dep unpacked "echo dep configured" "ok>=1.0" "unp-1.0_1"
	pkg ok installed "$show"
	pkg plain unpacked ""
	pkg top unpacked "echo top configured" "dep>=0"
	pkg unp unpacked "$show"
	case " $* " in *" bad "*)
		pkg zbroken broken "echo never"
		pkg zfail installed "echo failing >&2; exit 3"
		pkg zkill installed 'kill -9 $$'
		pkg znostate "" "echo never"
	esac
	printf '</dict>\n</plist>\n'
} > "$d/var/db/xbps/pkgdb-0.38.plist"
case " $* " in *" chroot "*)
	# laid out as the image is: /bin, /lib and /lib64 lead into /usr
	mkdir -p "$d/usr/bin" "$d/usr/lib" "$d/tmp"
	ln -s usr/bin "$d/bin"
	ln -s usr/lib "$d/lib"
	ln -s usr/lib "$d/lib64"
	ln -s lib "$d/usr/lib64"
	for b in dash ls grep stat cat; do
		f=$(command -v $b)
		cp "$f" "$d/usr/bin/$b"
		# what ldd does, which the image does not have
		LD_TRACE_LOADED_OBJECTS=1 /lib/ld-linux-x86-64.so.2 "$f" | grep -o '/[^ ]*' | while read -r l; do
			cp -L "$l" "$d/usr/lib/$(basename "$l")"
		done
	done
	ln -s dash "$d/usr/bin/sh"
	echo "inside the chroot" > "$d/MARK"
esac
echo "$d"
