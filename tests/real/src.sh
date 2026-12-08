#!/bin/sh
# src.sh — xbps-src builds packages with the C tools and with the Go
# tools, and the packages are compared.
#
#   ./tests/real/src.sh                  # zlib, which and ncurses
#   ./tests/real/src.sh zlib             # these source packages
#   MIRROR=... KEEP_IMAGE=1 ./tests/real/src.sh
#   CHROOT_CMD=uchroot ./tests/real/src.sh   # through the setuid xbps-uchroot
#   CROSS=aarch64 ./tests/real/src.sh zlib   # a cross build (xbps-src -a)
#
# Needs the network (a Void mirror, the void-packages tree, the sources
# of the packages) and takes some minutes. See README.md.
set -u

REAL_DIR="$(cd "$(dirname "$0")" && pwd)"
CT_DIR="$REAL_DIR/../container"
export CT_DIR
. "$CT_DIR/lib.sh"

if ! "$RUNTIME" info >/dev/null 2>&1; then
    echo "xbps-src: '$RUNTIME' is not usable (daemon down, or no permission)" >&2
    exit 2
fi
if [ "${KEEP_IMAGE:-0}" != "1" ] || ! "$RUNTIME" image inspect "$IMAGE" >/dev/null 2>&1; then
    echo "building $IMAGE ..."
    build_image || { echo "image build failed" >&2; exit 2; }
fi
build_tools || { echo "go build failed" >&2; exit 2; }

# Privileged: xbps-src works in namespaces of its own.
exec "$RUNTIME" run --rm --privileged -e VERBOSE="${VERBOSE:-}" -e MIRROR="${MIRROR:-}" -e CHROOT_CMD="${CHROOT_CMD:-}" -e CROSS="${CROSS:-}" \
    -v "$BUILD/bin:/slx:ro,z" -v "$REAL_DIR:/real:ro,z" \
    "$IMAGE" sh /real/inside-src.sh "$@"
