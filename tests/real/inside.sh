#!/bin/sh
# inside.sh — runs in the reference container; see run.sh.
#
# Two roots, /r/ref for the C tools and /r/slx for the Go tools, each
# with its own cache. The same commands go to both. After each step the
# two are compared: every path with its type, mode, owner, size, link
# target and modification time (for what was written during the run,
# only that it was); the contents of every file, the package database and the
# files lists among them; what the tools printed; their exit statuses.
set -u

MIRROR="${MIRROR:-https://repo-default.voidlinux.org/current}"
[ $# -gt 0 ] || set -- base-files coreutils bash grep sed gawk findutils shadow \
    util-linux tar gzip xz zstd ncurses openssl ca-certificates curl git perl \
    python3 gcc make pkg-config vim nano dbus eudev kmod iproute2 openssh sudo man-db

# Files whose contents are not the tools' doing: a random id,
# ldconfig's cache of the inodes and times it saw, and the initramfs
# dracut makes when a kernel is among the packages.
RANDOM_FILES='\./var/lib/dbus/machine-id|\./var/cache/ldconfig/aux-cache|\./boot/initramfs-[^/]*\.img'

fail=0
START=$(date +%s)

. /real/lib.sh

# both NAME COMMAND...: the command with each set of tools; @R@ is the
# root, @C@ its cache. With the C tools it has to succeed: two runs that
# fail alike leave two roots alike.
both() {
    name=$1; shift
    for t in ref slx; do
        cmd=$(echo "$*" | sed "s#@R@#/r/$t#g;s#@C@#/c/$t#g")
        (PATH=/$t:/usr/bin:/bin; eval "$cmd") >/tmp/$t.out 2>&1
        echo "exit status $?" >>/tmp/$t.out
    done
    ended 0 /tmp/ref.out || { echo "DIFF [status] $name: the C tools failed: $(tail -n 3 /tmp/ref.out)"; fail=1; }
    compare "$name"
}

compare() {
    for t in ref slx; do
        (cd /r/$t && find . -printf '%M %u:%g %s %T@ %p -> %l\n' |
            awk -v start="$START" '{ if ($4 + 0 >= start) $4 = "now"; print }' | sort -k5 |
            sed -E "s#^(.*) [0-9]+ now ($RANDOM_FILES) ->\$#\1 SIZE now \2 ->#") >/tmp/$t.tree
        (cd /r/$t && find . -type f -print0 | sort -z | xargs -0 sha256sum |
            grep -Ev "  ($RANDOM_FILES|\./var/db/xbps/pkgdb-0\.38\.plist)\$") >/tmp/$t.sums
        # The package database without the minute each package was
        # installed in.
        sed '/<key>install-date<\/key>/{n;d}' /r/$t/var/db/xbps/pkgdb-0.38.plist 2>/dev/null |
            sha256sum | sed 's/-$/pkgdb, install-date left out/' >>/tmp/$t.sums
        # Download progress (how many lines of it depends on timing),
        # rates and free space are not the tools'; nor the name
        # mkstemp() gave a script, which sh prints with its errors.
        sed "s#/[rc]/$t#DIR#g;s/\.xbps-script-[A-Za-z0-9]\{6\}/.xbps-script-XXXXXX/g;/: \[.*ETA: /d;s/\[avg rate: .*\]/RATE/;s/^Space available on disk: .*/FREE/" \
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
    mkdir -p /c/keep && cp /c/ref/*.xbps /c/keep/
    both "clean cache" "xbps-remove -r @R@ -c @C@ -O | sort; ls @C@ | wc -l"
    # Each reads what the other wrote.
    PATH=/slx:/usr/bin:/bin xbps-pkgdb -r /r/ref -a || { echo "DIFF the Go xbps-pkgdb finds fault with the C tools' root"; fail=1; }
    PATH=/ref:/usr/bin:/bin xbps-pkgdb -r /r/slx -a || { echo "DIFF the C xbps-pkgdb finds fault with the Go tools' root"; fail=1; }

    # The builder's side, on what was downloaded: every package's files
    # packed again by both xbps-create, which must write the same bytes,
    # and the packages indexed by both xbps-rindex, which must write the
    # same index.
    # tar needs the zstd and xz programs to read packages.
    /ref/xbps-install -R "$MIRROR" -Sy zstd xz >/dev/null 2>&1
    n=0
    for p in /c/keep/*.xbps; do
        b=$(basename "$p" .xbps)
        rm -rf /w; mkdir -p /w/d /w/ref /w/slx
        if ! tar -C /w/d -xf "$p" || ! [ -f /w/d/props.plist ]; then
            echo "DIFF [xbps-create] $b could not be unpacked"; fail=1; continue
        fi
        rm -f /w/d/props.plist /w/d/files.plist /w/d/INSTALL /w/d/REMOVE
        for t in ref slx; do
            (cd /w/$t && LC_ALL=C.UTF-8 /$t/xbps-create -q -A "${b##*.}" -n "${b%.*}" -s test --compression none /w/d >out 2>&1; echo "exit status $?" >>out)
        done
        if ! [ -f /w/ref/"$b".xbps ] || ! cmp -s /w/ref/"$b".xbps /w/slx/"$b".xbps || ! cmp -s /w/ref/out /w/slx/out; then
            echo "DIFF [xbps-create] $b"; fail=1
        fi
        n=$((n + 1))
    done
    echo "xbps-create: $n packages packed again by both"
    for t in ref slx; do
        mkdir -p /i/$t; cp /c/keep/*.xbps /i/$t/
        (cd /i/$t && /$t/xbps-rindex -a /i/$t/*.xbps 2>&1 | sed "s#/i/$t#DIR#g" | sort >/tmp/$t.rindex; tar -xOf *-repodata index.plist >/tmp/$t.index) || fail=1
    done
    cmp -s /tmp/ref.index /tmp/slx.index && cmp -s /tmp/ref.rindex /tmp/slx.rindex || { echo "DIFF [xbps-rindex] the index of the downloaded packages"; fail=1; }
    echo "xbps-rindex: $(grep -c '<key>pkgver</key>' /tmp/slx.index) packages indexed by both"
else
    echo "the C tools could not install: nothing to compare"
    tail -n 5 /tmp/ref.out
    fail=1
fi

if [ $fail = 0 ]; then echo "real packages: the two roots are the same"; else echo "real packages: differences"; fi
exit $fail
