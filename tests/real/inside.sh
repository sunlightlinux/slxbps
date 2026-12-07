#!/bin/sh
# inside.sh — runs in the reference container; see run.sh.
#
# Two roots, /r/ref for the C tools and /r/slx for the Go tools, each
# with its own cache. The same commands go to both. After each step the
# two are compared: every path with its type, mode, owner, size and
# link target; the contents of every file, the package database and the
# files lists among them; what the tools printed; their exit statuses.
set -u

MIRROR="${MIRROR:-https://repo-default.voidlinux.org/current}"
[ $# -gt 0 ] || set -- base-files coreutils bash grep sed gawk findutils shadow \
    util-linux tar gzip xz zstd ncurses openssl ca-certificates curl git perl \
    python3 gcc make pkg-config vim nano dbus eudev kmod iproute2 openssh sudo man-db

# Files whose contents are not the tools' doing: a random id, and
# ldconfig's cache of the inodes and times it saw.
RANDOM_FILES='\./var/lib/dbus/machine-id|\./var/cache/ldconfig/aux-cache'

fail=0

# both NAME COMMAND...: the command with each set of tools; @R@ is the
# root, @C@ its cache.
both() {
    name=$1; shift
    for t in ref slx; do
        cmd=$(echo "$*" | sed "s#@R@#/r/$t#g;s#@C@#/c/$t#g")
        (PATH=/$t:/usr/bin:/bin; eval "$cmd") >/tmp/$t.out 2>&1
        echo "exit status $?" >>/tmp/$t.out
    done
    compare "$name"
}

compare() {
    for t in ref slx; do
        (cd /r/$t && find . -printf '%M %u:%g %s %p -> %l\n' | sort -k4) >/tmp/$t.tree
        (cd /r/$t && find . -type f -print0 | sort -z | xargs -0 sha256sum |
            grep -Ev "  ($RANDOM_FILES)\$") >/tmp/$t.sums
        # Download progress (how many lines of it depends on timing),
        # rates and free space are not the tools'.
        sed "s#/[rc]/$t#DIR#g;/: \[.*ETA: /d;s/\[avg rate: .*\]/RATE/;s/^Space available on disk: .*/FREE/" \
            /tmp/$t.out >/tmp/$t.log
    done
    for what in tree sums log; do
        if ! diff /tmp/ref.$what /tmp/slx.$what >/tmp/diff.$what; then
            echo "DIFF [$what] $1"
            head -n "${VERBOSE:-10}" /tmp/diff.$what
            fail=1
        fi
    done
    echo "$1: $(wc -l </tmp/slx.tree) paths, $(wc -l </tmp/slx.sums) files, $(tail -n 1 /tmp/slx.out)"
}

for t in ref slx; do
    mkdir -p /r/$t/var/db/xbps/keys /c/$t
    cp /var/db/xbps/keys/*.plist /r/$t/var/db/xbps/keys/
done

I="xbps-install -r @R@ -c @C@ -R $MIRROR"
both "install" "$I -Sy $*"
if grep -q '^exit status 0' /tmp/ref.out; then
    first=$1
    both "check" "xbps-pkgdb -r @R@ -a"
    both "list" "xbps-query -r @R@ -l; xbps-query -r @R@ -m; xbps-query -r @R@ -O"
    both "reinstall" "$I -fy $first"
    both "reconfigure" "xbps-reconfigure -r @R@ -fa"
    both "remove" "xbps-remove -r @R@ -Ry $first"
    both "orphans" "xbps-remove -r @R@ -oy"
    both "clean cache" "xbps-remove -r @R@ -c @C@ -O | sort; ls @C@ | wc -l"
    # Each reads what the other wrote.
    PATH=/slx:/usr/bin:/bin xbps-pkgdb -r /r/ref -a || { echo "DIFF the Go xbps-pkgdb finds fault with the C tools' root"; fail=1; }
    PATH=/ref:/usr/bin:/bin xbps-pkgdb -r /r/slx -a || { echo "DIFF the C xbps-pkgdb finds fault with the Go tools' root"; fail=1; }
else
    echo "the C tools could not install: nothing to compare"
    tail -n 5 /tmp/ref.out
    fail=1
fi

if [ $fail = 0 ]; then echo "real packages: the two roots are the same"; else echo "real packages: differences"; fi
exit $fail
