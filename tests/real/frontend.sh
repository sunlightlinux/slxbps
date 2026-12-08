#!/bin/sh
# frontend.sh — the slxbps command on a real system: an old Void Linux
# image upgraded with "slxbps upgrade", then packages installed,
# removed and gone back to, with real signed packages.
#
#   ./tests/real/frontend.sh
#   OLD_IMAGE=ghcr.io/void-linux/void-glibc-full:20231230R1 ./tests/real/frontend.sh
#
# Needs the network. See README.md.
set -u

REAL_DIR="$(cd "$(dirname "$0")" && pwd)"
CT_DIR="$REAL_DIR/../container"
export CT_DIR
. "$CT_DIR/lib.sh"

OLD_IMAGE="${OLD_IMAGE:-ghcr.io/void-linux/void-glibc-full:20240526R1}"
MIRROR="${MIRROR:-https://repo-default.voidlinux.org/current}"

if ! "$RUNTIME" info >/dev/null 2>&1; then
    echo "frontend: '$RUNTIME' is not usable (daemon down, or no permission)" >&2
    exit 2
fi
build_tools || { echo "go build failed" >&2; exit 2; }

# The system is the container's own root. slxbps runs the Go tools, a
# copy outside the packages' paths: the upgrade replaces the xbps
# package under them.
"$RUNTIME" run --rm -e MIRROR="$MIRROR" -e VERBOSE="${VERBOSE:-}" \
    -v "$BUILD/bin:/slx:ro,z" -v "$REAL_DIR:/real:ro,z" \
    "$OLD_IMAGE" sh /real/inside-frontend.sh
