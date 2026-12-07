#!/bin/sh
# pkg-check.sh FILE.xbps PKGNAME — what the C tools make of a binary
# package, whoever wrote it: its first bytes, what a repository made of
# it says, and what installing it puts in a root directory. Used by the
# xbps-create cases to compare packages whose compressed bytes differ.
f=$1 name=$2
t=$(mktemp -d)
mkdir -p "$t/repo" "$t/root"
cp "$f" "$t/repo/"
od -A n -t x1 -N 4 "$f"
/ref/xbps-rindex -a "$t"/repo/*.xbps >/dev/null 2>&1; echo "rindex $?"
/ref/xbps-query -i --repository="$t/repo" -S "$name" | grep -v '^filename-s\|^repository'
/ref/xbps-query -i --repository="$t/repo" -f "$name"
XBPS_ARCH=x86_64 /ref/xbps-install -r "$t/root" -i --repository="$t/repo" -y "$name" >"$t/log" 2>&1; echo "install $?"
grep -v '^\[\*\]\|^$\|Size \|Space available\|^Name \|^foo\|^[a-z0-9-]* *install *[0-9]' "$t/log"
(cd "$t/root" && find . -path ./var/db -prune -o -print | LC_ALL=C sort | while read -r p; do
	if [ -d "$p" ] && [ ! -L "$p" ]; then stat -c '%n %A %u:%g' "$p"
	else stat -c '%n %A %u:%g %s %Y %N' "$p" | sed "s#'##g"; fi
done)
(cd "$t/root" && find . -path ./var/db -prune -o -type f -print | LC_ALL=C sort | xargs -r -d "\n" sha256sum)
