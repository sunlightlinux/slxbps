#!/bin/sh
# Print the path of a new directory to chroot into, for the
# xbps-uchroot and xbps-uunshare cases. It has the mount points the
# tools need (proc, sys, dev, tmp, mnt) and an empty usr, which the
# cases bind mount the container's /usr on (-B /usr:/usr, -b /usr:/usr),
# with bin, lib, lib64 and sbin pointing into it, as Void has them.
#
#   /etc/passwd, /etc/group   the container's
#   /s/script                 executable, no "#!": execvp() gives it to /bin/sh
#   /s/noexec                 mode 644
#   /s/rw/                    mode 777, for writing as nobody
set -e
d=$(mktemp -d)
chmod 755 "$d"
mkdir -p "$d/proc" "$d/sys" "$d/dev" "$d/tmp" "$d/mnt" "$d/usr" "$d/etc" "$d/s/rw"
chmod 777 "$d/s/rw"
for l in bin lib lib64 sbin; do ln -s "usr/$l" "$d/$l"; done
cp /etc/passwd /etc/group "$d/etc/"
printf 'echo "script: $0 $*"\n' >"$d/s/script"
chmod 755 "$d/s/script"
printf 'echo no\n' >"$d/s/noexec"
echo "$d"
