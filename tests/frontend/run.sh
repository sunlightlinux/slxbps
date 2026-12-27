#!/bin/sh
# run.sh — the slxbps command, tried in the reference container.
#
#   ./tests/frontend/run.sh             # over the Go tools, then over the C tools
#   KEEP_IMAGE=1 ./tests/frontend/run.sh
#   VERBOSE=1 ./tests/frontend/run.sh   # show every step
#
# slxbps has no C original to be compared with; inside.sh says what
# each step has to print and leave. See README.md.
set -u

FE_DIR="$(cd "$(dirname "$0")" && pwd)"
CT_DIR="$FE_DIR/../container"
export CT_DIR
. "$CT_DIR/lib.sh"

if ! "$RUNTIME" info >/dev/null 2>&1; then
    echo "frontend: '$RUNTIME' is not usable (daemon down, or no permission)" >&2
    exit 2
fi
if [ "${KEEP_IMAGE:-0}" != "1" ] || ! "$RUNTIME" image inspect "$IMAGE" >/dev/null 2>&1; then
    echo "building $IMAGE ..."
    build_image || { echo "image build failed" >&2; exit 2; }
fi
build_tools || { echo "go build failed" >&2; exit 2; }

# The count tools/stats gives the documentation is held against the
# steps that are run.
STEPS=$(cd "$FE_DIR/../.." && go run ./tools/stats | sed -n 's/^front-end steps: *//p')
[ -n "$STEPS" ] || { echo "frontend: tools/stats gave no number of steps" >&2; exit 2; }

# slxbps runs the xbps tools; which ones is its business only through
# SLXBPS_TOOLS. With the C tools behind it everything has to go the
# same way.
status=0
for tools in /slx /ref; do
    "$RUNTIME" run --rm -e VERBOSE="${VERBOSE:-}" -e SLXBPS_TOOLS=$tools -e STEPS="$STEPS" \
        -v "$BUILD/bin:/slx:ro,z" -v "$BUILD/aux:/aux:ro,z" \
        -v "$CT_DIR:/ct:ro,z" -v "$FE_DIR:/fe:ro,z" \
        -v "$FE_DIR/../../shell:/shell:ro,z" \
        -v "$FE_DIR/../../completions:/completions:ro,z" \
        "$IMAGE" sh /fe/inside.sh || status=1
done
exit $status
