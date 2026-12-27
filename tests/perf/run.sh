#!/bin/sh
# run.sh — what the Go tools take beside the C tools: processor time and
# memory, in the reference container of tests/container.
#
#   ./tests/perf/run.sh                 # every row
#   ./tests/perf/run.sh rindex          # those whose name has this in it
#   KEEP_IMAGE=1 ./tests/perf/run.sh
#   ROUNDS=15 ./tests/perf/run.sh       # on a machine with other work
#
# A row fails for a ratio, never for a time. See README.md.
set -u

PF_DIR="$(cd "$(dirname "$0")" && pwd)"
CT_DIR="$PF_DIR/../container"
export CT_DIR
. "$CT_DIR/lib.sh"
BUILD="$PF_DIR/_build"   # not the binaries of a container run

if ! "$RUNTIME" info >/dev/null 2>&1; then
    echo "perf: '$RUNTIME' is not usable (daemon down, or no permission)" >&2
    exit 2
fi
if [ "${KEEP_IMAGE:-0}" != "1" ] || ! "$RUNTIME" image inspect "$IMAGE" >/dev/null 2>&1; then
    echo "building $IMAGE ..."
    build_image || { echo "image build failed" >&2; exit 2; }
fi
build_tools || { echo "go build failed" >&2; exit 2; }
(cd "$TOP" && CGO_ENABLED=0 go build -trimpath -o "$BUILD/aux/" ./tests/perf/tools/...) ||
    { echo "go build failed" >&2; exit 2; }

"$RUNTIME" run --rm -e ROUNDS="${ROUNDS:-7}" \
    -v "$BUILD/bin:/slx:ro,z" -v "$BUILD/aux:/aux:ro,z" -v "$PF_DIR:/perf:ro,z" \
    "$IMAGE" sh /perf/inside.sh "${1:-}"
