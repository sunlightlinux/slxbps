#!/bin/sh
# inside.sh — runs in the container. Runs upstream's shell tests once
# with the C tools and once with the Go tools in front of them, and
# compares the results test by test.
set -u
FILTER="${1:-}"

stage() { # dir — the tests as upstream's Makefiles install them
    mkdir -p "$1"
    (cd /up/xbps && find . -name '*.sh') | while read -r f; do
        mkdir -p "$1/$(dirname "$f")"
        cp "/up/xbps/$f" "$1/${f%.sh}"
        chmod +x "$1/${f%.sh}"
    done
    (cd /up/xbps && find . -mindepth 2 -name Kyuafile) | while read -r f; do
        cp "/up/xbps/$f" "$1/$f"
    done
    {
        echo 'syntax("kyuafile", 1)'
        echo 'test_suite("xbps")'
        (cd "$1" && find . -mindepth 2 -name Kyuafile | sort) | while read -r f; do
            echo "include('${f#./}')"
        done
    } > "$1/Kyuafile"
}

run() { # name path
    stage "/work/$1"
    cd "/work/$1" || exit 2
    # shellcheck disable=SC2086
    PATH="$2" HOME="/work/$1.home" kyua test $FILTER 2>&1 |
        sed -n 's/  ->  \([a-z_]*\).*\[[0-9.]*s\]$/ \1/p' | sort > "/work/$1.results"
    PATH="$2" HOME="/work/$1.home" kyua report --verbose \
        --results-filter=failed,broken > "/work/$1.report" 2>&1
}

base=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
run ref "/ref:$base"
run slx "/slx:/ref:$base"

total=$(wc -l < /work/slx.results)
refpass=$(grep -c ' passed$' /work/ref.results)
slxpass=$(grep -c ' passed$' /work/slx.results)
diff /work/ref.results /work/slx.results > /work/diff
# By name, on either side: a test that the run with the Go tools lost
# differs too, and has a "<" line only.
differ=$(sed -n 's/^[<>] \([^ ]*\) .*/\1/p' /work/diff | sort -u | grep -c .)
if [ "$differ" -ne 0 ]; then
    echo "results that differ (< C tools, > Go tools):"
    cat /work/diff | grep '^[<>]'
    if [ -n "${VERBOSE:-}" ]; then
        echo "--- report of the run with the Go tools"
        head -n "${VERBOSE}" /work/slx.report
    fi
fi
echo "upstream: $total tests, $refpass pass with the C tools, $slxpass with the Go tools in front, $differ differ"
# Tests that all fail with both say nothing of either.
[ "$total" -gt 0 ] && [ "$refpass" -gt 0 ] && [ "$differ" -eq 0 ]
