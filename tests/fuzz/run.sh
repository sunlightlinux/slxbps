#!/bin/bash
# run.sh — search with every fuzz target of the module, one after
# another. The targets are discovered, not listed.
#
#   ./tests/fuzz/run.sh
#   FUZZTIME=60s ./tests/fuzz/run.sh
#
# Go's fuzz engine can fail a clean run with "context deadline exceeded"
# when -fuzztime ends while a worker is mid-call. That is told from a
# find by two things: the engine wrote no input under testdata/fuzz, and
# it said nothing besides that message. Such a run is made again, twice
# at most, and then only warned about; any other failure ends the script
# with status 1. selftest.sh checks this with a go that is not one.
set -u -o pipefail

cd "$(dirname "$0")/../.." || exit 2
tries=3
out=$(mktemp) || exit 2
trap 'rm -f "$out"' EXIT

inputs() { find . -path '*/testdata/fuzz/*' -type f | sort; }

# only_deadline TARGET — $out has the engine's deadline message, and
# nothing else but progress and the lines that go with any failure.
only_deadline() {
    grep -qx '    context deadline exceeded' "$out" &&
        ! grep -qvE -e '^fuzz: elapsed: ' -e "^--- FAIL: $1 \([0-9.]+s\)\$" \
            -e '^    context deadline exceeded$' -e '^FAIL$' \
            -e '^exit status 1$' -e '^FAIL[[:space:]][^[:space:]]+[[:space:]][0-9.]+s$' "$out"
}

n=0
for pkg in $(go list ./...); do
    for target in $(go test -list '^Fuzz' "$pkg" | grep '^Fuzz' || true); do
        echo "::group::$pkg $target"
        before=$(inputs)
        try=1
        until go test -run '^$' -fuzz "^${target}\$" -fuzztime "${FUZZTIME:-20s}" "$pkg" 2>&1 | tee "$out"; do
            if [ "$(inputs)" != "$before" ] || ! only_deadline "$target"; then
                echo "::error::$pkg $target failed"
                exit 1
            fi
            if [ "$try" -ge "$tries" ]; then
                echo "::warning::$pkg $target: engine deadline with no failing input, $tries times; not counted as a failure"
                break
            fi
            echo "::warning::$pkg $target: engine deadline with no failing input, running again"
            try=$((try + 1))
        done
        echo "::endgroup::"
        n=$((n + 1))
    done
done
echo "fuzzed $n targets"
[ "$n" -gt 0 ] || { echo "::error::no fuzz target found"; exit 1; }
