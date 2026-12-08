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
# Repacking keeps a package file of each version the upgrade replaces.
# By the setting, as a system would have it, and not by the option.
echo "repack=true" >/etc/slxbps.conf
t 0 slxbps -y upgrade
rm /etc/slxbps.conf
has "updated"
has "Kept "
cp $O /tmp/upgrade.out
kept=$(grep -c '^Kept ' /tmp/upgrade.out)
refused=$(grep -c ': not repacked: ' /tmp/upgrade.out)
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

# The keys the image came with, sound, one of them the mirror's. What XBPS works with, as slxbps reads it. And the list of
# what is new, which starts where the mirror was first seen.
t 0 slxbps list-keys
has " ok "
has " signs $MIRROR"
[ "$(grep -c ' ok ' $O)" -ge 1 ] && ! grep -q -e mismatch -e unreadable $O || fail "a key that is not sound"
t 0 slxbps status
has "$MIRROR: "
has ", signed"
t 0 slxbps config
has "repository:        $MIRROR"
t 0 slxbps list-newest
has "Nothing new was noticed in the repositories yet"
t 0 "ls /var/db/slxbps/repo-index && slxbps --json search --name xbps | grep -c '\"name\": \"xbps\"'"
t 0 "slxbps list-installed --date | sed -n 2p"
has " 20"

# The versions the image had are in no repository and were never
# downloaded here; the way back to them is what was repacked. The
# image changed configuration files of a few packages, which are
# refused, and those are exactly the versions that going back lacks:
# slxbps says so before it changes anything.
[ "$kept" -gt 10 ] || { last="upgrade with repack=true"; fail "only $kept packages kept"; }
if [ "$refused" -gt 0 ]; then
    t 1 slxbps -y history --takeback 1
    has "these versions are neither in the repositories nor in the cache"
    has "Nothing was changed."
    missing=$(grep -c '^  [^ ]*-[^-]*_[0-9]*$' $O)
    [ "$missing" = "$refused" ] || fail "$missing versions missing, $refused not repacked"
else
    t 0 slxbps -n history --takeback 1
    has "from the package files slxbps kept"
fi
t 0 slxbps list-upgrades
has "Every package is up to date."

# Repacked files install: the old versions that the system can take
# one at a time are put back from them, the packaged xbps-pkgdb finds
# every file of theirs as their lists say, and an upgrade follows.
back=0
for f in /var/db/slxbps/files/*.xbps; do
    [ $back -lt 8 ] || break
    slxbps -n install --force "$f" >/dev/null 2>&1 || continue
    t 0 slxbps -y install --force "$f"
    back=$((back + 1))
done
[ "$back" -ge 3 ] || { last="install of repacked files"; fail "only $back could be put back"; }
t 0 /usr/bin/xbps-pkgdb -a
t 0 slxbps -y upgrade
t 0 slxbps list-upgrades
has "Every package is up to date."

# A repacked file is the package: an index made of the files repacked
# from the versions installed now says, of each, what the mirror's
# index says, but for the hash and size of the file. (Another cache
# directory, so that the signed downloads do not make them needless.)
names=$(xbps-query -l | awk '{print $2}' | sed 's/-[^-]*$//')
slxbps -c /tmp/nocache repack $names >/tmp/repack.out 2>&1
mkdir /cmp && cp /var/db/slxbps/files/*.xbps /cmp/ && xbps-rindex -a /cmp/*.xbps >/dev/null 2>&1
compared=0
for p in $names; do
    v=$(xbps-query -p pkgver "$p")
    ls /cmp/"$v".*.xbps >/dev/null 2>&1 || continue
    xbps-query -i --repository=/cmp -RS "$v" 2>/dev/null | grep -v -e '^filename' -e '^repository' >/tmp/a
    xbps-query -i --repository="$MIRROR" -RS "$v" 2>/dev/null | grep -v -e '^filename' -e '^repository' >/tmp/b
    compared=$((compared + 1))
    [ -s /tmp/a ] && cmp -s /tmp/a /tmp/b || { last="repack of $v"; diff /tmp/a /tmp/b >$O; fail "its properties are not the mirror's"; }
done
[ "$compared" -gt 40 ] || { last="repack of everything"; fail "only $compared compared"; }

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
# A program gone and another overwritten: the check finds them, and
# --reinstall puts back this version from the signed package in the
# cache.
rm /usr/bin/nano; echo broken >/usr/bin/tree
t 1 slxbps -n check --reinstall
has "ERROR: nano: files check FAILED."
has "ERROR: tree: files check FAILED."
has "Every version is available: 2 from the cache, 0 from the repositories."
t 0 slxbps -y check --reinstall
t 0 "nano --version | head -n 1; tree --version"
has "GNU nano"
has "tree v"
t 0 /usr/bin/xbps-pkgdb -a
# Nothing of the downloaded packages is obsolete, and nothing is lost.
t 0 slxbps delete-cache
has "Removed 0 packages"
t 0 slxbps history
has "takeback"

after=$(xbps-query -l | wc -l)
ops=$(slxbps --json history | grep -c '"id":')
if [ $fails = 0 ]; then
    echo "frontend: $before packages upgraded ($upgraded changed, $kept old versions repacked, $refused refused), $back put back from repacked files, $compared repacked files identical to the mirror's packages, $after now, $ops operations recorded; all as expected"
else
    echo "frontend: $fails FAILED"
fi
[ $fails = 0 ]
