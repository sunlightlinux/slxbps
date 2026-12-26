#!/bin/bash
# selftest.sh — prove that run.sh fails for a find, and only for one.
#
# run.sh is run in a directory of its own with a `go` that prints what
# the real one does: a pass, the engine's deadline message, a find that
# wrote its input, and failures that wrote none.
set -u

here="$(cd "$(dirname "$0")" && pwd)"
top=$(mktemp -d) || exit 2
trap 'rm -rf "$top"' EXIT
mkdir -p "$top/bin" "$top/tests/fuzz"
cp "$here/run.sh" "$top/tests/fuzz/"

# Each line of $top/plan is what one fuzzing run does.
cat >"$top/bin/go" <<'EOF'
#!/bin/bash
case "$*" in
list*) echo example.org/p; exit ;;
*-list*) printf 'FuzzOne\nok  \texample.org/p\t0.002s\n'; exit ;;
esac
do=$(head -n 1 plan)
sed -i 1d plan
echo "fuzz: elapsed: 0s, gathering baseline coverage: 5/5 completed, now fuzzing with 4 workers"
deadline() { printf -- '--- FAIL: FuzzOne (21.01s)\n    context deadline exceeded\n'; }
case $do in
pass) printf 'PASS\nok  \texample.org/p\t21.035s\n'; exit 0 ;;
deadline) deadline ;;
find)
    mkdir -p testdata/fuzz/FuzzOne
    echo x >testdata/fuzz/FuzzOne/0a1b
    printf -- '--- FAIL: FuzzOne (0.05s)\n    --- FAIL: FuzzOne (0.00s)\n        x_test.go:9: bad\n    \n    Failing input written to testdata/fuzz/FuzzOne/0a1b\n' ;;
find-quiet) # an input written, and only the deadline said
    mkdir -p testdata/fuzz/FuzzOne
    echo x >testdata/fuzz/FuzzOne/0a1b
    deadline ;;
seed) # a seed that fails, with the same words in its message
    printf -- '--- FAIL: FuzzOne (0.05s)\n    --- FAIL: FuzzOne/seed#0 (0.00s)\n        x_test.go:9: fetch:\n    context deadline exceeded\n' ;;
build) printf '# example.org/p\n./x.go:3:1: syntax error\nFAIL\texample.org/p [build failed]\n'; exit 1 ;;
esac
printf 'FAIL\nexit status 1\nFAIL\texample.org/p\t21.041s\n'
exit 1
EOF
chmod +x "$top/bin/go"

fail=0
# check STATUS WARNINGS RUN... — run.sh ends with STATUS, having warned
# WARNINGS times and made every one of the runs.
check() {
    local want=$1 warns=$2 out rc got
    shift 2
    rm -rf "$top/testdata"
    printf '%s\n' "$@" >"$top/plan"
    out=$(PATH="$top/bin:$PATH" "$top/tests/fuzz/run.sh" 2>&1)
    rc=$?
    got=$(grep -c '^::warning::' <<<"$out")
    if [ "$rc" != "$want" ] || [ "$got" != "$warns" ] || [ -s "$top/plan" ]; then
        echo "selftest: $*: status $rc and $got warnings, not $want and $warns; runs not made: $(tr '\n' ' ' <"$top/plan")"
        printf '%s\n' "$out" | sed 's/^/    /'
        fail=1
    fi
}
check 0 0 pass
check 0 1 deadline pass
check 0 2 deadline deadline pass
check 0 3 deadline deadline deadline
check 1 0 find
check 1 1 deadline find
check 1 2 deadline deadline find
check 1 0 find-quiet
check 1 0 seed
check 1 0 build
[ $fail -eq 0 ] && echo "selftest: ok (a find fails the run, the engine's deadline does not)"
exit $fail
