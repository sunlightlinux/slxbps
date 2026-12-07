#!/bin/sh
# Print what a transaction left in root/ of the current directory: every
# file with its mode, owner, size, link count and target, and its date
# when that is the one the packages were built with; the directories;
# the package database and the files lists. The cache and the
# repository data are listed by name only.
find root ! -type d ! -path 'root/var/*' -printf '%M %u:%g %s %Ts %n %p %l\n' |
	awk '$4 != 1700000000 { $4 = "now" } 1' | sort -k6
find root -type d -printf '%M %p\n' | sort
find root/var ! -type d | sort
for f in root/var/db/xbps/pkgdb-0.38.plist root/var/db/xbps/.*-files.plist; do
	[ -e "$f" ] || continue
	echo "== $f"
	cat "$f"
done
