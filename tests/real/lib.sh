# lib.sh — how the scripts of tests/real hold the C tools' answer against
# the Go tools'. Sourced; selftest.sh tries it.
#
# Two runs that failed alike, or printed nothing alike, leave nothing to
# tell them apart and prove nothing: the C tools' run has to end as it is
# said to and to have something to compare.

TMP=${TMP:-/tmp}
W=${W:-/w}
fail=0
n=0

# same [-s STATUS] [-q] NAME COMMAND...: run COMMAND with each set of
# tools; @T@ in it is the tools' directory, @W@ the working one. Standard
# output, standard error and the exit status must be the same, and the
# status STATUS (0). -q: nothing may be what there is to print.
same() {
    want=0 quiet=
    while :; do
        case $1 in
            -s) want=$2; shift 2 ;;
            -q) quiet=1; shift ;;
            *) break ;;
        esac
    done
    name=$1; shift
    for t in ref slx; do
        cmd=$(echo "$*" | sed "s#@T@#/$t#g;s#@W@#$W/$t#g")
        (eval "$cmd") >$TMP/$t.raw 2>$TMP/$t.err
        echo $? >$TMP/$t.rc
        sed "s#$W/$t#W#g;s/ GIT: [^ ]* / GIT: REV /" $TMP/$t.raw >$TMP/$t.out
        sed -i "s#$W/$t#W#g" $TMP/$t.err
    done
    n=$((n + 1))
    why=
    [ -n "$quiet" ] || [ -s $TMP/ref.out ] || [ -s $TMP/ref.err ] || why="nothing printed to compare"
    read -r rc <$TMP/ref.rc
    [ "$rc" = "$want" ] || why="the C tools ended with status $rc, not $want"
    if [ -n "$why" ] || ! cmp -s $TMP/ref.rc $TMP/slx.rc ||
        ! cmp -s $TMP/ref.out $TMP/slx.out || ! cmp -s $TMP/ref.err $TMP/slx.err; then
        echo "DIFF $name${why:+: $why}"
        diff $TMP/ref.rc $TMP/slx.rc
        diff $TMP/ref.out $TMP/slx.out | head -n "${VERBOSE:-8}"
        diff $TMP/ref.err $TMP/slx.err | head -n "${VERBOSE:-8}"
        fail=1
    fi
}

# sorted COMMAND...: what COMMAND prints on either stream, sorted, and
# its status, which a pipe into sort would lose.
sorted() {
    "$@" >$TMP/sorted 2>&1
    sorted_rc=$?
    sort $TMP/sorted
    return $sorted_rc
}

# ended STATUS FILE: the last line of FILE says the run ended with STATUS.
ended() {
    [ "$(tail -n 1 "$2" 2>/dev/null)" = "exit status $1" ]
}

# alike REF SLX: the two files are the same, and there is something in
# them.
alike() {
    [ -s "$1" ] || { echo "nothing to compare: $1 is empty or missing"; return 1; }
    diff "$1" "$2"
}
