#!/bin/sh
# inside-update.sh ref|slx — runs in a container of an old Void Linux
# image; see update.sh. Leaves in /out what the two runs are compared
# by: the result of each step, every path of the system, the contents
# of every file, the package database.
t=$1
mkdir -p /etc/xbps.d
echo "repository=$MIRROR" >/etc/xbps.d/00-repository-main.conf
if [ "$t" = slx ]; then
    mkdir /t && cp /slx/xbps-* /t/
    PATH=/t:/usr/bin:/bin
fi
{
    # Installed, updated, configured: the old xbps ends its summary
    # otherwise than the current one.
    xbps-install -Suy xbps >/out/$t.log 2>&1; echo "xbps: status $?, $(tail -n 1 /out/$t.log | cut -d, -f2-4)"
    xbps-install -Suy >>/out/$t.log 2>&1; echo "all: status $?, $(tail -n 1 /out/$t.log | cut -d, -f2-4)"
    xbps-install -Suy >>/out/$t.log 2>&1; echo "again: status $?"
    xbps-remove -oy >>/out/$t.log 2>&1; echo "orphans: status $?"
    # The packaged xbps-pkgdb, the C one and by now the current one,
    # judges both systems.
    /usr/bin/xbps-pkgdb -a >>/out/$t.log 2>&1; echo "check: status $?"
    echo "$(xbps-query -l | wc -l) packages"
} >/out/$t.steps
cd /
# A directory's size is the file system's business (here the layers of
# the container's), and so are the files docker writes.
find bin etc usr var/db/xbps opt boot lib lib32 lib64 sbin -xdev \
    ! -path etc/hostname ! -path etc/hosts ! -path etc/resolv.conf \
    \( -type d -printf '%M %u:%g - %p\n' -o -printf '%M %u:%g %s %p -> %l\n' \) 2>/dev/null |
    sort -k4 >/out/$t.tree
find etc usr var/db/xbps boot -xdev -type f ! -path etc/hostname ! -path etc/hosts \
    ! -path etc/resolv.conf ! -name 'pkgdb-*.plist' ! -path var/cache/ldconfig/aux-cache -print0 2>/dev/null |
    sort -z | xargs -0 sha256sum >/out/$t.sums
sed '/<key>install-date<\/key>/{n;d}' /var/db/xbps/pkgdb-0.38.plist >/out/$t.pkgdb
