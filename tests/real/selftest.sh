#!/bin/sh
# selftest.sh — prove that the comparisons of lib.sh can fail: of two
# runs that differ, and of two that agree on having done nothing. Needs
# neither a container nor the network.
set -u

here="$(cd "$(dirname "$0")" && pwd)"
TMP=$(mktemp -d) || exit 2
trap 'rm -rf "$TMP"' EXIT
W=$TMP/w
mkdir -p "$W/ref" "$W/slx"
. "$here/lib.sh"

bad=0
# check EXPECTED ARGS...: "same ARGS" passes (0) or fails (1).
check() {
    expected=$1; shift
    fail=0
    same "$@" >/dev/null
    [ "$fail" = "$expected" ] || { echo "selftest: same $*: fail=$fail, not $expected"; bad=1; }
}
check 0 "both print" "echo x"
check 0 "each its own directory" "echo @W@/file"
check 1 "they differ" "echo @T@"
check 1 "both fail" "echo no >&2; false"
check 0 -s 1 "both fail, as said" "echo no >&2; false"
check 1 -s 1 "both succeed where a failure is said" "echo x"
check 1 "both print nothing" "true"
check 0 -q "nothing to print" "true"
check 1 "a failure before a sort" "sorted false && echo x"
check 1 "a member that is in neither" "tar -xOf @W@/nosuch index.plist >@W@/member && sha256sum <@W@/member"

: >"$TMP/empty"; : >"$TMP/empty2"; echo a >"$TMP/a"; echo a >"$TMP/a2"; echo b >"$TMP/b"
alike "$TMP/a" "$TMP/a2" >/dev/null || { echo "selftest: alike: equal files differ"; bad=1; }
! alike "$TMP/a" "$TMP/b" >/dev/null || { echo "selftest: alike: a difference passes"; bad=1; }
! alike "$TMP/empty" "$TMP/empty2" >/dev/null || { echo "selftest: alike: two empty files pass"; bad=1; }
! alike "$TMP/none" "$TMP/none2" 2>/dev/null >&2 || { echo "selftest: alike: two missing files pass"; bad=1; }

printf 'x\nexit status 0\n' >"$TMP/log"
ended 0 "$TMP/log" || { echo "selftest: ended: status 0 not seen"; bad=1; }
! ended 1 "$TMP/log" || { echo "selftest: ended: another status passes"; bad=1; }
! ended 0 "$TMP/none" || { echo "selftest: ended: a missing file passes"; bad=1; }

[ $bad = 0 ] && echo "selftest: ok (the comparisons of tests/real can fail)"
exit $bad
