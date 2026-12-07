#!/bin/sh
# Print the path of a new void-packages tree for the xbps-checkvers
# cases: a copy of fixtures/void-packages, plus
#
#   notemplate   a directory without a template
#   which        the version the local repository /repo has
#   tzdata       an older version, with that one among its "reverts"
#
# and one template for every pair of arguments NAME TEXT that follows,
# TEXT being a printf(1) format in which @WHICH@ and @TZDATA@ stand for
# the versions /repo has. With -e first the tree starts empty.
#
# The copy keeps the modification times, so the cache file xbps-checkvers
# leaves in the tree is the same for whoever runs it.
set -e
d=$(mktemp -d)
ver() { v=$(xbps-query -i --repository=/repo -p pkgver "$1"); echo "${v#"$1"-}"; }
which=$(ver which) tzdata=$(ver tzdata)
if [ "$1" = -e ]; then
	shift
	mkdir "$d/srcpkgs"
else
	cp -a /ct/fixtures/void-packages/. "$d"
	mkdir "$d/srcpkgs/notemplate"
	set -- which "pkgname=which\nversion=${which%_*}\nrevision=${which#*_}\n" \
		tzdata "pkgname=tzdata\nversion=0.0.1\nreverts=\"0.0.2_1 @TZDATA@ 0.0.3_1\"\nrevision=1\n" "$@"
fi
while [ $# -ge 2 ]; do
	mkdir -p "$d/srcpkgs/$1"
	printf "$2" | sed "s/@WHICH@/$which/g; s/@TZDATA@/$tzdata/g" > "$d/srcpkgs/$1/template"
	# as old as the fixture, for the cache file to be the same
	touch -r /ct/fixtures/checkvers-tree.sh "$d/srcpkgs/$1/template"
	shift 2
done
echo "$d"
