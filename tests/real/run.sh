#!/bin/sh
# run.sh — real packages, installed with the C tools and with the Go
# tools, and everything they leave compared.
#
#   ./tests/real/run.sh                 # the default set of packages
#   ./tests/real/run.sh bash git        # these packages
#   MIRROR=https://repo-de.voidlinux.org/current ./tests/real/run.sh
#   KEEP_IMAGE=1 ./tests/real/run.sh    # skip the image rebuild
#
# Needs the network: the packages come from a Void Linux mirror, a few
# hundred megabytes for the default set. See README.md.
set -u

REAL_DIR="$(cd "$(dirname "$0")" && pwd)"
CT_DIR="$REAL_DIR/../container"
export CT_DIR
. "$CT_DIR/lib.sh"

if ! "$RUNTIME" info >/dev/null 2>&1; then
    echo "real packages: '$RUNTIME' is not usable (daemon down, or no permission)" >&2
    exit 2
fi
if [ "${KEEP_IMAGE:-0}" != "1" ] || ! "$RUNTIME" image inspect "$IMAGE" >/dev/null 2>&1; then
    echo "building $IMAGE ..."
    build_image || { echo "image build failed" >&2; exit 2; }
fi
build_tools || { echo "go build failed" >&2; exit 2; }

# Privileged: the packages' INSTALL scripts run chrooted into the roots.
exec "$RUNTIME" run --rm --privileged -e VERBOSE="${VERBOSE:-}" -e MIRROR="${MIRROR:-}" \
    -v "$BUILD/bin:/slx:ro,z" -v "$REAL_DIR:/real:ro,z" \
    "$IMAGE" sh /real/inside.sh "$@"
