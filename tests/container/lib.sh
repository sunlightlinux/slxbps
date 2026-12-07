# lib.sh — shared settings of the container suite. Sourced by run.sh
# and selftest.sh.

CT_DIR="${CT_DIR:-$(cd "$(dirname "$0")" && pwd)}"
TOP="$(cd "$CT_DIR/../.." && pwd)"
RUNTIME="${CONTAINER_RUNTIME:-docker}"
IMAGE="slxbps-container-test:local"
BUILD="$CT_DIR/_build"   # build output, not tracked

# The reference image: stock Void Linux with the C xbps it ships.
build_image() {
    "$RUNTIME" build -q -t "$IMAGE" -f "$CT_DIR/Dockerfile" "$CT_DIR" >/dev/null
}

# Static binaries, so they run in the container whatever its libc.
build_tools() {
    (cd "$TOP" && CGO_ENABLED=0 go build -trimpath -o "$BUILD/bin/" ./cmd/... &&
        CGO_ENABLED=0 go build -trimpath -o "$BUILD/aux/" ./tests/container/tools/...)
}

# compare FILE... — run the case files (paths as seen in the container).
# PRIVILEGED=1 runs the container with --privileged, which the *.pcases
# files need.
compare() {
    "$RUNTIME" run --rm -e VERBOSE="${VERBOSE:-}" \
        $([ "${PRIVILEGED:-0}" = 1 ] && echo --privileged) \
        -v "$BUILD/bin:/slx:ro,z" -v "$BUILD/aux:/aux:ro,z" -v "$CT_DIR:/ct:ro,z" \
        "$IMAGE" sh /ct/compare.sh "$@"
}
