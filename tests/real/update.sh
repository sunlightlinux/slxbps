#!/bin/sh
# update.sh — an old Void Linux system brought up to date with the C
# tools and with the Go tools, and the two systems compared.
#
#   ./tests/real/update.sh              # the image of May 2024
#   OLD_IMAGE=ghcr.io/void-linux/void-glibc-full:20231230R1 ./tests/real/update.sh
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
    echo "update: '$RUNTIME' is not usable (daemon down, or no permission)" >&2
    exit 2
fi
build_tools || { echo "go build failed" >&2; exit 2; }
out=$(mktemp -d) || exit 2
trap 'rm -rf "$out"' EXIT
chmod 777 "$out"

# The system is the container's own root, so each set of tools gets a
# container. The C tools are the image's: its old xbps updates itself
# first, as on a real system. The Go tools are a copy outside the
# packages' paths, and do the same steps.
for t in ref slx; do
    "$RUNTIME" run --rm -e MIRROR="$MIRROR" \
        -v "$BUILD/bin:/slx:ro,z" -v "$REAL_DIR:/real:ro,z" -v "$out:/out:z" \
        "$OLD_IMAGE" sh /real/inside-update.sh $t ||
        { echo "update: the container of the $t tools failed" >&2; exit 2; }
done

fail=0
# Two runs that failed alike (no mirror, say) leave two equal systems.
. "$REAL_DIR/lib.sh"
if ! grep -q '^all: status 0' "$out/ref.steps" || grep -q 'status [1-9]' "$out/ref.steps"; then
    echo "update: the C tools did not update the system"; cat "$out/ref.steps"; fail=1
fi
for what in steps tree sums pkgdb; do
    if ! alike "$out/ref.$what" "$out/slx.$what" >"$out/diff"; then
        echo "DIFF [$what]"; head -n "${VERBOSE:-10}" "$out/diff"; fail=1
    fi
done
echo "update: $(grep -c . "$out/slx.tree") paths, $(grep -c . "$out/slx.sums") files; $(tr '\n' ' ' <"$out/slx.steps")"
if [ $fail = 0 ]; then echo "update: the two systems are the same"; else echo "update: differences"; fi
exit $fail
