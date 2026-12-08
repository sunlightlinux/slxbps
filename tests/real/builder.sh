#!/bin/sh
# builder.sh — the builder's tools on real data, C against Go:
# xbps-checkvers over the whole void-packages tree, xbps-dgraph on the
# real repository, xbps-rindex indexing, signing and cleaning real
# packages.
#
#   ./tests/real/builder.sh
#   MIRROR=... KEEP_IMAGE=1 ./tests/real/builder.sh
#
# Needs the network (a Void mirror and the void-packages tree). See
# README.md.
set -u

REAL_DIR="$(cd "$(dirname "$0")" && pwd)"
CT_DIR="$REAL_DIR/../container"
export CT_DIR
. "$CT_DIR/lib.sh"

if ! "$RUNTIME" info >/dev/null 2>&1; then
    echo "builder: '$RUNTIME' is not usable (daemon down, or no permission)" >&2
    exit 2
fi
if [ "${KEEP_IMAGE:-0}" != "1" ] || ! "$RUNTIME" image inspect "$IMAGE" >/dev/null 2>&1; then
    echo "building $IMAGE ..."
    build_image || { echo "image build failed" >&2; exit 2; }
fi
build_tools || { echo "go build failed" >&2; exit 2; }

exec "$RUNTIME" run --rm -e VERBOSE="${VERBOSE:-}" -e MIRROR="${MIRROR:-}" \
    -v "$BUILD/bin:/slx:ro,z" -v "$REAL_DIR:/real:ro,z" -v "$CT_DIR/fixtures/keys:/keys:ro,z" \
    "$IMAGE" sh /real/inside-builder.sh "$@"
