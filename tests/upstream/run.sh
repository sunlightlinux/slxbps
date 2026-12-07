#!/bin/sh
# run.sh — upstream's own shell tests against the Go tools.
#
#   ./tests/upstream/run.sh                       # all of them
#   ./tests/upstream/run.sh xbps-alternatives     # one directory
#   ./tests/upstream/run.sh libxbps/shell/install_test:install_empty
#   VERBOSE=200 ./tests/upstream/run.sh           # show that much of the failures
#   KEEP_IMAGE=1 ./tests/upstream/run.sh          # skip the image rebuild
#
# xbps/ is a copy of the shell tests of the XBPS source tree (see
# README.md). They are run in the reference container twice: with the C
# tools, and with the Go tools in front of the C tools in PATH, so that
# every tool that is ported is the Go one and the others (xbps-create
# and xbps-rindex build the packages and repositories of most tests)
# are still the C ones. A test must end the same way in both runs.
set -u

UP_DIR="$(cd "$(dirname "$0")" && pwd)"
CT_DIR="$UP_DIR/../container"
export CT_DIR
. "$CT_DIR/lib.sh"

if ! "$RUNTIME" info >/dev/null 2>&1; then
    echo "upstream tests: '$RUNTIME' is not usable (daemon down, or no permission)" >&2
    exit 2
fi
if [ "${KEEP_IMAGE:-0}" != "1" ] || ! "$RUNTIME" image inspect "$IMAGE" >/dev/null 2>&1; then
    echo "building $IMAGE ..."
    build_image || { echo "image build failed" >&2; exit 2; }
fi
build_tools || { echo "go build failed" >&2; exit 2; }

exec "$RUNTIME" run --rm -e VERBOSE="${VERBOSE:-}" \
    -v "$BUILD/bin:/slx:ro,z" -v "$UP_DIR:/up:ro,z" \
    "$IMAGE" sh /up/inside.sh "$@"
