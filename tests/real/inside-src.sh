#!/bin/sh
# inside-src.sh — runs in the reference container; see src.sh.
#
# One void-packages tree, two masterdirs and two hostdirs. The first
# pair is made and used with the C tools. The second with the Go tools:
# they are the host's xbps, and after the bootstrap they replace the C
# ones inside the masterdir, where xbps-src runs xbps-create,
# xbps-rindex, xbps-install and the rest for the build. The packages of
# the two hostdirs must have the same members in the same order with
# the same modes, owners and times, the same contents, props.plist and
# files.plist among them, and the same index but for the size and hash
# of the package files, whose compressed bytes differ.
set -u

MIRROR="${MIRROR:-https://repo-default.voidlinux.org/current}"
[ $# -gt 0 ] || set -- zlib which ncurses
fail=0

/ref/xbps-install -R "$MIRROR" -Sy git zstd >/tmp/tools.log 2>&1 ||
    { echo "xbps-src: cannot install git and zstd"; tail -n 5 /tmp/tools.log; exit 1; }
useradd -m build
cd /home/build
su build -c 'git clone -q --depth 1 https://github.com/void-linux/void-packages.git' ||
    { echo "xbps-src: cannot clone void-packages"; exit 1; }
cd void-packages
su build -c "echo XBPS_CHROOT_CMD=uunshare >> etc/conf; echo XBPS_MIRROR=$MIRROR >> etc/conf"

# src TOOLS ARGS...: xbps-src with one set of tools as the host's.
src() {
    t=$1; shift
    su build -c "PATH=/$t:/usr/bin:/bin ./xbps-src -m masterdir-$t -H hostdir-$t $*" >>/tmp/src-$t.log 2>&1
}

for t in ref slx; do
    src $t binary-bootstrap || { echo "DIFF bootstrap with the $t tools failed"; tail -n "${VERBOSE:-10}" /tmp/src-$t.log; exit 1; }
done
for b in /slx/xbps-*; do cp "$b" masterdir-slx/usr/bin/; done
echo "in the second masterdir: $(masterdir-slx/usr/bin/xbps-uhelper -V)"

for pkg; do
    for t in ref slx; do
        src $t pkg "$pkg" || { echo "DIFF pkg $pkg with the $t tools failed"; tail -n "${VERBOSE:-10}" /tmp/src-$t.log; fail=1; }
    done
done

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
    if ! [ -s /tmp/sums-ref ] || ! diff /tmp/members-ref /tmp/members-slx >/tmp/d1 || ! diff /tmp/sums-ref /tmp/sums-slx >/tmp/d2; then
        echo "DIFF $b"; head -n "${VERBOSE:-10}" /tmp/d1 /tmp/d2; fail=1
    fi
    n=$((n + 1))
done
for t in ref slx; do
    tar -xOf hostdir-$t/binpkgs/*-repodata index.plist |
        sed '/<key>filename-sha256<\/key>/{n;d};/<key>filename-size<\/key>/{n;d}' >/tmp/index-$t
done
if ! [ -s /tmp/index-ref ] || ! diff /tmp/index-ref /tmp/index-slx >/tmp/d3; then
    echo "DIFF the index"; head -n "${VERBOSE:-10}" /tmp/d3; fail=1
fi

if [ $fail = 0 ]; then echo "xbps-src: $n packages, built the same with both"; else echo "xbps-src: differences"; fi
exit $fail
