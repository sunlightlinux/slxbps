#!/bin/sh
# Runs inside the reference container. For every line of the cases file
# the command is run twice, once with the C tools (/ref) first in PATH
# and once with the Go tools (/slx) first; stdout, stderr and the exit
# status must be identical. Prints one line per difference and exits
# non-zero if there was any.
#
# A line starting with "! " is a documented, deliberate divergence (see
# doc/divergences.md): it must differ, so that the day it stops
# differing the note gets revisited.
#
# Usage: compare.sh CASES...
ref=/tmp/ref slx=/tmp/slx
mkdir -p $ref $slx /tmp/w
cd /tmp/w
: >a; printf 'abc\nbca' >b
# A tool that is not among the Go ones would be run from /usr/bin, the
# C one, and compare equal.
for t in /ref/xbps-*; do
	t=${t##*/}
	[ -x "/slx/$t" ] || { echo "no Go tool: $t"; exit 2; }
done
total=0 failed=0 diverged=0
for cases; do
# A file that cannot be read is no case that passed.
[ -r "$cases" ] || { echo "no cases file: $cases"; exit 2; }
while IFS= read -r line; do
	case $line in ''|'#'*) continue ;; esac
	total=$((total + 1))
	expect=same
	case $line in '! '*) expect=differ; line=${line#! } ;; esac
	PATH=/ref:$PATH sh -c "$line" >$ref/out 2>$ref/err </dev/null; rc1=$?
	PATH=/slx:$PATH sh -c "$line" >$slx/out 2>$slx/err </dev/null; rc2=$?
	what=
	[ "$rc1" = "$rc2" ] || what="$what exit($rc1 vs $rc2)"
	cmp -s $ref/out $slx/out || what="$what stdout"
	cmp -s $ref/err $slx/err || what="$what stderr"
	if [ $expect = differ ]; then
		if [ -z "$what" ]; then
			failed=$((failed + 1))
			echo "SAME (expected a divergence): $line"
		else
			diverged=$((diverged + 1))
		fi
	elif [ -n "$what" ]; then
		failed=$((failed + 1))
		echo "DIFF [$what ]: $line"
		if [ -n "$VERBOSE" ]; then
			diff $ref/out $slx/out | head -${VERBOSE}
			diff $ref/err $slx/err | head -${VERBOSE}
		fi
	fi
done <"$cases"
done
echo "compat: $total cases, $failed unexpected, $diverged documented divergences"
[ "$failed" = 0 ] && [ "$total" -gt 0 ]
