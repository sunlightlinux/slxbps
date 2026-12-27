#!/bin/sh
# inside-src.sh — runs in the reference container; see src.sh.
#
# One void-packages tree, two masterdirs and two hostdirs. The first
# pair is made and used with the C tools. The second with the Go tools:
# they replace the host's xbps in /usr/bin, and after the bootstrap the
# C ones inside the masterdir, where xbps-src runs xbps-create,
# xbps-rindex, xbps-install and the rest for the build. The packages of
# the two hostdirs must have the same members in the same order with
# the same modes, owners and times, the same contents, props.plist and
# files.plist among them, and the same index but for the size and hash
# of the package files, whose compressed bytes differ.
set -u

MIRROR="${MIRROR:-https://repo-default.voidlinux.org/current}"
# uunshare (user namespaces) or uchroot (the setuid tool).
CHROOT_CMD="${CHROOT_CMD:-uunshare}"
# An architecture to build for, other than the host's (xbps-src -a).
CROSS="${CROSS:-}"
[ $# -gt 0 ] || set -- zlib which ncurses
fail=0

/ref/xbps-install -R "$MIRROR" -Sy git zstd >/tmp/tools.log 2>&1 ||
    { echo "xbps-src: cannot install git and zstd"; tail -n 5 /tmp/tools.log; exit 1; }
useradd -m -G xbuilder build
. /real/lib.sh
cd /home/build
su build -c 'git clone -q --depth 1 https://github.com/void-linux/void-packages.git' ||
    { echo "xbps-src: cannot clone void-packages"; exit 1; }
cd void-packages
su build -c "echo XBPS_CHROOT_CMD=$CHROOT_CMD >> etc/conf; echo XBPS_MIRROR=$MIRROR >> etc/conf"

# src TOOLS ARGS...: xbps-src, and where its output goes.
src() {
    t=$1; shift
    su build -c "PATH=/usr/bin:/bin ./xbps-src -m masterdir-$t -H hostdir-$t $*" >>/tmp/src-$t.log 2>&1
}

# build TOOLS PACKAGES...
build() {
    t=$1; shift
    src $t binary-bootstrap || { echo "DIFF bootstrap with the $t tools failed"; tail -n "${VERBOSE:-10}" /tmp/src-$t.log; exit 1; }
    if [ $t = slx ]; then
        for b in /slx/xbps-*; do cp "$b" masterdir-slx/usr/bin/; done
        echo "in the second masterdir: $(masterdir-slx/usr/bin/xbps-uhelper -V)"
    fi
    for pkg; do
        src $t ${CROSS:+-a $CROSS} pkg "$pkg" || { echo "DIFF pkg $pkg with the $t tools failed"; tail -n "${VERBOSE:-10}" /tmp/src-$t.log; fail=1; }
    done
}

# First everything with the C tools the image has in /usr/bin. Then
# the Go tools are put there in their place, xbps-uchroot with the
# owner, group and mode of the packaged one, and everything is done
# again. They have to be in /usr/bin: xbps-src puts that directory
# first in PATH before it runs xbps-uunshare or xbps-uchroot, so a
# directory of Go tools in front of PATH would leave those two the C
# ones.
build ref "$@"
for b in /slx/xbps-*; do cp "$b" /usr/bin/ || exit 1; done
chown root:xbuilder /usr/bin/xbps-uchroot && chmod 4750 /usr/bin/xbps-uchroot || exit 1
echo "on the host: $(/usr/bin/xbps-uhelper -V)"
build slx "$@"

for t in ref slx; do (cd hostdir-$t/binpkgs && ls) >/tmp/list-$t; done
diff /tmp/list-ref /tmp/list-slx || { echo "DIFF the two hostdirs have other files"; fail=1; }

n=0
for p in hostdir-ref/binpkgs/*.xbps; do
    b=$(basename "$p")
    for t in ref slx; do
        rm -rf /x/$t; mkdir -p /x/$t
        tar -C /x/$t -xf hostdir-$t/binpkgs/"$b" || { echo "DIFF $b of the $t tools does not unpack"; fail=1; }
        (cd /x/$t && find . -type f -print0 | sort -z | xargs -0 sha256sum) >/tmp/sums-$t
        # Members in the archive's order: mode, owner, size, time, name.
        tar --numeric-owner -tvf hostdir-$t/binpkgs/"$b" >/tmp/members-$t
    done
    if ! alike /tmp/members-ref /tmp/members-slx >/tmp/d1 || ! alike /tmp/sums-ref /tmp/sums-slx >/tmp/d2; then
        echo "DIFF $b"; head -n "${VERBOSE:-10}" /tmp/d1 /tmp/d2; fail=1
    fi
    n=$((n + 1))
done
for t in ref slx; do
    for r in hostdir-$t/binpkgs/*-repodata; do
        echo "$(basename "$r")"
        tar -xOf "$r" index.plist |
            sed '/<key>filename-sha256<\/key>/{n;d};/<key>filename-size<\/key>/{n;d}'
    done >/tmp/index-$t
done
[ $n -gt 0 ] || { echo "DIFF no package was built"; fail=1; }
# The names of the indexes alone are no index.
if ! grep -q '<key>pkgver</key>' /tmp/index-ref || ! alike /tmp/index-ref /tmp/index-slx >/tmp/d3; then
    echo "DIFF the index"; head -n "${VERBOSE:-10}" /tmp/d3; fail=1
fi

if [ $fail = 0 ]; then echo "xbps-src: $n packages, built the same with both ($CHROOT_CMD${CROSS:+, for $CROSS})"; else echo "xbps-src: differences"; fi
exit $fail
