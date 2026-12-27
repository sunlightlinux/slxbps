#!/bin/sh
# selftest.sh — prove the container suite can fail.
#
# A comparison harness that cannot report a difference passes every
# run. This feeds it cases that must differ (-V carries the
# implementation's own revision) and one case marked as a divergence
# that does not diverge, and checks each is reported.
set -u

CT_DIR="$(cd "$(dirname "$0")" && pwd)"
export CT_DIR
. "$CT_DIR/lib.sh"

"$RUNTIME" image inspect "$IMAGE" >/dev/null 2>&1 || build_image || exit 2
build_tools || exit 2

out=$(compare /ct/selftest/must-fail.cases 2>&1)
rc=$?
fail=0
[ "$rc" -ne 0 ] || { echo "selftest: harness exited 0 on differing cases"; fail=1; }
echo "$out" | grep -q '^DIFF .*xbps-uhelper -V' || { echo "selftest: stdout difference not reported"; fail=1; }
echo "$out" | grep -q '^SAME (expected a divergence): xbps-uhelper cmpver 1 1' || { echo "selftest: stale divergence marker not reported"; fail=1; }
echo "$out" | grep -q '3 cases, 2 unexpected, 0 documented' || { echo "selftest: wrong tally: $out"; fail=1; }
# A Go tool that was not built must not leave the C one to answer for it.
whole=$BUILD
BUILD=$(mktemp -d) || exit 2
cp -r "$whole/bin" "$whole/aux" "$BUILD/" && rm "$BUILD/bin/xbps-digest"
out=$(compare /ct/selftest/must-fail.cases 2>&1)
rc=$?
rm -rf "$BUILD"
BUILD=$whole
[ "$rc" -eq 2 ] && echo "$out" | grep -q '^no Go tool: xbps-digest' ||
    { echo "selftest: a missing Go tool passes: status $rc: $out"; fail=1; }

# The comparisons of tests/real.
"$CT_DIR/../real/selftest.sh" || fail=1

[ $fail -eq 0 ] && echo "selftest: ok (the harness reports differences)"
exit $fail
