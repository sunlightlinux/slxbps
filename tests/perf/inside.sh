#!/bin/sh
# inside.sh [PART] — runs in the reference container; see run.sh.
#
# row NAME CPU RSS TOOL ARGS... measures a command with both sets of
# tools. CPU and RSS are the limits, multiples of what the C tool takes:
# what was measured (README.md) and some room. $prep is run before each
# run of the command, and $times is how often it runs in one round.
set -u
part=${1:-}
prep=
times=1
rows=0
fails=0

row() {
    case $1 in *"$part"*) ;; *) return;; esac
    name=$1 cpu=$2 rss=$3
    shift 3
    rows=$((rows + 1))
    /aux/ratio -n "$ROUNDS" -times "$times" -prep "$prep" -cpu "$cpu" -rss "$rss" "$name" "$@" ||
        fails=$((fails + 1))
}

d=/tmp/perf
mkdir -p $d/none $d/repo $d/root $d/new $d/cwd
python3 /perf/fixture.py $d || exit 2
(
    cd $d/repo || exit 1
    for p in "$d"/files/*; do
        n=${p##*/}
        case $n in
        p0000 | p0001) set -- ;;
        *) set -- -D "p0000>=1.0_1 virtual-p0001>=0" ;;
        esac
        /ref/xbps-create -q -A noarch -n "$n-1.0_1" -s "Package $n" -P "virtual-$n-1.0_1" "$@" "$p" || exit 1
    done
    /ref/xbps-rindex -a $d/repo/*.xbps
) >/dev/null || { echo "perf: the packages cannot be made" >&2; exit 2; }
names=$(cd $d/files && echo *)
# shellcheck disable=SC2086 # the names are words
/ref/xbps-install -C $d/none -i --repository=$d/repo -r $d/root -yU $names >/dev/null ||
    { echo "perf: the packages cannot be installed" >&2; exit 2; }
# xbps-create writes where it is.
cd $d/cwd || exit 2

echo "      each with the C tool, the Go tool, the ratio of the two and its limit"

# The start of a tool, which scripts and xbps-src pay thousands of times.
times=200
row start 2 3 xbps-uhelper cmpver 1.0_1 1.0_1
times=1

# An index as large as a distribution's.
R="-C $d/none -i --repository=$d/index -r $d/new"
# shellcheck disable=SC2086 # the options are words
{
    row search 1.2 1.5 xbps-query $R -Rs number
    row repo-property 1.2 1.5 xbps-query $R -Rp pkgver pkg00100
    row repo-revdeps 1.2 1.5 xbps-query $R -RX pkg00000
    row repo-deptree 1.2 1.5 xbps-query $R -Rx pkg07999 --fulldeptree
    row install-dry 1.2 1.5 xbps-install $R -n pkg07999 pkg07998 pkg07997
}

# An installed system of 300 packages.
L="-C $d/none -r $d/root"
# shellcheck disable=SC2086 # the options are words
{
    row list 1.5 2.5 xbps-query $L -l
    row files 1.5 2.5 xbps-query $L -f p0004
    row owned-by 1.5 3 xbps-query $L -o "/usr/bin/p0004*"
    row revdeps 1.5 2.5 xbps-query $L -X p0000
    row remove-dry 1.5 2.5 xbps-remove $L -n p0299
    row check-all 1.5 2.5 xbps-pkgdb $L -a
}

# Packages read, unpacked and written.
F="-C $d/none -i --repository=$d/repo"
# shellcheck disable=SC2086 # the options and names are words
{
    row repo-owned-by 1.2 3 xbps-query $F -r $d/new -Ro "/usr/bin/p0004*"
    prep="rm -rf $d/w; mkdir $d/w"
    row install 1.6 3.5 xbps-install $F -r $d/w -yU $names
    prep="rm -f $d/repo/*-repodata"
    row index-add 1.5 2 xbps-rindex -a $d/repo/*.xbps
    prep=
    row index-add-same 1.5 3.5 xbps-rindex -a $d/repo/*.xbps
    prep="rm -f $d/cwd/*"
    row create 1.5 4 xbps-create -q -A noarch -n all-1.0_1 -s All $d/files
    prep=
    row digest 1.5 2.5 xbps-digest $d/index/x86_64-repodata
}

[ "$rows" -gt 0 ] || { echo "perf: no row has '$part' in its name" >&2; exit 2; }
echo "$rows rows, $fails above a limit"
[ "$fails" -eq 0 ]
