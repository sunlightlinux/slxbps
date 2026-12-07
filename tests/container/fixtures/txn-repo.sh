#!/bin/sh
# Print the path of a new directory with made-up packages for the
# xbps-install and xbps-remove cases:
#
#   repo/    first versions            repo2/   later versions
#   root/    an empty root directory, to install in
#
# The packages are built with the C xbps-create and xbps-rindex of the
# image whichever tools are under test, from files with a fixed date,
# so that both runs install the same bytes.
#
#   A-1.0_1     a file, a configuration file, a symlink, two hard
#               links, a directory of data; INSTALL and REMOVE scripts
#               that say how they were run; an install and a remove
#               message
#   A-1.1_1     (repo2) one file gone, one new, the directory of data
#               now a file, a new configuration file, a new message
#   B-1.0_1     depends on A>=1.0          B-1.1_1 (repo2) on A>=1.1
#   C-1.0_1     depends on B>=0
#   M-1.0_1     depends on missing>=1
#   X-1.0_1     conflicts with A>=0
#   R-1.0_1     replaces A>=0 and provides A-1.0_1
#   S-1.0_1     needs the shared library libnosuch.so.1
#   L-1.0_1     provides libl.so.1    L-2.0_1 (repo2) provides libl.so.2
#   LU-1.0_1    needs libl.so.1
#   F1-1.0_1, F2-1.0_1   both bring /usr/share/f/file
#   ALT1-1.0_1, ALT2-1.0_1   alternatives of the group "alt"
#   V-1.0_1     provides vp-1.0_1     D-1.0_1 depends on vp>=1
#   P-1.0_1     "preserve"            P-1.1_1 (repo2)
#   FAIL-1.0_1  INSTALL script exits 3 in its post action
#   PREFAIL-1.0_1  INSTALL script exits 4 in its pre action
#   E-1.0_1     no files at all
#   xbps-0.1_1  (repo), xbps-0.2_1 (repo2): the package manager itself
set -e
d=$(mktemp -d)
cd "$d"
mkdir -p repo repo2 root pkg
show='echo "$(basename ${0%.??????} | cut -c1-12) args: $*"; echo "cwd: $(pwd) umask: $(umask)"'

fresh() { rm -rf pkg; mkdir -p pkg; }
dated() { find pkg -exec touch -h -d @1700000000 {} +; }
create() { # repo args...
	r=$1; shift
	dated
	(cd "$r" && /ref/xbps-create -q -A noarch -s "test package" "$@" ../pkg)
}

# A-1.0_1
fresh
mkdir -p pkg/usr/bin pkg/etc pkg/usr/share/a/data pkg/usr/lib/a
echo 'a 1.0' > pkg/usr/bin/a; chmod 755 pkg/usr/bin/a
echo 'conf 1.0' > pkg/etc/a.conf
echo 'gone in 1.1' > pkg/usr/share/a/old
echo 'x' > pkg/usr/share/a/data/x
echo 'hard' > pkg/usr/lib/a/h1; ln pkg/usr/lib/a/h1 pkg/usr/lib/a/h2
ln -s a pkg/usr/bin/alink
printf '%s\n' "$show" > pkg/INSTALL
printf '%s\n' "$show" > pkg/REMOVE
echo 'A is installed.' > pkg/INSTALL.msg
echo 'A is removed.' > pkg/REMOVE.msg
create repo -n A-1.0_1 --config-files /etc/a.conf

# A-1.1_1
fresh
mkdir -p pkg/usr/bin pkg/etc pkg/usr/share/a pkg/usr/lib/a
echo 'a 1.1' > pkg/usr/bin/a; chmod 755 pkg/usr/bin/a
echo 'conf 1.1' > pkg/etc/a.conf
echo 'conf2 1.1' > pkg/etc/a2.conf
echo 'new in 1.1' > pkg/usr/share/a/new
echo 'now a file' > pkg/usr/share/a/data
echo 'hard' > pkg/usr/lib/a/h1; ln pkg/usr/lib/a/h1 pkg/usr/lib/a/h2
ln -s a pkg/usr/bin/alink
printf '%s\n' "$show" > pkg/INSTALL
printf '%s\n' "$show" > pkg/REMOVE
echo 'A is installed, again.' > pkg/INSTALL.msg
create repo2 -n A-1.1_1 --config-files "/etc/a.conf /etc/a2.conf"

simple() { # repo pkgver file args...
	r=$1 v=$2 f=$3; shift 3
	fresh
	if [ -n "$f" ]; then mkdir -p "pkg/$(dirname "$f")"; echo "$v" > "pkg/$f"; fi
	create "$r" -n "$v" "$@"
}
simple repo  B-1.0_1 usr/share/b/file -D 'A>=1.0'
simple repo2 B-1.1_1 usr/share/b/file -D 'A>=1.1'
simple repo  C-1.0_1 usr/share/c/file -D 'B>=0'
simple repo  M-1.0_1 usr/share/m/file -D 'missing>=1'
simple repo  X-1.0_1 usr/share/x/file -C 'A>=0'
simple repo  R-1.0_1 usr/share/r/file -R 'A>=0' -P 'A-1.0_1'
simple repo  S-1.0_1 usr/share/s/file --shlib-requires 'libnosuch.so.1'
simple repo  L-1.0_1 usr/lib/libl.so.1 --shlib-provides 'libl.so.1'
simple repo2 L-2.0_1 usr/lib/libl.so.2 --shlib-provides 'libl.so.2'
simple repo  LU-1.0_1 usr/share/lu/file --shlib-requires 'libl.so.1' -D 'L>=0'
simple repo  F1-1.0_1 usr/share/f/file
simple repo  F2-1.0_1 usr/share/f/file
simple repo  ALT1-1.0_1 usr/bin/alt1 --alternatives 'alt:/usr/bin/alt:/usr/bin/alt1'
simple repo  ALT2-1.0_1 usr/bin/alt2 --alternatives 'alt:/usr/bin/alt:/usr/bin/alt2'
simple repo  V-1.0_1 usr/share/v/file -P 'vp-1.0_1'
simple repo  D-1.0_1 usr/share/d/file -D 'vp>=1'
simple repo  P-1.0_1 usr/share/p/one -p
simple repo2 P-1.1_1 usr/share/p/two -p
simple repo  E-1.0_1 ''
simple repo  xbps-0.1_1 usr/share/xbps/file
simple repo2 xbps-0.2_1 usr/share/xbps/file

fresh
echo '[ "$1" = post ] && exit 3; exit 0' > pkg/INSTALL
mkdir -p pkg/usr/share/fail; echo f > pkg/usr/share/fail/file
create repo -n FAIL-1.0_1
fresh
echo '[ "$1" = pre ] && exit 4; exit 0' > pkg/INSTALL
mkdir -p pkg/usr/share/prefail; echo f > pkg/usr/share/prefail/file
create repo -n PREFAIL-1.0_1

rm -rf pkg
(cd repo && /ref/xbps-rindex -a "$PWD"/*.xbps >/dev/null 2>&1)
(cd repo2 && /ref/xbps-rindex -a "$PWD"/*.xbps >/dev/null 2>&1)
echo "$d"
