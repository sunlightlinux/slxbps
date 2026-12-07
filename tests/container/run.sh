#!/bin/sh
# run.sh — container suite: the Go tools against the C xbps of a stock
# Void Linux container, command by command.
#
#   ./tests/container/run.sh                  # all case files
#   ./tests/container/run.sh cases/query.cases
#   VERBOSE=20 ./tests/container/run.sh       # up to 20 diff lines per case
#   KEEP_IMAGE=1 ./tests/container/run.sh     # skip the image rebuild
#
# Every line of a case file is a shell command; it is run once with the
# C tools and once with the Go tools, and stdout, stderr and the exit
# status must be identical. See README.md.
set -u

CT_DIR="$(cd "$(dirname "$0")" && pwd)"
export CT_DIR
. "$CT_DIR/lib.sh"

if ! "$RUNTIME" info >/dev/null 2>&1; then
    echo "container suite: '$RUNTIME' is not usable (daemon down, or no permission)" >&2
    exit 2
fi
if [ "${KEEP_IMAGE:-0}" != "1" ] || ! "$RUNTIME" image inspect "$IMAGE" >/dev/null 2>&1; then
    echo "building $IMAGE ..."
    build_image || { echo "image build failed" >&2; exit 2; }
fi
build_tools || { echo "go build failed" >&2; exit 2; }

if [ $# -eq 0 ]; then
    set -- "$CT_DIR"/cases/*.cases
fi
files=
for c in "$@"; do
    files="$files /ct/cases/$(basename "$c")"
done
compare $files
