#!/bin/sh
# Print the path of a new directory with binary packages for the
# xbps-rindex cases, and no index. The packages are made by the C
# xbps-create, so that they are the same files whichever xbps-rindex is
# looked at:
#
#   foo-1.0_1, foo-1.1_1   noarch
#   foo-0.9_2              noarch, reverts 1.0_1 and 1.1_1
#   bar-2.0_1              x86_64, depends on foo, packaged-with set
#   libz-1_1, libz-2_1     x86_64, provide libz.so.1 and libz.so.2
#   app-1_1, app-2_1       x86_64, need libz.so.1 and libz.so.2
#   arm-1_1                aarch64
#   sub/sub-1_1            noarch, in a directory of its own
set -e
d=$(mktemp -d) s=$(mktemp -d)
mkdir -p "$s/usr/bin" "$d/sub"
echo data > "$s/usr/bin/data"
find "$s" -exec touch -d @1700000000 {} +
cd "$d"
mk() { /ref/xbps-create -q -s "A package" "$@" "$s"; }
mk -A noarch -n foo-1.0_1
mk -A noarch -n foo-1.1_1
mk -A noarch -n foo-0.9_2 -r "1.0_1 1.1_1"
mk -A x86_64 -n bar-2.0_1 -D "foo>=1.0" -B "xbps-src-1" -H http://example.org -l MIT
mk -A x86_64 -n libz-1_1 --shlib-provides "libz.so.1 libzz.so.1"
mk -A x86_64 -n libz-2_1 --shlib-provides "libz.so.2 libzz.so.1"
mk -A x86_64 -n app-1_1 --shlib-requires "libz.so.1 libzz.so.1 libc.so.6"
mk -A x86_64 -n app-2_1 --shlib-requires "libz.so.2"
mk -A aarch64 -n arm-1_1
(cd sub && mk -A noarch -n sub-1_1)
rm -rf "$s"
echo "$d"
