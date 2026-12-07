#!/bin/sh
# run.sh — the Go tools inside a Void Linux container. See README.md.
set -u

CT_DIR="$(cd "$(dirname "$0")/../tests/container" && pwd)"
export CT_DIR
. "$CT_DIR/lib.sh"

"$RUNTIME" image inspect "$IMAGE" >/dev/null 2>&1 || build_image || exit 2
build_tools || exit 2

tty=-i
[ -t 0 ] && tty=-it
[ $# -eq 0 ] && set -- sh
exec "$RUNTIME" run --rm $tty -v "$BUILD/bin:/slx:ro,z" \
    -e PATH=/slx:/usr/local/bin:/usr/bin:/bin "$IMAGE" "$@"
