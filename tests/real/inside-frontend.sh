#!/bin/sh
# inside-frontend.sh — runs in a container of an old Void Linux image;
# see frontend.sh.
set -u
mkdir /t && cp /slx/xbps-* /slx/slxbps /t/
export PATH=/t:/usr/bin:/bin SLXBPS_TOOLS=/t
fails=0
O=/tmp/out

# t STATUS COMMAND: run, check the status; "has" then looks at what
# it printed.
t() {
    want=$1; shift
    last="$*"
    eval "$*" >$O 2>&1
    got=$?
    [ -n "${VERBOSE:-}" ] && { echo "+ $last"; tail -n 5 $O | sed 's/^/    /'; }
    [ "$got" = "$want" ] || fail "status $got, want $want"
}
fail() {
    fails=$((fails + 1))
    echo "FAIL $last"
    echo "     $1"
    tail -n 15 $O | sed 's/^/     | /'
}
has() { grep -qF -- "$1" $O || fail "no line with: $1"; }
hasnot() { grep -qF -- "$1" $O && fail "has: $1"; }

# The image's repository is declared by a package's file. It is
# disabled, through a copy, and the mirror added under a name.
t 0 slxbps list-repo
has "enabled"
name=$(slxbps --json list-repo | sed -n 's/.*"name": "\(.*\)",/\1/p' | head -n 1)
t 0 slxbps disable-repo "$name"
# With none enabled, slxbps says so instead of "up to date".
t 1 slxbps list-upgrades
has "no repository is enabled"
t 0 slxbps add-repo mirror "$MIRROR"
t 0 "slxbps --json list-repo"
has '"url": "'"$MIRROR"'"'
t 0 cat /usr/share/xbps.d/00-repository-main.conf
has "repository="

# The upgrade: XBPS asks for the xbps package first, slxbps does that
# and goes on. The record starts with what the image had.
before=$(xbps-query -l | wc -l)
t 0 slxbps list-upgrades --sync
has "xbps "
t 0 slxbps -y upgrade
has "updated"
t 0 slxbps list-upgrades
has "Every package is up to date."
t 0 slxbps history
has "snapshot"
has "upgrade"
t 0 "slxbps --json history 2"
has '"type": "upgrade"'
has '"status": 0'
upgraded=$(slxbps --json history 2 | grep -c '"old":')
[ "$upgraded" -gt 10 ] || { last="the upgrade"; fail "only $upgraded packages changed"; }
# The packaged xbps-pkgdb, the C one and by now the current one, judges
# the system.
t 0 /usr/bin/xbps-pkgdb -a

# The versions the image had are in no repository and were never
# downloaded here: there is no way back to them, and slxbps says so
# before it changes anything.
t 1 slxbps -y history --takeback 1
has "these versions are neither in the repositories nor in the cache"
has "Nothing was changed."
t 0 slxbps list-upgrades
has "Every package is up to date."

# Install, remove, undo, go back: real packages, signatures verified.
t 0 slxbps -y install tree
has "tree-"
t 0 slxbps why tree
has "was installed on request."
t 0 slxbps files tree
has "/usr/bin/tree"
t 0 slxbps -y install nano
t 0 slxbps -y remove tree
t 0 slxbps -y history --undo
has "tree-"
t 0 "xbps-query -l | grep -c '^ii tree-'"
t 0 slxbps -y history --takeback 2
t 1 "xbps-query -l | grep -E '^ii (tree|nano)-'"
t 0 slxbps -y history --undo
t 0 "xbps-query -l | grep -c '^ii nano-'"
t 0 /usr/bin/xbps-pkgdb -a
# Nothing of the downloaded packages is obsolete, and nothing is lost.
t 0 slxbps delete-cache
has "Removed 0 packages"
t 0 slxbps history
has "takeback"

after=$(xbps-query -l | wc -l)
ops=$(slxbps --json history | grep -c '"id":')
if [ $fails = 0 ]; then
    echo "frontend: $before packages upgraded ($upgraded changed), $after now, $ops operations recorded; all as expected"
else
    echo "frontend: $fails FAILED"
fi
[ $fails = 0 ]
