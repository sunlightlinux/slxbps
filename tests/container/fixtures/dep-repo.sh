#!/bin/sh
# Print the path of a new directory with the made-up packages the
# arguments describe, for cases about dependencies:
#
#   repo/ repo2/ ...   the repositories     root/   an empty root directory
#
# Every argument is "REPOSITORY PKGVER [OPTIONS of xbps-create]", as in
#
#   sh dep-repo.sh "repo A-1.0_1 -D 'B>=1 C>=0'" "repo B-1.0_1" "repo2 B-2.0_1 -P V-1_1"
#
# A repository is a directory of that name; repo and repo2 are there
# even when empty.
# A package brings one file, /usr/share/NAME/file, that has its pkgver
# in it. The packages are built with the C xbps-create and xbps-rindex
# of the image whichever tools are under test, from files with a fixed
# date, so that both runs install the same bytes.
set -e
d=$(mktemp -d)
cd "$d"
mkdir -p repo repo2 root
repos=
for spec; do
	eval "set -- $spec"
	r=$1 v=$2; shift 2
	n=${v%-*}
	rm -rf pkg; mkdir -p "pkg/usr/share/$n" "$r"
	repos="$repos $r"
	echo "$v" > "pkg/usr/share/$n/file"
	find pkg -exec touch -h -d @1700000000 {} +
	(cd "$r" && /ref/xbps-create -q -A noarch -s "test package" -n "$v" "$@" ../pkg)
done
rm -rf pkg
for r in $(printf '%s\n' $repos | sort -u); do
	(cd "$r" && /ref/xbps-rindex -a "$PWD"/*.xbps >/dev/null 2>&1)
done
echo "$d"
