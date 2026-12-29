#!/bin/sh
# inside.sh — runs in the reference container; see run.sh.
#
# t STATUS COMMAND runs a command and checks its exit status; what it
# printed, with the fixture's directory written as DIR, is then looked
# at by "is" (the whole output) and "has"/"hasnot" (a line or part).
# Columns are as wide as their longest value, a directory name or a
# date among them, so runs of blanks count as two.
set -u
# As root, slxbps runs a tool of SLXBPS_TOOLS only when no other user
# may replace it; the tools mounted from the host are the host user's.
# Root's copies of them are what it runs.
mkdir -p /opt/slx && cp /slx/* /opt/slx/ && chown -R 0:0 /opt/slx && chmod 755 /opt/slx
if [ "${SLXBPS_TOOLS:-/slx}" = /slx ]; then
    export SLXBPS_TOOLS=/opt/slx
fi
export PATH=/opt/slx:/usr/bin:/bin
tools=$SLXBPS_TOOLS
fails=0
steps=0
O=/tmp/out

t() {
    want=$1; shift
    steps=$((steps + 1))
    last="$*"
    eval "$*" >$O.raw 2>&1
    got=$?
    sed "s#$d#DIR#g;s#http://127.0.0.1:[0-9]*#URL#g;s/[0-9]\{4\}-[0-9][0-9]-[0-9][0-9] [0-9:]\{5,8\}/DATE/g;s/^Space available on disk: .*/FREE/;s/   */  /g" $O.raw >$O
    [ -n "${VERBOSE:-}" ] && { echo "+ $last"; sed 's/^/    /' $O; }
    if [ "$got" != "$want" ]; then
        fail "status $got, want $want"
    fi
}
fail() {
    fails=$((fails + 1))
    echo "FAIL [$tools] $last"
    echo "     $1"
    sed 's/^/     | /' $O | head -n 30
}
is() { sed 's/   */  /g' >$O.want; cmp -s $O $O.want || { fail "output is not"; diff $O.want $O | sed 's/^/     /' | head -n 20; }; }
has() { grep -qF -- "$(echo "$1" | sed 's/   */  /g')" $O || fail "no line with: $1"; }
hasnot() { grep -qF -- "$1" $O && fail "has: $1"; }

# ---------------------------------------------------------------- repositories
d=$(sh /ct/fixtures/txn-repo.sh); cd "$d"
# Without a fixture the commands below would be given the container's
# own root.
[ -n "$d" ] || { echo "FAIL [$tools] no fixture"; exit 1; }
S="slxbps -r $d/root"

t 0 $S list-repo
is <<'X'
No repository is configured.
X
t 0 $S add-repo old $d/repo
is <<'X'
added: old (DIR/repo)
X
t 0 $S add-repo --priority 10 new $d/repo2
t 1 $S add-repo old /srv/elsewhere
has "repository old exists"
t 1 $S add-repo other $d/repo
has "repository old has that URL already"
t 1 $S add-repo ../evil /srv/x
has "invalid repository name"
t 0 $S list-repo -v
is <<'X'
#  NAME  STATUS   URL        FILE
1  new   enabled  DIR/repo2  DIR/root/etc/xbps.d/10-repository-new.conf
2  old   enabled  DIR/repo   DIR/root/etc/xbps.d/50-repository-old.conf
X
# The C xbps-query reads the files the same way, in the same order.
t 0 "/ref/xbps-query -r $d/root -L | sed 's/^ *[0-9]* //'"
is <<'X'
DIR/repo2 (RSA unsigned)
DIR/repo (RSA unsigned)
X
t 0 $S repo-priority new 90
t 0 "/ref/xbps-query -r $d/root -L | sed 's/^ *[0-9]* //'"
is <<'X'
DIR/repo (RSA unsigned)
DIR/repo2 (RSA unsigned)
X
t 0 $S disable-repo new
is <<'X'
disabled: new (DIR/repo2)
X
t 0 $S list-repo
is <<'X'
#  NAME  STATUS    URL
1  old   enabled   DIR/repo
-  new   disabled  DIR/repo2
X
t 0 "/ref/xbps-query -r $d/root -L | sed 's/^ *[0-9]* //'"
is <<'X'
DIR/repo (RSA unsigned)
X
t 1 $S remove-repo nothing
has "no such repository: nothing"
# Several at once, and none when one of them is not there.
t 1 $S enable-repo new nothing
is <<'X'
slxbps: no such repository: nothing
X
t 0 "$S enable-repo new; $S disable-repo old new old; /ref/xbps-query -r $d/root -L | wc -l; $S enable-repo old"
is <<'X'
enabled: new (DIR/repo2)
disabled: old (DIR/repo)
disabled: new (DIR/repo2)
0
enabled: old (DIR/repo)
X
# The lines of one file, named by their places: those named are changed,
# though a line that goes moves the others up.
mkdir -p mroot/etc/xbps.d
printf 'repository=/srv/m1\nrepository=/srv/m2\nrepository=/srv/m3\n' >mroot/etc/xbps.d/multi.conf
t 0 "slxbps -r $d/mroot remove-repo multi multi#2; cat mroot/etc/xbps.d/multi.conf"
is <<'X'
removed: multi (/srv/m1)
removed: multi#2 (/srv/m2)
repository=/srv/m3
X
t 64 $S -n disable-repo old
has "--dry-run is not supported here"

# A repository that a system file declares: disabled through a copy,
# never removed, and the copy goes when it says nothing new.
mkdir -p root/usr/share/xbps.d
printf 'repository=/srv/system\nsyslog=false\n' >root/usr/share/xbps.d/00-repository-main.conf
t 1 $S remove-repo main
has "disable it instead"
t 0 $S disable-repo main
t 0 cat root/etc/xbps.d/00-repository-main.conf
is <<'X'
#slxbps-disabled repository=/srv/system
syslog=false
X
t 0 cat root/usr/share/xbps.d/00-repository-main.conf
is <<'X'
repository=/srv/system
syslog=false
X
t 0 $S enable-repo /srv/system
t 2 ls root/etc/xbps.d/00-repository-main.conf
# It keeps its place, at any number, its own included.
t 1 $S repo-priority main 0
has "keeps its place"
t 1 $S repo-priority main 10
t 0 ls root/etc/xbps.d
is <<'X'
50-repository-old.conf
90-repository-new.conf
X
# A file that is there is not replaced by a new repository.
echo "ignorepkg=foo" >root/etc/xbps.d/50-repository-keep.conf
t 1 $S add-repo keep /srv/keep
has "50-repository-keep.conf exists"
rm root/etc/xbps.d/50-repository-keep.conf
rm -r root/usr

# ---------------------------------------------------------------- packages and their history
t 0 $S history
has "No operation is recorded yet."
t 0 $S -y install B
has "B-1.0_1: installed successfully."
t 0 $S list-installed
is <<'X'
ii A-1.0_1 test package
ii B-1.0_1 test package
X
t 0 $S li --manual
is <<'X'
B-1.0_1
X
t 0 $S enable-repo new
# The first repository that has a package gives it: the newer versions
# are seen once their repository comes first.
t 0 $S list-upgrades
is <<'X'
Every package is up to date.
X
t 0 $S repo-priority new 10
t 0 "$S list-upgrades | sed 's/[0-9.]* [KMG]*B /SIZE /g'"
is <<'X'
PACKAGE  INSTALLED  NEW    ACTION  REPOSITORY
A        1.0_1      1.1_1  update  DIR/repo2
B        1.0_1      1.1_1  update  DIR/repo2

2 packages; SIZE to download; SIZE more on disk afterwards
X
t 0 "$S -n upgrade 2>/dev/null"
is <<'X'
PACKAGE  INSTALLED  NEW  ACTION  REPOSITORY
A  1.0_1  1.1_1  update  DIR/repo2
B  1.0_1  1.1_1  update  DIR/repo2

2 packages; 0 B to download; 18 B more on disk afterwards
Nothing was changed: this was a dry run.
X
t 0 $S history
hasnot "upgrade"
# A dry run of a command that has none is refused, not run.
t 64 $S -n hold A
has "hold: --dry-run is not supported here; nothing was changed"
t 0 $S li -H
is <<'X'
X
t 0 $S hold A
t 0 $S li -H
is <<'X'
A-1.0_1
X
t 0 $S unhold A
t 0 $S -y upgrade
has "A-1.1_1: updated successfully."
t 0 $S list-upgrades
is <<'X'
Every package is up to date.
X
# Behind the record's back, with the C tool.
t 0 "/ref/xbps-install -r $d/root -y E"
t 0 $S history
has "The packages have changed since operation 4, outside slxbps"
t 0 $S -y autoremove B
t 0 $S history
is <<'X'
NO  DATE  OPERATION   CHANGES      COMMAND
1   DATE  install     +2 ~0 -0     -r DIR/root -y install B
2   DATE  hold        +0 ~0 -0 *1  -r DIR/root hold A
3   DATE  unhold      +0 ~0 -0 *1  -r DIR/root unhold A
4   DATE  upgrade     +0 ~2 -0     -r DIR/root -y upgrade
5   DATE  external    +1 ~0 -0     -
6   DATE  autoremove  +0 ~0 -2     -r DIR/root -y autoremove B
X
t 0 $S history -l 2
is <<'X'
NO  DATE  OPERATION   CHANGES   COMMAND
5   DATE  external    +1 ~0 -0  -
6   DATE  autoremove  +0 ~0 -2  -r DIR/root -y autoremove B
X
t 0 $S history 4
is <<'X'
Operation 4: upgrade, DATE
Command:   slxbps -r DIR/root -y upgrade
Packages:  2 afterwards

  upgraded   A 1.0_1 -> 1.1_1
  upgraded   B 1.0_1 -> 1.1_1
X
t 1 $S history 77
has "no operation 77 in the history"
# One package through the record: A came as B's dependency, was held,
# let go, upgraded, and went with B.
t 0 $S history --package A
is <<'X'
NO  DATE  OPERATION   CHANGE                   COMMAND
1   DATE  install     installed 1.0_1          -r DIR/root -y install B
2   DATE  hold        marked 1.0_1: hold       -r DIR/root hold A
3   DATE  unhold      marked 1.0_1: unhold     -r DIR/root unhold A
4   DATE  upgrade     upgraded 1.0_1 -> 1.1_1  -r DIR/root -y upgrade
6   DATE  autoremove  removed 1.1_1            -r DIR/root -y autoremove B
X
# Each with what it changed.
t 0 "$S history --long --type hold,upgrade"
is <<'X'
Operation 2: hold, DATE
Command:   slxbps -r DIR/root hold A
Packages:  2 afterwards

  marked     A-1.0_1

Operation 4: upgrade, DATE
Command:   slxbps -r DIR/root -y upgrade
Packages:  2 afterwards

  upgraded   A 1.0_1 -> 1.1_1
  upgraded   B 1.0_1 -> 1.1_1
X
# Of a kind, and of a time; --last takes of these.
t 0 "$S history --type hold,upgrade; $S history --type hold --type unhold -l 1 | sed 1d; $S history -p A --type upgrade | sed 1d; $S history --after 2099-01-01; $S history --type upgrade --before 2000-01-01; $S history --type instal"
is <<'X'
NO  DATE  OPERATION  CHANGES      COMMAND
2   DATE  hold       +0 ~0 -0 *1  -r DIR/root hold A
4   DATE  upgrade    +0 ~2 -0     -r DIR/root -y upgrade
3  DATE  unhold  +0 ~0 -0 *1  -r DIR/root unhold A
4  DATE  upgrade  upgraded 1.0_1 -> 1.1_1  -r DIR/root -y upgrade
No recorded operation is of that time and type.
No recorded operation is of that time and type.
No operation in the record is "instal"; there are: autoremove, external, hold, install, unhold, upgrade.
X
t 2 $S history -p Q
has "Q is in no recorded operation"
t 0 $S --no-history -y install C
t 0 $S history -l 1
has "autoremove"
# The packages asked for, onto an empty root: the same packages, the
# same reasons, in one recorded operation; a second import has nothing
# to do.
t 0 "$S export >$d/sel.txt && grep -v '^#' $d/sel.txt"
is <<'X'
repository DIR/repo2
repository DIR/repo
package C
package E
X
I="slxbps -r $d/root3 -R $d/repo2 -R $d/repo"
t 0 $I -n import $d/sel.txt
has "  install:  C E"
t 0 $I -y import $d/sel.txt
t 0 "$I list-installed -i | awk '{print \$1, \$3}'"
is <<'X'
PACKAGE REASON
A auto
B auto
C manual
E manual
X
# What came from one repository, and what none of those asked has.
t 0 "$I list-installed --from $d/repo2; echo; $I list-installed --unavailable; slxbps -r $d/root3 -R $d/repo2 list-installed --unavailable"
is <<'X'
A-1.1_1
B-1.1_1

C-1.0_1
E-1.0_1
X
t 1 slxbps -r $d/root3 -R $d/repo2 -R $d/nothere list-installed --unavailable
is <<'X'
slxbps: DIR/nothere has no index here, so what it has is not known: "slxbps index" makes one of the packages in a directory; "slxbps disable-repo" or "remove-repo" does without the repository
X
t 0 $I history -l 1
has "import"
t 0 $I -y import $d/sel.txt
is <<'X'
Every package of DIR/sel.txt is here, with its marks.
X
t 1 "printf 'package C\npackage C;id\n' | $I -y import -"
has "standard input:2: \"C;id\" is not a package name"
# The versions of A there are, and going down to the older one: B
# needs the newer one, which XBPS says; with B down first, A goes, and
# the history takes it back.
t 0 $I versions A
is <<'X'
VERSION  WHERE
1.1_1    installed, DIR/repo2
1.0_1    DIR/repo
X
t 19 $I -y downgrade A
has "A-1.0_1 in transaction breaks installed pkg \`B-1.1_1'"
t 0 $I -y downgrade B
t 0 $I -y downgrade --hold A
t 0 "$I list-installed -i | awk '{print \$1, \$2, \$4}'"
is <<'X'
PACKAGE VERSION FLAGS
A 1.0_1 hold
B 1.0_1 -
C 1.0_1 -
E 1.0_1 -
X
t 0 $I history -l 2
has "downgrade  +0 ~1 -0  -r DIR/root3 -R DIR/repo2 -R DIR/repo -y downgrade --hold A"
t 0 $I -y history --undo
t 0 $I versions A
is <<'X'
VERSION  WHERE
1.1_1    installed, DIR/repo2
1.0_1    DIR/repo
X
t 64 $I downgrade A-1.1_1
has "A-1.1_1 is the version installed"
t 64 $I downgrade A 1.1_1
has "A-1.1_1 is the version installed"

# ---------------------------------------------------------------- going back
# To the state after the first install: A and B at 1.0 again, B asked
# for and A a dependency, E and C gone. The old versions are still in
# a repository.
t 0 $S -n history --takeback 1
is <<'X'
Going back to the state after operation 1 (install, DATE):

  downgraded A 1.1_1 -> 1.0_1
  downgraded B 1.1_1 -> 1.0_1
  removed    C-1.0_1
  removed    E-1.0_1

Every version is available: 0 from the cache, 2 from the repositories.
Nothing was changed.
X
t 0 "echo n | $S history -t 1"
has "Do you want to go back? [y/N] Nothing was changed."
# The question is seen when the output goes to a file, or is no text.
t 0 "$S history -t 1 2>&1 >/dev/null </dev/null"
has "Do you want to go back? [y/N] "
hasnot "Nothing was changed"
# The answer is read and no more: the rest is for who asks next.
t 0 "printf 'n\ny\n' | { $S history -t 1 >/dev/null 2>&1; cat; }"
is <<'X'
y
X
# Ctrl-\ there ends it by the signal, and prints nothing.
t 0 "python3 /ct/fixtures/pty-quit.py quit $S history -t 1"
is <<'X'
then: b'^\\'
signal 3
X
t 0 $S -y history -t 1
t 0 $S list-installed
is <<'X'
ii A-1.0_1 test package
ii B-1.0_1 test package
X
t 0 $S li -m
is <<'X'
B-1.0_1
X
t 0 $S check
t 0 $S history -l 2
is <<'X'
NO  DATE  OPERATION  CHANGES   COMMAND
7   DATE  external   +3 ~0 -0  -
8   DATE  takeback   +0 ~2 -2  -r DIR/root -y history -t 1
X
t 0 $S -y history -t 1
has "nothing to do"
# The marks alone.
t 0 $S hold A
t 0 $S -y history -t 8
t 0 $S li -H
is <<'X'
X
# A version that nothing has any more: nothing is changed.
t 0 $S disable-repo old
t 0 $S -y upgrade
t 1 $S -y history -t 1
has "these versions are neither in the repositories nor in the cache"
has "A-1.0_1"
has "Nothing was changed."
t 0 $S list-installed
is <<'X'
ii A-1.1_1 test package
ii B-1.1_1 test package
X
# A record that was damaged is refused.
t 0 "sed -i 's/B-1.0_1/X-1.0_1/' root/var/db/slxbps/history/00000001.plist"
t 1 $S -y history -t 1
has 'bad pkgver "X-1.0_1"'

# ---------------------------------------------------------------- going back, the order of things
# N is installed after the upgrade and needs the newer A: the old A
# cannot be installed while N is there, so N is removed first.
d=$(sh /ct/fixtures/txn-repo.sh); cd "$d"
[ -n "$d" ] || { echo "FAIL [$tools] no fixture"; exit 1; }
S="slxbps -r $d/root"
mkdir repo3 n && (cd repo3 && /ref/xbps-create -q -A noarch -s "test package" -n N-1.0_1 -D "A>=1.1" ../n &&
    /ref/xbps-rindex -a "$d"/repo3/N-1.0_1.noarch.xbps >/dev/null 2>&1)
t 0 $S add-repo old $d/repo
t 0 $S -y install B
t 0 $S add-repo -p 10 new $d/repo2
t 0 $S add-repo third $d/repo3
t 0 $S -y upgrade
t 0 $S -y install N
t 0 $S -y history -t 1
has "Removed \`N-1.0_1' successfully."
hasnot "breaks installed pkg"
t 0 $S list-installed
is <<'X'
ii A-1.0_1 test package
ii B-1.0_1 test package
X
t 0 $S history -l 1
is <<'X'
NO  DATE  OPERATION  CHANGES   COMMAND
4   DATE  takeback   +0 ~2 -1  -r DIR/root -y history -t 1
X
# Forward again, the other order: N is installed since, and needs the
# newer A, which is installed first.
t 0 $S -y history -t 3
t 0 $S list-installed
is <<'X'
ii A-1.1_1 test package
ii B-1.1_1 test package
ii N-1.0_1 test package
X
# A package locked to its repository, and on hold, is freed for the
# way back, and has the marks of the state gone back to.
t 0 $S repolock A
t 0 $S hold B
t 0 $S -y history -t 1
t 0 $S list-installed
is <<'X'
ii A-1.0_1 test package
ii B-1.0_1 test package
X
t 0 "$S li --repolocked; $S li -H"
is <<'X'
X
t 0 $S check
# Undo: back to before that, with the marks there were.
t 0 $S -y history --undo
t 0 "$S list-installed; $S li --repolocked; $S li -H"
is <<'X'
ii A-1.1_1 test package
ii B-1.1_1 test package
ii N-1.0_1 test package
A-1.1_1
B-1.1_1
X
t 0 $S history --keep 3
has "are kept"
t 0 "$S history | wc -l"
is <<'X'
4
X

# ---------------------------------------------------------------- going back with the cache
# A signed remote repository that moves on: the old versions are only
# in the cache, with the signatures they came with.
d=$(sh /ct/fixtures/txn-remote.sh); cd "$d"; U=$(cat url)
[ -n "$d" ] || { echo "FAIL [$tools] no fixture"; exit 1; }
S="slxbps -r $d/root"
t 0 $S add-repo remote $U
t 0 "yes | $S update-repo"
has "Fingerprint:"
t 0 $S -y install B
t 0 ls root/var/cache/xbps
has "A-1.0_1.noarch.xbps.sig2"
mv repo/A-1.0_1.noarch.xbps* repo/B-1.0_1.noarch.xbps* "$d/"
cp repo2/A-1.1_1.noarch.xbps repo2/B-1.1_1.noarch.xbps repo/
/ref/xbps-rindex -a "$d"/repo/A-1.1_1.noarch.xbps "$d"/repo/B-1.1_1.noarch.xbps >/dev/null 2>&1
/ref/xbps-rindex --sign --signedby "Test <test@example.org>" --privkey key.pem "$d/repo" >/dev/null 2>&1
/ref/xbps-rindex --sign-pkg --privkey key.pem "$d"/repo/*-1.1_1.noarch.xbps >/dev/null 2>&1
# The cache, held against the signatures: both old versions verified.
# One changed by a byte fails; without its signature it is a file
# that nothing vouches for, the index having moved on.
t 0 "$S check --cache | sed 's/ in .*xbps: /: /'"
is <<'X'
2 package files: 2 verified by signature, 0 as an index names them, 0 that nothing vouches for, 0 failed
X
cp root/var/cache/xbps/A-1.0_1.noarch.xbps keep.xbps
printf x >> root/var/cache/xbps/A-1.0_1.noarch.xbps
t 1 "$S check --cache > cc.out; rv=\$?; sed -e 's/ in .*xbps: /: /' -e 's/^A file that failed.*/EXPLAINED/' cc.out; (exit \$rv)"
is <<'X'
FILE  STATE  VOUCHED FOR BY
A-1.0_1.noarch.xbps  failed  -

2 package files: 1 verified by signature, 0 as an index names them, 0 that nothing vouches for, 1 failed
EXPLAINED
X
mv root/var/cache/xbps/A-1.0_1.noarch.xbps.sig2 keep.sig2
t 0 "$S --json check --cache | grep -c -e '\"state\": \"unknown\"' -e '\"state\": \"verified\"'"
is <<'X'
2
X
mv keep.sig2 root/var/cache/xbps/A-1.0_1.noarch.xbps.sig2
mv keep.xbps root/var/cache/xbps/A-1.0_1.noarch.xbps
t 0 "$S -v check --cache | sed 's/ in .*xbps: /: /'"
is <<'X'
FILE  STATE  VOUCHED FOR BY
A-1.0_1.noarch.xbps  verified  URL/repo
B-1.0_1.noarch.xbps  verified  URL/repo

2 package files: 2 verified by signature, 0 as an index names them, 0 that nothing vouches for, 0 failed
X
t 64 $S check --cache A
# The index is asked for with If-Modified-Since, to the second.
touch -d '+5 seconds' repo/x86_64-repodata
t 0 $S -y upgrade
has "B-1.1_1: updated successfully."
t 0 $S -n history -t 1
has "Every version is available: 2 from the cache, 0 from the repositories."
# The key that was accepted, and the repository it signs. Without it
# the signatures in the cache stand for nothing; put back, they do.
t 0 "$S list-keys | sed 's/[0-9a-f:]\{47\}/FP/'"
is <<'X'
FINGERPRINT  BITS  STATE  SIGNED BY  REPOSITORIES
FP  2048  ok  Test <test@example.org>  1

FP signs URL/repo
X
fp=$(ls root/var/db/xbps/keys | sed 's/\.plist$//')
cp -r root/var/db/xbps/keys keys.sav
t 0 "$S -y remove-key $fp | sed 's/[0-9a-f:]\{47\}/FP/'"
is <<'X'
URL/repo is signed with it: its packages will be refused until the key is accepted again.
Removed the key FP.
X
t 0 $S list-keys
is <<'X'
No key was accepted.
X
t 0 "$S status | grep '/repo: '; $S --json status | grep -c '\"key_accepted\": false'; cp keys.sav/* root/var/db/xbps/keys/; $S status | grep '/repo: '; $S --json status | grep -c '\"key_accepted\": true'; rm root/var/db/xbps/keys/*"
is <<'X'
  URL/repo: 20 packages, signed with a key that is NOT ACCEPTED: nothing can be installed from it ("slxbps update-repo" asks), index of DATE
1
  URL/repo: 20 packages, signed, index of DATE
1
X
t 0 "$S -n history -t 1 2>&1 | tail -n 4"
is <<'X'
slxbps: these cached packages have no signature by a repository key you trust:
  A-1.0_1
  B-1.0_1
Nothing was changed. --unverified installs them as they are.
X
cp keys.sav/* root/var/db/xbps/keys/
t 0 $S -n history -t 1
has "Every version is available: 2 from the cache, 0 from the repositories."
# A signed package of the cache comes before a file slxbps kept of
# that version; the kept one serves when the signature is not there.
mkdir -p root/var/db/slxbps/files && cp root/var/cache/xbps/A-1.0_1.noarch.xbps root/var/db/slxbps/files/
t 0 $S -n history -t 1
has "Every version is available: 2 from the cache, 0 from the repositories."
mv root/var/cache/xbps/A-1.0_1.noarch.xbps.sig2 keep.sig2
t 0 $S -n history -t 1
has "Every version is available: 1 from the cache, 0 from the repositories, 1 from the package files slxbps kept."
mv keep.sig2 root/var/cache/xbps/A-1.0_1.noarch.xbps.sig2
rm root/var/db/slxbps/files/A-1.0_1.noarch.xbps
# A cached package that was changed so that it cannot be read is there,
# and is not installed, with --unverified neither.
cp root/var/cache/xbps/A-1.0_1.noarch.xbps keep.xbps
echo x >>root/var/cache/xbps/A-1.0_1.noarch.xbps
for opt in "" --unverified; do
t 1 $S -y history -t 1 $opt
is <<'X'
Going back to the state after operation 1 (install, DATE):

  downgraded A 1.1_1 -> 1.0_1
  downgraded B 1.1_1 -> 1.0_1

slxbps: these package files are damaged or were changed, or are not for you to read:
  DIR/root/var/cache/xbps/A-1.0_1.noarch.xbps: it is not a package that can be read
Nothing was changed. --unverified does not install them either.
X
done
mv root/var/cache/xbps/A-1.0_1.noarch.xbps.sig2 keep.sig2
t 0 $S versions A
has "1.0_1    cache (damaged)"
mv keep.sig2 root/var/cache/xbps/A-1.0_1.noarch.xbps.sig2
# One without a signature likewise.
cp keep.xbps root/var/cache/xbps/A-1.0_1.noarch.xbps
mv root/var/cache/xbps/B-1.0_1.noarch.xbps.sig2 keep.sig2
t 1 $S -y history -t 1
has "  B-1.0_1"
mv keep.sig2 root/var/cache/xbps/B-1.0_1.noarch.xbps.sig2
t 0 $S -y history -t 1
has "A-1.0_1: installed successfully."
t 0 $S list-installed
is <<'X'
ii A-1.0_1 test package
ii B-1.0_1 test package
X
t 0 $S li -m
is <<'X'
B-1.0_1
X
t 0 "ls /tmp | grep slxbps-takeback | wc -l"
is <<'X'
0
X
t 0 $S history
is <<'X'
NO  DATE  OPERATION  CHANGES   COMMAND
1   DATE  install    +2 ~0 -0  -r DIR/root -y install B
2   DATE  upgrade    +0 ~2 -0  -r DIR/root -y upgrade
3   DATE  takeback   +0 ~2 -0  -r DIR/root -y history -t 1
X
# Cleaning the cache leaves what the history can go back with: the
# old versions, which the repository does not have any more.
t 0 $S -y upgrade
t 0 $S -n delete-cache
has "Would remove 0 packages"
t 0 $S delete-cache
is <<'X'
Removed 0 packages from the cache (0 B).
Kept 2 that no repository has any more and the history can go back with;
"slxbps history --keep N" shortens the record, --all removes them all the same.
X
t 0 $S -n history -t 1
has "Every version is available: 2 from the cache, 0 from the repositories."
# With --all it is cleaned as XBPS cleans it, and the way back goes
# with it.
cp -a root/var/cache/xbps saved-cache
t 0 $S delete-cache --all
has "A-1.0_1.noarch.xbps from cachedir (obsolete)"
t 1 $S -n history -t 1
has "these versions are neither in the repositories nor in the cache"
cp -a saved-cache/. root/var/cache/xbps/
t 0 $S -y history -t 1
t 0 $S list-installed
is <<'X'
ii A-1.0_1 test package
ii B-1.0_1 test package
X
# --unverified takes a cached package as it is.
t 0 $S -y upgrade
mv root/var/cache/xbps/B-1.0_1.noarch.xbps.sig2 keep.sig2
t 1 $S -y history -t 1
t 0 $S -y history -t 1 --unverified
has "B-1.0_1: installed successfully."
mv keep.sig2 root/var/cache/xbps/B-1.0_1.noarch.xbps.sig2
t 0 $S list-installed
is <<'X'
ii A-1.0_1 test package
ii B-1.0_1 test package
X

# ---------------------------------------------------------------- dependencies, files, marks, alternatives
# A fixture of its own; the section after this one goes on with the
# one before. The repositories are configured, not given with -R:
# xbps-query takes --repository=URL as -R too, and would show the
# package of the repository where the installed one is asked for.
d_keep=$d S_keep=$S
d=$(sh /ct/fixtures/txn-repo.sh); cd "$d"
S="slxbps -r $d/root"
t 0 $S add-repo main $d/repo
t 0 $S -y install C ALT1 ALT2
# The later versions come first in the repositories from here on: what
# is installed and what --available shows are not the same.
t 0 $S add-repo --priority 10 later $d/repo2

t 0 $S depends C
is <<'X'
B>=0
X
t 0 $S deps --full C
is <<'X'
B-1.0_1
A-1.0_1
X
t 0 $S depends B
is <<'X'
A>=1.0
X
t 0 "$S --json depends B | tr -d ' \n'; echo; $S --json rdepends A | tr -d ' \n'; echo; $S --json files A | tr -d ' \n'; echo; $S --json depends E"
is <<'X'
["A>=1.0"]
["B-1.0_1"]
[{"path":"/etc/a.conf"},{"path":"/usr/bin/a"},{"path":"/usr/lib/a/h1"},{"path":"/usr/lib/a/h2"},{"path":"/usr/share/a/data/x"},{"path":"/usr/share/a/old"},{"path":"/usr/bin/alink","target":"/usr/bin/a"}]
[]
X
t 0 $S depends -a B
is <<'X'
A>=1.1
X
t 0 $S deps -a --full B
is <<'X'
A-1.1_1
X
# Not installed: the one of the repositories.
t 0 $S depends D
is <<'X'
vp>=1
X
t 0 $S depends --full D
is <<'X'
V-1.0_1
X
t 0 $S depends E
is <<'X'
X
# ENODEV, with nothing said, is how xbps-query ends a tree with a
# dependency that no package satisfies; slxbps says which.
t 19 $S depends --full M
is <<'X'
slxbps: M-1.0_1 needs missing>=1, which nothing in the repositories satisfies
X
t 2 $S depends nothing
is <<'X'
slxbps: no package nothing, installed or in the repositories
X
t 0 $S rdepends A
is <<'X'
B-1.0_1
X
# Of every repository, not of the first one that has B.
t 0 $S rdeps -a A
is <<'X'
B-1.1_1
B-1.0_1
X
t 0 $S rdepends V
is <<'X'
D-1.0_1
X
t 0 $S rdepends C
is <<'X'
X
t 2 $S rdepends nothing
has "no package nothing, installed or in the repositories"
t 64 $S rdepends --full A
has "rdepends: unknown option --full"

t 0 $S files A
is <<'X'
/etc/a.conf
/usr/bin/a
/usr/lib/a/h1
/usr/lib/a/h2
/usr/share/a/data/x
/usr/share/a/old
/usr/bin/alink -> /usr/bin/a
X
t 0 $S fl --available A
is <<'X'
/etc/a.conf
/etc/a2.conf
/usr/bin/a
/usr/lib/a/h1
/usr/lib/a/h2
/usr/share/a/data
/usr/share/a/new
/usr/bin/alink -> /usr/bin/a
X
t 0 $S files D
is <<'X'
/usr/share/d/file
X
t 2 $S files nothing
has "no package nothing, installed or in the repositories"
# By a virtual package, the files of the one that provides it.
t 0 "$S files vp; $S info -f vp; $S show-file vp /usr/share/v/file"
is <<'X'
/usr/share/v/file
/usr/share/v/file
V-1.0_1
X
# Installed, and no repository to find it in.
t 0 "mkdir vroot && /ref/xbps-install -r $d/vroot -i -R $d/repo -yA V >/dev/null 2>&1 && slxbps -r $d/vroot --ignore-conf-repos files vp; slxbps -r $d/vroot why vp"
is <<'X'
/usr/share/v/file
V-1.0_1 was installed as a dependency, and nothing installed on request needs it any more.
"slxbps remove-orphans" removes such packages.
X
# The same with their sizes: installed, and in a repository.
t 0 "slxbps -r $d/vroot --ignore-conf-repos files -s vp && mkdir vroot2 && slxbps -r $d/vroot2 --ignore-conf-repos -R $d/repo files -s vp"
is <<'X'
SIZE  FILE
8 B  /usr/share/v/file

1 file, 8 B
SIZE  FILE
8 B  /usr/share/v/file

1 file, 8 B
X
# A package of the index whose file is gone from the repository.
mv repo/X-1.0_1.noarch.xbps X.away
for c in "files X" "info -f X"; do
    t 2 $S $c
    has "the files of X cannot be read"
    hasnot "no package X"
done
mv X.away repo/X-1.0_1.noarch.xbps

# The file as the package has it, not the one on the disk.
echo changed >root/etc/a.conf
t 0 $S show-file A /etc/a.conf
is <<'X'
conf 1.0
X
t 0 $S cat -a A /etc/a.conf
is <<'X'
conf 1.1
X
t 0 $S show-file D /usr/share/d/file
is <<'X'
D-1.0_1
X
# xbps-query has nothing to say about a path the package lacks.
t 0 $S show-file A /etc/nothing
is <<'X'
X
t 2 $S show-file nothing /etc/a.conf
has "no package nothing, installed or in the repositories"
t 64 $S show-file A
has "show-file: missing argument: PACKAGE FILE"

t 0 $S li --manual
is <<'X'
ALT1-1.0_1
ALT2-1.0_1
C-1.0_1
X
t 0 $S mark auto C ALT2
is <<'X'
X
t 0 $S li --manual
is <<'X'
ALT1-1.0_1
X
t 0 $S li --orphans
is <<'X'
ALT2-1.0_1
C-1.0_1
B-1.0_1
A-1.0_1
X
t 0 $S mark manual C
t 0 $S mark manual C
t 0 $S li --manual
is <<'X'
ALT1-1.0_1
C-1.0_1
X
t 1 $S mark manual nothing
has "failed to change to manual mode to nothing: No such file or directory"
t 64 $S mark hold C
has 'mark: "hold" is neither auto nor manual'
t 64 $S -n mark auto C
has "mark: --dry-run is not supported here; nothing was changed"
t 0 $S li --manual
has "C-1.0_1"

# What the lock is for: a package stays with the repository it came
# from, where there is nothing newer.
t 0 "$S list-upgrades | sed 's/[0-9.]* [KMG]*B /SIZE /g'"
is <<'X'
PACKAGE  INSTALLED  NEW    ACTION  REPOSITORY
A        1.0_1      1.1_1  update  DIR/repo2
B        1.0_1      1.1_1  update  DIR/repo2

2 packages; SIZE to download; SIZE more on disk afterwards
X
t 0 $S repolock A B
is <<'X'
X
t 0 $S li --repolocked
is <<'X'
A-1.0_1
B-1.0_1
X
t 0 $S list-upgrades
is <<'X'
Every package is up to date.
X
t 0 $S repounlock A
t 0 $S li --repolocked
is <<'X'
B-1.0_1
X
t 0 "$S list-upgrades | sed 's/[0-9.]* [KMG]*B /SIZE /g'"
is <<'X'
PACKAGE  INSTALLED  NEW    ACTION  REPOSITORY
A        1.0_1      1.1_1  update  DIR/repo2

1 package; SIZE to download; SIZE more on disk afterwards
X
t 1 $S repolock nothing
has "failed to change to repolock mode to nothing"
t 64 $S -n repounlock B
has "repounlock: --dry-run is not supported here"
t 0 $S --no-history repounlock B
t 0 $S li --repolocked
is <<'X'
X

t 0 $S alternatives
is <<'X'
alt
 - ALT1 (current)
  - /usr/bin/alt:/usr/bin/alt1
 - ALT2
  - /usr/bin/alt:/usr/bin/alt2
X
t 0 $S alt alt
has " - ALT1 (current)"
# -R is not passed on: xbps-alternatives would list the group with no
# package under it.
t 0 $S -R $d/repo alt
has " - ALT1 (current)"
t 0 $S alternatives nothing
is <<'X'
X
t 0 "$S --json alternatives --package ALT2 | tr -d ' \n'; echo"
is <<'X'
[{"group":"alt","current":"ALT1","packages":[{"package":"ALT2","links":[{"link":"/usr/bin/alt","target":"/usr/bin/alt2"}]}]}]
X
# Of the repositories, installed or not.
t 0 $S alternatives --available alt
has " - ALT1-1.0_1"
has "  - /usr/bin/alt:/usr/bin/alt2"
hasnot "(current)"
t 0 "$S --json alternatives -a | tr -d ' \n'; echo"
is <<'X'
[{"group":"alt","current":"ALT1","packages":[{"package":"ALT1","pkgver":"ALT1-1.0_1","links":[{"link":"/usr/bin/alt","target":"/usr/bin/alt1"}]},{"package":"ALT2","pkgver":"ALT2-1.0_1","links":[{"link":"/usr/bin/alt","target":"/usr/bin/alt2"}]}]}]
X
t 1 $S alternatives --available nothing
has "no alternatives groups found"
t 1 $S --json alternatives --available nothing
has "no alternatives groups found"
has "[]"
t 0 $S alternatives --set ALT2
is <<'X'
Removing 'alt' alternatives group symlink: /usr/bin/alt
ALT2-1.0_1: applying 'alt' alternatives group
Creating 'alt' alternatives group symlink: /usr/bin/alt -> /usr/bin/alt2
X
t 0 readlink root/usr/bin/alt
is <<'X'
alt2
X
t 0 $S alt
is <<'X'
alt
 - ALT2 (current)
  - /usr/bin/alt:/usr/bin/alt2
 - ALT1
  - /usr/bin/alt:/usr/bin/alt1
X
t 1 $S alt --set ALT1 --group nothing
has "failed to update alternatives group: No such file or directory"
t 0 $S alt -s ALT1 -g alt
has "Creating 'alt' alternatives group symlink: /usr/bin/alt -> /usr/bin/alt1"
t 0 readlink root/usr/bin/alt
is <<'X'
alt1
X
t 64 $S -n alt -s ALT2
has "alternatives: --dry-run is not supported here"
t 64 $S alt -g alt
has "--group goes with --set"
t 0 $S alt --package ALT2
is <<'X'
alt
  - /usr/bin/alt:/usr/bin/alt2
X
t 2 $S alt --package NOTHERE
is <<'X'
slxbps: NOTHERE is not installed
X
t 0 "$S deps --graph ALT2 | grep -c ALT2"
is <<'X'
3
X
t 0 "$S deps --graph -a ALT1 | grep -c 'label=\"\\[XBPS\\] ALT1-1.0_1 full dependency graph \\[repo\\]\"'"
is <<'X'
1
X
t 0 $S check --only deps,alternatives
is <<'X'
X
t 0 "$S --no-history configure-pending -f -x ALT2 | sort"
is <<'X'
ALT2: configured successfully.
ALT2: configuring ...
X
t 0 readlink root/usr/bin/alt
is <<'X'
alt1
X
t 0 $S check

# Marks and locks are in the history; what failed, or changed nothing,
# is not, and the unlock that was told to stay out of it is found.
t 0 $S history
is <<'X'
NO  DATE  OPERATION   CHANGES      COMMAND
1   DATE  install     +5 ~0 -0     -r DIR/root -y install C ALT1 ALT2
2   DATE  mark        +0 ~0 -0 *2  -r DIR/root mark auto C ALT2
3   DATE  mark        +0 ~0 -0 *1  -r DIR/root mark manual C
4   DATE  repolock    +0 ~0 -0 *2  -r DIR/root repolock A B
5   DATE  repounlock  +0 ~0 -0 *1  -r DIR/root repounlock A

The packages have changed since operation 5, outside slxbps; the next operation records that.
X
t 0 $S history 4
has "  marked     A-1.0_1"
t 0 $S help alternatives
has "Runs: xbps-alternatives -l [-R] [-g GROUP | PACKAGE] | xbps-alternatives -s"
d=$d_keep S=$S_keep; cd "$d"

# ---------------------------------------------------------------- the rest
t 0 $S info B
has "pkgver: B-1.0_1"
t 0 $S info C
has "pkgver: C-1.0_1"
t 2 $S info nothing
has "no package nothing, installed or in the repositories"
t 0 $S blame B
has "Package:    B-1.0_1"
t 0 "$S --json blame -a B | grep -e pkgver -e source"
is <<'X'
    "pkgver": "B-1.1_1",
    "source": "repository",
X
t 0 $S search-file /usr/bin/a
has "A-1.0_1: /usr/bin/a (regular file)"
t 0 $S search A
has "[-] A-1.1_1"
has "[-] C-1.0_1"
t 0 "$S --json search -i A | tr -d ' \n'; echo; $S --json list-available | grep -c '\"pkgver\"'; $S --json list-available -U | grep -c '\"installed\": true' || true"
is <<'X'
[{"name":"A","version":"1.0_1","pkgver":"A-1.0_1","installed":true,"description":"testpackage"},{"name":"B","version":"1.0_1","pkgver":"B-1.0_1","installed":true,"description":"testpackage"}]
20
0
X
# In the names only: the others had it in "test package".
t 0 "$S search A | wc -l; $S search --name A"
is <<'X'
20
[-] A-1.1_1  test package
[-] ALT1-1.0_1  test package
[-] ALT2-1.0_1  test package
[-] FAIL-1.0_1  test package
[-] PREFAIL-1.0_1 test package
X
# In the descriptions only, and with a regular expression; the tool says
# what a description has.
t 0 "$S search --description A | wc -l; $S search --description -e '^test p.*e$' | wc -l; $S search --description ALT; $S search --description package alt1"
is <<'X'
20
20
X
t 64 $S search --description --name A
t 0 $S list-pending
is <<'X'
No package is pending.
X
t 0 "/ref/xbps-install -r $d/root -yU C"
t 0 $S list-pending
is <<'X'
PACKAGE  STATE
C-1.0_1  unpacked
X
t 0 $S configure-pending
t 0 $S list-pending
has "No package is pending."
t 0 "mkdir dl && $S fetch -o dl E && ls dl"
has "E-1.0_1.noarch.xbps"
# With what it needs, though that is installed here.
t 0 "$S fetch -o dl5 B >/dev/null 2>&1; ls dl5 | grep -v sig2; $S list-installed | grep -c '^ii A-'"
is <<'X'
A-1.1_1.noarch.xbps
B-1.1_1.noarch.xbps
1
X
# Alone, and with the configuration of the system otherwise: the
# repository is one of its files.
t 0 "$S fetch --no-deps -o dl6 B >/dev/null 2>&1; ls dl6 | grep -v sig2; $S -n fetch --no-deps -o dl6 B C | grep -c download; ls -d \${TMPDIR:-/tmp}/slxbps-conf-* 2>/dev/null | wc -l"
is <<'X'
B-1.1_1.noarch.xbps
3
0
X
# One repository alone, by its name; one not configured is said.
t 0 "mkdir dl2 && $S fetch -o dl2 --from remote E && ls dl2"
has "E-1.0_1.noarch.xbps"
t 2 $S fetch -o dl2 --from $d/repo2 E
has "no repository DIR/repo2"
# The dependencies as one graph: of all that is installed, of those named
# and of what needs them; -o writes it to a file.
t 0 "$S graph C"
is <<'X'
digraph packages {
	rankdir=LR;
	node [shape=box, fontname="Sans"];
	"A-1.0_1";
	"B-1.0_1" [style=filled, fillcolor=lightblue];
	"C-1.0_1" [style=filled, fillcolor=lightblue];
	"B-1.0_1" -> "A-1.0_1";
	"C-1.0_1" -> "B-1.0_1";
}
X
t 0 "$S graph -o g.dot --reverse A && grep -c -e '->' g.dot; $S graph | grep -c -e '->'; $S graph E | grep '^.\"E'"
is <<'X'
2
2
	"E-1.0_1";
X
t 2 $S graph nosuch
has "no package nosuch, installed or in the repositories"
# From a directory XBPS downloads nothing: the packages are copied.
mkdir -p fqroot/var/db/xbps
t 0 "F=\"slxbps -r $d/fqroot -R $d/repo --ignore-conf-repos fetch -o dl3 E\"; \$F | grep '^copied: E'; \$F | grep '^already there: E'; cmp dl3/E-1.0_1.noarch.xbps repo/E-1.0_1.noarch.xbps && ls dl3 | grep ^E; slxbps -r $d/fqroot list-installed | wc -l"
is <<'X'
copied: E-1.0_1.noarch.xbps (DIR/repo)
already there: E-1.0_1.noarch.xbps
E-1.0_1.noarch.xbps
E-1.0_1.noarch.xbps.sig2
0
X
# --from several times: a package of each.
mkdir -p r8 e8/usr/share/r8
(cd r8 && /ref/xbps-create -q -A noarch -n R8-1.0_1 -s "of another" ../e8 >/dev/null && /ref/xbps-rindex -a "$d/r8/R8-1.0_1.noarch.xbps" >/dev/null 2>&1)
t 0 "slxbps -r $d/fqroot -R $d/repo -R $d/r8 --ignore-conf-repos fetch -o dl4 --from $d/r8 --from $d/repo E R8 >/dev/null 2>&1; ls dl4 | grep -v sig2 | grep -e ^E -e ^R8"
is <<'X'
E-1.0_1.noarch.xbps
R8-1.0_1.noarch.xbps
X
t 0 $S list-installed
hasnot "E-1.0_1"
t 0 $S delete-cache
t 0 $S why A
is <<'X'
A-1.0_1 was installed as a dependency. It is needed by:
  B-1.0_1 -> A-1.0_1
X
t 0 $S why B
is <<'X'
B-1.0_1 was installed on request. It is also needed by:
  C-1.0_1 -> B-1.0_1
X
t 0 "/ref/xbps-install -r $d/root -yA E >/dev/null 2>&1 && $S why E C"
is <<'X'
E-1.0_1 was installed as a dependency, and nothing installed on request needs it any more.
"slxbps remove-orphans" removes such packages.

C-1.0_1 was installed on request.
X
# The same for the whole list: the nearest one that needs each.
t 0 "$S li -a --needed-by; $S --json li -a --needed-by | tr -d ' \n' | grep -o '\"needed_by\":[^]]*.'"
is <<'X'
PACKAGE  NEEDED BY
A-1.0_1  B-1.0_1
E-1.0_1  -
"needed_by":["B-1.0_1"]
"needed_by":[]
X
t 2 $S why nothing
has "nothing is not installed"
t 64 $S instal B
has 'Did you mean "install"?'
t 64 $S holp
has 'Did you mean one of: help, hold?'
# An answer that cannot be written is a failure.
for q in export history "help install" --version merge-conf; do
    t 1 "$S $q >/dev/full"
    has "slxbps: write error: "
done
t 0 "$S help hold unhold | grep -c ^Runs:"
is <<'X'
2
X
t 0 $S help install
has "Runs: xbps-install PACKAGE..."
t 0 $S -V
has "slxbps "

# ---------------------------------------------------------------- JSON
# One document, read by a JSON parser; the same facts as the tables.
J="python3 -c 'import json,sys; d=json.load(sys.stdin); print(eval(sys.argv[1]))'"
t 0 "$S --json list-installed | $J '[(p[\"pkgver\"], p[\"automatic\"]) for p in d]'"
is <<'X'
[('A-1.0_1', True), ('B-1.0_1', False), ('C-1.0_1', False), ('E-1.0_1', True)]
X
t 0 "$S --json li -o | $J '[p[\"name\"] for p in d]'"
is <<'X'
['E']
X
t 0 "$S --json list-upgrades | $J '[(p[\"name\"], p[\"installed\"], p[\"new\"], p[\"action\"]) for p in d]'"
is <<'X'
[('A', '1.0_1', '1.1_1', 'update'), ('B', '1.0_1', '1.1_1', 'update')]
X
t 0 "$S --json list-repo | $J '[(r[\"name\"], r[\"enabled\"], r[\"order\"], r[\"url\"]) for r in d]'"
is <<'X'
[('remote', True, 1, 'URL/repo')]
X
t 0 "$S --json history 3 | $J '(d[\"type\"], d[\"status\"], d[\"changes\"][\"downgraded\"])'"
is <<'X'
('takeback', 0, [{'name': 'A', 'old': 'A-1.1_1', 'new': 'A-1.0_1'}, {'name': 'B', 'old': 'B-1.1_1', 'new': 'B-1.0_1'}])
X
t 0 "$S --json why A | $J 'd'"
is <<'X'
[{'pkgver': 'A-1.0_1', 'requested': False, 'needed_by': [['B-1.0_1', 'A-1.0_1']]}]
X
t 0 "$S --json list-pending"
is <<'X'
[]
X
# By date: every package has the time the tools gave it.
t 0 "$S list-installed --date | sed 's/20[0-9][0-9]-[0-9][0-9]-[0-9][0-9] [0-9:]* [A-Z0-9+-]*\$/WHEN/' | sort"
is <<'X'
A-1.0_1  WHEN
B-1.0_1  WHEN
C-1.0_1  WHEN
E-1.0_1  WHEN
PACKAGE  INSTALLED
X
# By size, and what changed since an operation.
t 0 $S list-installed --size
is <<'X'
PACKAGE  SIZE
A-1.0_1  34 B
B-1.0_1  8 B
C-1.0_1  8 B
E-1.0_1  0 B

4 packages, 50 B
X
t 0 $S history --since 2
is <<'X'
Since operation 2 (upgrade, DATE):

  installed  C-1.0_1
  installed  E-1.0_1
  downgraded A 1.1_1 -> 1.0_1
  downgraded B 1.1_1 -> 1.0_1
X
t 0 "$S --json history --since 2 | $J '[len(d[k]) for k in (\"installed\", \"upgraded\", \"downgraded\", \"removed\", \"marked\")]'"
is <<'X'
[2, 0, 2, 0, 0]
X
# Options of xbps-query and xbps-reconfigure passed on.
t 0 $S search --regex '^[AB]-1'
is <<'X'
[-] A-1.1_1 test package
[-] B-1.1_1 test package
X
t 0 "$S search -i -p run_depends 'A>' | sed 's/  */ /g'"
is <<'X'
B-1.0_1: A>=1.0
X
t 64 $S search -i -p run_depends -p pkgver A
is <<'X'
slxbps: search: --property takes one property: the values of one are searched and shown at a time
X
t 0 "$S info -p pkgver -p architecture A | wc -l"
is <<'X'
2
X
t 0 $S info -p pkgver,architecture,automatic-install A
is <<'X'
A-1.0_1
noarch
yes
X
t 0 $S info -a -p pkgver A
is <<'X'
A-1.1_1
X
t 0 "$S --json info -p pkgver,state,nothing A | $J 'd[0][\"properties\"]'"
is <<'X'
{'pkgver': 'A-1.0_1', 'state': 'installed'}
X
# status: the same facts once more, in one place.
t 0 "$S status | sed 's/[0-9.]* KB/SIZE/'"
is <<'X'
Packages:  4 installed, 2 of them on request
Orphans:  1, dependencies that nothing needs any more ("slxbps remove-orphans")
Repositories:  1 in use
  URL/repo: 20 packages, signed, index of DATE
Upgrades:  2 packages would change ("slxbps list-upgrades")
Cache:  6 packages, SIZE
History:  9 operations; the last is 9, configure-pending; the packages have changed since, outside slxbps
Undo:  back to operation 9; every version it needs is at hand
X
# "dated" is the time the server gave the index: that of the file
# it serves.
t 0 "$S --json status | $J '(d[\"packages\"], [dict(r, dated=r[\"dated\"] == sys.argv[2]) for r in d[\"repositories\"]], d[\"upgrades\"], d[\"history\"][\"unrecorded_changes\"])' \"\$(TZ=UTC date -r repo/\$(uname -m)-repodata +%Y-%m-%dT%H:%M:%SZ)\""
is <<'X'
({'installed': 4, 'requested': 2, 'hold': 0, 'repolock': 0, 'pending': 0, 'orphans': 1}, [{'url': 'URL/repo', 'indexed': True, 'signed': True, 'key_accepted': True, 'key_state': 'ok', 'remote': True, 'packages': 20, 'dated': True}], 2, True)
X
# update-repo --force: a copy of an index damaged, of the server's
# date, is not fetched again by update-repo, and is by --force; the
# copy that comes is the server's, of its date.
t 0 "ix=\$(ls root/var/db/xbps/*/\$(uname -m)-repodata); cp \$ix ix.sav; : >\$ix; touch -r repo/\$(uname -m)-repodata \$ix; $S update-repo >/dev/null 2>&1; wc -c <\$ix; $S update-repo -f >/dev/null 2>&1; cmp -s \$ix repo/\$(uname -m)-repodata && echo same; [ \$(date -r \$ix +%s) = \$(date -r repo/\$(uname -m)-repodata +%s) ] && echo dated; find root/var/db/xbps -name '*aside*' | wc -l"
is <<'X'
0
same
dated
0
X

# One package configured again; that changes no package, and the
# record gets no more than it had: what the update-repo that mended the
# index found changed before it, and that update.
t 0 $S configure-pending -f A
has "A: configured successfully."
hasnot "B: "
t 0 "$S history | tail -n 2 | sed 's/  */ /g' | cut -d' ' -f1,4-7"
is <<'X'
10 external +1 ~0 -0
11 update-repo 1 new index
X
# info: the record as XBPS keeps it, of the installed package or of
# the one the repository has.
t 0 "$S --json info A | $J '[(p[\"pkgver\"], p[\"source\"], p[\"properties\"][\"state\"], p[\"properties\"][\"automatic-install\"]) for p in d]'"
is <<'X'
[('A-1.0_1', 'installed', 'installed', True)]
X
t 0 "$S --json info --available A D | $J '[(p[\"pkgver\"], p[\"source\"], p[\"properties\"][\"architecture\"], \"state\" in p[\"properties\"]) for p in d]'"
is <<'X'
[('A-1.1_1', 'repository', 'noarch', False), ('D-1.0_1', 'repository', 'noarch', False)]
X
# One that is nowhere is said, and the others are in the document.
t 2 "$S --json info A nothere >json.out 2>json.err; rv=\$?; $J '[p[\"pkgver\"] for p in d]' <json.out; cat json.err; (exit \$rv)"
is <<'X'
['A-1.0_1']
slxbps: no package nothere, installed or in the repositories
X
t 64 $S --json show-file A /usr/bin/a
has "show-file has no --json output"

# Packages left out of an upgrade: on hold for the run, free after it.
# B-1.1 needs A>=1.1, so leaving out A alone cannot be done.
t 19 $S -y upgrade -x A
t 0 $S list-installed --hold
is <<'X'
X
t 0 "$S -y upgrade --exclude A --exclude B && $S list-installed --hold && $S list-installed | grep -c '1.0_1'"
is <<'X'
[*] Updating repository `URL/repo/x86_64-repodata' ...
4
X
# A run that was killed while it held A: the next operation frees it.
t 0 "$S hold A && echo A > $d/root/var/db/slxbps/held-for-upgrade && $S unhold E 2>&1 && $S list-installed --hold && ls $d/root/var/db/slxbps | grep -c held || true"
is <<'X'
slxbps: releasing the packages an interrupted upgrade with an exclude left on hold: A
0
X
# And one that was killed on a way back, with A's hold taken off for
# it: the next operation puts it back.
t 0 "echo A > $d/root/var/db/slxbps/hold-lifted && $S unhold E 2>&1 && $S list-installed --hold | grep -c '^A-'; ls $d/root/var/db/slxbps | grep -c lifted; $S unhold A"
is <<'X'
slxbps: putting back the hold that an interrupted slxbps had taken off for its run: A
1
0
X
t 2 $S -y upgrade -x nothere
has "--exclude nothere: no such installed package"
# What an upgrade without some packages would do, with nothing held:
# the same answer as the upgrade gives, its failure too.
t 19 $S -n upgrade --no-sync -x A
has "MISSING: A>=1.1"
t 0 "$S -n upgrade --no-sync -x A -x B >out1; $S list-upgrades -x A -x B >out2; grep -v dry out1 | cmp - out2 && cat out1; $S list-installed --hold; ls -d root/var/tmp/slxbps-* 2>/dev/null | wc -l"
is <<'X'
PACKAGE  INSTALLED  NEW  ACTION  REPOSITORY
A  1.0_1  1.1_1  hold  URL/repo
B  1.0_1  1.1_1  hold  URL/repo

2 packages; 0 B to download
Nothing was changed: this was a dry run.
0
X
t 0 $S list-installed --automatic
is <<'X'
A-1.0_1
E-1.0_1
X
t 0 "$S list-available --uninstalled | grep -c -e '^\[\*\]' -e '^\[-\] A-1.1_1'"
is <<'X'
1
X

# ---------------------------------------------------------------- package files
# A file is installed through a repository made for it and removed
# after. The repository configured has the first versions only.
d=$(sh /ct/fixtures/txn-repo.sh); cd "$d"
[ -n "$d" ] || { echo "FAIL [$tools] no fixture"; exit 1; }
S="slxbps -r $d/root"
t 0 $S add-repo main $d/repo
t 0 $S -y install B
mkdir files && cp repo2/A-1.1_1.noarch.xbps files/renamed.xbps
# What the file is comes from inside it.
t 0 "(cd files && $S -y install renamed.xbps)"
has "A-1.1_1: updated successfully."
t 0 $S list-installed
is <<'X'
ii A-1.1_1 test package
ii B-1.0_1 test package
X
# An older one is not taken for an update; XBPS would say "already
# installed" and succeed.
t 1 $S -y install $d/repo/A-1.0_1.noarch.xbps
is <<'X'
slxbps: A-1.1_1 is installed, which is newer than DIR/repo/A-1.0_1.noarch.xbps (A-1.0_1); --force installs the older one
X
t 0 $S -n install -f $d/repo/A-1.0_1.noarch.xbps
has "A  1.1_1  1.0_1  reinstall  (package file)"
hasnot "slxbps-repo-"
has "Nothing was changed: this was a dry run."
t 0 $S -y install -f $d/repo/A-1.0_1.noarch.xbps
t 0 $S list-installed
is <<'X'
ii A-1.0_1 test package
ii B-1.0_1 test package
X
# What a file depends on comes from the repositories, or from another
# file given with it.
t 19 $S -y install $d/repo2/B-1.1_1.noarch.xbps
t 0 $S -y install $d/repo2/B-1.1_1.noarch.xbps files/renamed.xbps C
t 0 $S list-installed
is <<'X'
ii A-1.1_1 test package
ii B-1.1_1 test package
ii C-1.0_1 test package
X
t 1 $S -y install files/renamed.xbps /etc/passwd.xbps
has "no such file"
t 1 "cp /etc/passwd files/junk.xbps; $S -y install files/junk.xbps"
has "files/junk.xbps is not a package of XBPS"
# A large package that is damaged at its end has its properties, and
# would be unpacked in part.
mkdir -p files/big && head -c 1000000 /dev/urandom >files/big/a && echo z >files/big/z
t 1 "(cd files && /ref/xbps-create -q -A noarch -n Big-1.0_1 -s big big) && echo x >>files/Big-1.0_1.noarch.xbps; $S -y install files/Big-1.0_1.noarch.xbps; rv=\$?; ls root/a root/z 2>/dev/null; rm -r files/big files/Big-1.0_1.noarch.xbps; (exit \$rv)"
is <<'X'
slxbps: files/Big-1.0_1.noarch.xbps cannot be installed: it is damaged
X
# The record has it as any installation. The way back to versions the
# repository has is open, and so is the one to a version that came
# from a file: slxbps kept what it installed, under the name the
# package has, and the file that was given can be gone.
t 0 $S -y history --undo
t 0 $S list-installed
is <<'X'
ii A-1.0_1 test package
ii B-1.0_1 test package
X
t 0 ls root/var/db/slxbps/files
is <<'X'
A-1.0_1.noarch.xbps
A-1.1_1.noarch.xbps
B-1.1_1.noarch.xbps
X
rm -r files
t 0 $S -n history --takeback 2
has "Every version is available: 0 from the cache, 0 from the repositories, 1 from the package files slxbps kept."
t 0 $S -y history --takeback 2
t 0 $S list-installed
is <<'X'
ii A-1.1_1 test package
ii B-1.0_1 test package
X
t 0 $S -y history --undo
t 0 $S list-installed
is <<'X'
ii A-1.0_1 test package
ii B-1.0_1 test package
X
t 0 /ref/xbps-pkgdb -r $d/root -a
# A cached file of a version the repository has stays when it is the
# repository's file, and goes when it is not: nobody would use it.
t 0 "mkdir -p root/var/cache/xbps && cp repo/B-1.0_1.noarch.xbps root/var/cache/xbps/ && echo cut short > root/var/cache/xbps/A-1.0_1.noarch.xbps"
t 0 "$S delete-cache && ls root/var/cache/xbps"
is <<'X'
Removed 1 packages from the cache (10 B).
B-1.0_1.noarch.xbps
X
# --uninstalled lets go of what the repository has and the system does
# not, and --keep-newest spares by version whatever would go. Over the
# whole cache the first is the tool's -OO.
mkdir -p uninst && cp root/var/cache/xbps/* repo/V-1.0_1.noarch.xbps uninst/
for v in 1.2 1.9 1.10; do cp repo/V-1.0_1.noarch.xbps uninst/Z-${v}_1.noarch.xbps; done
t 0 "$S -n -c $d/uninst delete-cache -U --keep-newest 1 && ls uninst/Z-1.9_1.noarch.xbps"
has "Kept 2 of the newest versions, as --keep-newest says."
has "Z-1.9_1.noarch.xbps would be removed"
hasnot "Z-1.10_1.noarch.xbps would"
has "uninst/Z-1.9_1.noarch.xbps"
t 0 "$S -c $d/uninst delete-cache --keep-newest 1 && ls uninst"
has "Z-1.10_1.noarch.xbps"
hasnot "Z-1.9_1.noarch.xbps"
has "V-1.0_1.noarch.xbps"
t 0 "$S -c $d/uninst delete-cache --uninstalled && ls uninst"
has "B-1.0_1.noarch.xbps"
hasnot "V-1.0_1.noarch.xbps"
hasnot "Z-1.10_1.noarch.xbps"
cp repo/V-1.0_1.noarch.xbps uninst/
t 0 "slxbps -r $d/root -n -c $d/uninst delete-cache --all --uninstalled"
has "Removed V-1.0_1.noarch.xbps from cachedir (obsolete)"
hasnot "Removed B-1.0_1"
# A repository given on the command line is asked with --all too, which
# xbps-remove -O has no option for.
mkdir -p uninst/root
t 0 "slxbps -r $d/uninst/root -R $d/repo -c $d/uninst delete-cache --all && ls uninst"
has "V-1.0_1.noarch.xbps"
has "B-1.0_1.noarch.xbps"
t 0 "slxbps -r $d/uninst/root -c $d/uninst -n delete-cache --all"
has "Removed B-1.0_1.noarch.xbps from cachedir (obsolete)"
# Without the index of one repository nothing goes, and it is named.
cp repo/V-1.0_1.noarch.xbps uninst/; ls uninst/*.xbps >uninst.before
mkdir uninst/gone && cp repo/*.xbps uninst/gone/
t 1 "slxbps -r $d/uninst/root -R $d/none -c $d/uninst delete-cache --all; rv=\$?; ls uninst/*.xbps | cmp - uninst.before && (exit \$rv)"
has "DIR/none has no index here"
has "nothing was removed"
t 1 "slxbps -r $d/uninst/root -R http://127.0.0.1:9/r -c $d/uninst delete-cache --all; rv=\$?; ls uninst/*.xbps | cmp - uninst.before && (exit \$rv)"
has "URL/r has no index here"
t 1 "slxbps -r $d/uninst/root -R $d/uninst/gone -c $d/uninst -n delete-cache -U; rv=\$?; ls uninst/*.xbps | cmp - uninst.before && (exit \$rv)"
has "DIR/uninst/gone has no index here"
t 1 "slxbps -r $d/uninst/root -R $d/repo -R $d/none -c $d/uninst delete-cache; rv=\$?; ls uninst/*.xbps | cmp - uninst.before && (exit \$rv)"
has "DIR/none has no index here"
hasnot "DIR/repo has no"
mkdir -p uninst/root/etc/xbps.d && echo "repository=$d/none" >uninst/root/etc/xbps.d/n.conf
t 1 "slxbps -r $d/uninst/root -c $d/uninst delete-cache --all; rv=\$?; ls uninst/*.xbps | cmp - uninst.before && (exit \$rv)"
has "DIR/none has no index here"
rm -f uninst.before
# In a new root there is nothing to remove, and no index either.
t 0 "slxbps -r $d/uninst/root delete-cache; slxbps -r $d/uninst/root delete-cache --all"
is <<'X'
No packages are in the cache.
No packages are in the cache.
X
t 64 "$S -c $d/uninst delete-cache --keep-newest none"
rm -rf uninst
# A dry run fetches nothing, and says so where it was to.
t 0 "$S -n upgrade 2>&1 >/dev/null"
has "slxbps: a dry run fetches nothing"
# One URL through one repository; the URL means the one in use.
t 0 $S disable-repo main
t 0 $S add-repo second $d/repo
t 0 $S disable-repo $d/repo
is <<'X'
disabled: second (DIR/repo)
X
t 1 $S enable-repo $d/repo
has "several repositories have that URL (main, second): give the name"
t 0 $S enable-repo main
t 1 $S enable-repo second
has "repository main has that URL already"
t 0 "$S status | sed 's/[0-9.]* K*B/SIZE/g'"
is <<'X'
Packages:  2 installed, 1 of them on request
Repositories:  1 in use
  DIR/repo: 20 packages, local and unsigned
Upgrades:  none, by the indexes as they were last fetched
Cache:  1 package, SIZE; 3 package files kept for going back, SIZE
History:  7 operations; the last is 7, takeback
Undo:  back to operation 6; every version it needs is at hand
X
# With the record shortened, the files only older states had go.
t 0 $S history --keep 1
t 0 "$S delete-cache | sed 's/([0-9.]* KB)/(SIZE)/' && ls root/var/db/slxbps/files"
is <<'X'
Removed 0 packages from the cache (0 B).
Removed 2 package files kept for going back (SIZE).
A-1.0_1.noarch.xbps
X
# One at a time: while something holds the lock, an operation waits,
# says so, and then runs.
t 0 "flock root/var/db/slxbps/lock sleep 2 & sleep 0.5; $S -y install C 2>&1 | grep -c -e 'another slxbps is changing the packages; waiting' -e 'C-1.0_1: installed successfully'; wait"
is <<'X'
2
X
# Another user cannot lock it, and have root wait: flock needs only to
# read the file. One readable by all, as it was made, is closed.
t 0 "chmod 755 $d; nb='setpriv --reuid=65534 --regid=65534 --clear-groups'; chmod 644 root/var/db/slxbps/lock; \$nb flock -n root/var/db/slxbps/lock echo locked; $S -y install --force C >/dev/null 2>&1; stat -c %a root/var/db/slxbps/lock; \$nb flock -n root/var/db/slxbps/lock echo locked 2>&1 | grep -c 'Permission denied'"
is <<'X'
locked
600
1
X
# The lock file as a symbolic link, of root's own: the lock is not
# taken through it, and nothing is run without the lock. A query is.
t 1 "mv root/var/db/slxbps/lock root/var/db/slxbps/lock.is && ln -s lock.is root/var/db/slxbps/lock && $S -y remove C"
is <<'X'
slxbps: DIR/root/var/db/slxbps/lock is a symbolic link, and slxbps takes its lock through none: remove it. Without its lock slxbps does not go on
X
t 0 "$S list-installed | grep -c '^ii C-'; rm root/var/db/slxbps/lock && mv root/var/db/slxbps/lock.is root/var/db/slxbps/lock"
is <<'X'
1
X
# Another build of a version that is installed is not installed, and
# so not kept under that version's name.
mkdir other otherpkg && echo other > otherpkg/f
t 0 "(cd other && /ref/xbps-create -q -A noarch -n C-1.0_1 -s other ../otherpkg) && $S -y install other/C-1.0_1.noarch.xbps; ls root/var/db/slxbps/files"
has "already installed"
has "A-1.0_1.noarch.xbps"
hasnot "C-1.0_1.noarch.xbps"
hasnot ".new-"
# A package file is asked about as a package is: what it says of
# itself, its files, a file of it. Where it comes from is the file.
mkdir asked askedpkg askedpkg/etc && echo hello > askedpkg/etc/greeting && ln -s greeting askedpkg/etc/alias
(cd asked && /ref/xbps-create -q -A noarch -n Q-3.0_1 -s "asked about" -D "A>=1.0" ../askedpkg)
t 0 "$S info asked/Q-3.0_1.noarch.xbps | grep -e ^pkgver -e ^short_desc -e ^repository -e ^run_depends -A1 | grep -v -e ^filename -e ^installed_size -e ^--"
is <<'X'
pkgver: Q-3.0_1
repository: DIR/asked/Q-3.0_1.noarch.xbps
run_depends:
	A>=1.0
short_desc: asked about
X
t 0 $S files asked/Q-3.0_1.noarch.xbps
is <<'X'
/etc/greeting
/etc/alias -> /etc/greeting
X
t 0 $S depends asked/Q-3.0_1.noarch.xbps
is <<'X'
A>=1.0
X
t 0 $S show-file asked/Q-3.0_1.noarch.xbps /etc/greeting
is <<'X'
hello
X
t 0 "$S --json info -p pkgver,repository asked/Q-3.0_1.noarch.xbps | tr -d ' \n'; echo; ls -d /tmp/slxbps-repo-* 2>/dev/null | wc -l"
is <<'X'
[{"pkgver":"Q-3.0_1","source":"file","properties":{"pkgver":"Q-3.0_1","repository":"DIR/asked/Q-3.0_1.noarch.xbps"}}]
0
X
t 1 $S info asked/none-1_1.noarch.xbps
t 1 "echo junk > junk.xbps; $S info junk.xbps"
has "junk.xbps is not a package of XBPS"
# A pattern that begins like an option is a pattern.
t 0 $S search -i -- -Rx
is <<'X'
X
# A dry run changes nothing and waits for nobody.
t 0 "flock root/var/db/slxbps/lock sleep 1 & sleep 0.3; $S -n remove C 2>&1 | grep -c waiting; wait"
is <<'X'
0
X
t 0 "ls -d /tmp/slxbps-repo-* 2>/dev/null | wc -l"
is <<'X'
0
X

# ---------------------------------------------------------------- repack
# A package with what packages have: a script, a configuration file,
# two names for one file, a link, a file that only root may read.
d=$(mktemp -d); cd "$d"
S="slxbps -r $d/root"
mkdir -p p/usr/bin p/usr/share/p p/etc r1 r2 root
echo one >p/usr/bin/p; ln p/usr/bin/p p/usr/bin/p2; ln -s ../../bin/p p/usr/share/p/link
echo secret >p/usr/share/p/secret; chmod 600 p/usr/share/p/secret; echo "a=1" >p/etc/p.conf
printf '#!/bin/sh\nexit 0\n' >p/INSTALL; chmod 755 p/INSTALL
(cd r1 && /ref/xbps-create -q -A noarch -n P-1.0_1 -s "to repack" -S "long words" -H http://p -l MIT -m "m <m@p>" \
    -P "virt-1_1" -t "tag" -F /etc/p.conf ../p && /ref/xbps-rindex -a "$d"/r1/*.xbps >/dev/null 2>&1)
echo two >p/usr/bin/p
(cd r2 && /ref/xbps-create -q -A noarch -n P-1.1_1 -s "to repack" -F /etc/p.conf ../p && /ref/xbps-rindex -a "$d"/r2/*.xbps >/dev/null 2>&1)
K=$d/root/var/db/slxbps/files/P-1.0_1.noarch.xbps
t 0 $S add-repo one $d/r1
t 0 $S -y install P
t 0 $S repack P
is <<'X'
P: made DIR/root/var/db/slxbps/files/P-1.0_1.noarch.xbps
X
t 0 $S repack P
is <<'X'
P: DIR/root/var/db/slxbps/files/P-1.0_1.noarch.xbps is there already
X
t 0 "stat -c %a $K"
is <<'X'
600
X
# It is the package that was installed: an index made of it says what
# the repository's says, but for the file's hash and size, and what
# it unpacks to is the same.
mkdir cmp a b && cp $K cmp/ && /ref/xbps-rindex -a "$d"/cmp/*.xbps >/dev/null 2>&1
t 0 "/ref/xbps-query -i --repository=$d/cmp -RS P | grep -v -e ^filename -e ^repository >q1; /ref/xbps-query -i --repository=$d/r1 -RS P | grep -v -e ^filename -e ^repository >q2; cmp q1 q2 && wc -l <q1"
is <<'X'
14
X
t 0 "/ref/xbps-install -r $d/a -y --repository=$d/cmp P >/dev/null && /ref/xbps-install -r $d/b -y --repository=$d/r1 P >/dev/null && diff -r a/usr b/usr && diff -r a/etc b/etc && (cd a && stat -c '%n %a %h %F' usr/bin/p usr/bin/p2 usr/share/p/secret usr/share/p/link)"
is <<'X'
usr/bin/p 644 2 regular file
usr/bin/p2 644 2 regular file
usr/share/p/secret 600 1 regular file
usr/share/p/link 777 1 symbolic link
X
# What was changed is not the package any more.
rm $K; echo "a=2" >root/etc/p.conf
t 1 $S repack P
is <<'X'
slxbps: P: not repacked: /etc/p.conf: the configuration file was changed since the installation
X
t 0 $S check --conf-files
is <<'X'
FILE  PACKAGE  STATE  TO MERGE
/etc/p.conf  P  changed  -
X
echo "a=1" >root/etc/p.conf; echo three >root/usr/bin/p
t 1 $S repack P
is <<'X'
slxbps: P: not repacked: /usr/bin/p: is not the file that was installed
X
t 0 $S check --conf-files
is <<'X'
Every configuration file is as its package has it.
X
t 0 "ls -A $d/root/var/db/slxbps/files | wc -l"
is <<'X'
0
X
echo one >root/usr/bin/p
t 2 $S repack P nothere
has "nothere is not installed; nothing was made"
# An upgrade that keeps what it replaces; then the repository that
# had the old version goes, and going back still can.
t 0 $S add-repo -p 10 two $d/r2
# On hold it stays as it is, and nothing of it is kept: the dry run
# names it with the version it does not get.
t 0 "$S hold P && $S -y upgrade --repack"
hasnot "Kept P-1.0_1.noarch.xbps"
t 0 "$S unhold P && $S list-installed && ls $d/root/var/db/slxbps/files | wc -l"
is <<'X'
ii P-1.0_1 to repack
0
X
t 0 $S -y upgrade --repack
has "Kept P-1.0_1.noarch.xbps"
has "P-1.1_1: updated successfully."
t 0 $S remove-repo one
t 0 $S -n history --undo
has "Every version is available: 0 from the cache, 0 from the repositories, 1 from the package files slxbps kept."
t 0 $S -y history --undo
t 0 "$S list-installed && $S check P && cat root/usr/bin/p root/etc/p.conf && stat -c '%a %h' root/usr/share/p/secret root/usr/bin/p2"
is <<'X'
ii P-1.0_1 to repack
one
a=1
600 1
644 2
X
# A removal that keeps what it removes, undone with no repository.
rm $K
t 0 $S remove-repo two
t 0 $S -y remove --repack P
has "Kept P-1.0_1.noarch.xbps"
has "Removed \`P-1.0_1' successfully."
t 0 $S -y history --undo
t 2 "$S check Pp P"
has "slxbps: Pp is not installed"
t 2 "$S check --reinstall nope"
has "slxbps: nope is not installed"
t 0 "$S list-installed && $S check P"
is <<'X'
ii P-1.0_1 to repack
X
# The version built again and installed over itself is a change, and
# both builds are kept: undone, the first is back; undone again, the
# second.
mkdir r3 && echo four >p/usr/bin/p
(cd r3 && /ref/xbps-create -q -A noarch -n P-1.0_1 -s "to repack" -F /etc/p.conf ../p && /ref/xbps-rindex -a "$d"/r3/*.xbps >/dev/null 2>&1)
t 0 $S -y install --force r3/P-1.0_1.noarch.xbps
t 0 "cat root/usr/bin/p; ls root/var/db/slxbps/files | sed 's/build-[0-9a-f]*/build-HEX/'"
is <<'X'
four
P-1.0_1.noarch.build-HEX.xbps
P-1.0_1.noarch.xbps
X
t 0 "$S history | tail -n 1 | sed 's/^[0-9]* *//'"
is <<'X'
DATE  install  +0 ~1 -0  -r DIR/root -y install --force r3/P-1.0_1.noarch.xbps
X
t 0 $S -n history --undo
has "  rebuilt  P-1.0_1"
has "Every version is available: 0 from the cache, 0 from the repositories, 1 from the package files slxbps kept."
t 0 $S -y history --undo
t 0 "cat root/usr/bin/p && $S check P"
is <<'X'
one
X
t 0 $S -y history --undo
t 0 "cat root/usr/bin/p && $S check P && $S status | grep Undo"
is <<'X'
four
Undo:  back to operation 9; every version it needs is at hand
X
# A repository that has the version, in the build that is installed
# now, is not where the other build comes from. The cached file of the
# recorded build is not what that repository has and stays all the
# same; unsigned, it is taken when that is asked for.
t 0 $S add-repo --priority 10 r3 $d/r3
t 0 "mkdir -p root/var/cache/xbps && mv root/var/db/slxbps/files/P-1.0_1.noarch.build-*.xbps root/var/cache/xbps/P-1.0_1.noarch.xbps"
t 0 "$S delete-cache >/dev/null && ls root/var/cache/xbps | grep -c '^P-1.0_1.noarch.xbps$'"
is <<'X'
1
X
t 1 $S -y history --undo
has "these cached packages have no signature by a repository key you trust:"
t 0 $S -n history --undo --unverified
has "Every version is available: 1 from the cache, 0 from the repositories."
t 0 $S -y history --undo --unverified
t 0 "cat root/usr/bin/p && $S check P"
is <<'X'
one
X
# Without a file of the build, it is nowhere: the repository's package
# is the one being left.
t 0 $S -y history --undo --unverified
t 0 "cat root/usr/bin/p && rm -f root/var/cache/xbps/P-1.0_1.noarch.xbps root/var/db/slxbps/files/P-1.0_1.noarch.build-*.xbps"
is <<'X'
four
X
t 1 $S -y history --undo
has "these versions are neither in the repositories nor in the cache"
t 0 "$S status | grep Undo"
has "1 of the 1 version operation"
# A configuration file changed here and changed by the package's next
# version: XBPS leaves the new one beside it, and the list says where.
mkdir -p qc/etc qc1 qc2 && echo v=1 >qc/etc/q.conf
(cd qc1 && /ref/xbps-create -q -A noarch -n Q-1.0_1 -s "conf" -F /etc/q.conf ../qc)
echo v=2 >qc/etc/q.conf
(cd qc2 && /ref/xbps-create -q -A noarch -n Q-1.1_1 -s "conf" -F /etc/q.conf ../qc)
t 0 "$S -y install qc1/Q-1.0_1.noarch.xbps >/dev/null && echo v=mine >root/etc/q.conf && $S -y install qc2/Q-1.1_1.noarch.xbps >/dev/null; cat root/etc/q.conf root/etc/q.conf.new-1.1_1"
is <<'X'
v=mine
v=2
X
# Installing a file puts right, as any operation, what one that was
# killed had left.
t 1 "$S --no-history hold Q && echo Q >root/var/db/slxbps/held-for-upgrade; $S --no-history -y install qc2/Q-1.1_1.noarch.xbps 2>&1 | grep interrupted; ls root/var/db/slxbps | grep held; $S list-installed --hold | grep '^Q-'"
is <<'X'
slxbps: releasing the packages an interrupted upgrade with an exclude left on hold: Q
X
# An entry that cannot be read may be what --undo is to go back to.
t 1 "(l=root/var/db/slxbps/history/\$(ls root/var/db/slxbps/history | tail -1); cp \$l entry.saved; : >\$l; $S -n history --undo; rv=\$?; cp entry.saved \$l; exit \$rv)"
has "cannot be read, so the state before the last change is not known"
t 0 $S check --conf-files Q
is <<'X'
FILE  PACKAGE  STATE  TO MERGE
/etc/q.conf  Q  changed  /etc/q.conf.new-1.1_1
X
t 0 "$S status | grep 'To merge'; $S --json status | grep -o '\"to_merge\": *[0-9]*' | tr -d ' '"
is <<'X'
To merge:  1 configuration file with a new version beside it ("slxbps merge-conf")
"to_merge":1
X
t 0 "mv root/etc/q.conf.new-1.1_1 root/etc/q.conf && $S check --conf-files Q"
is <<'X'
Every configuration file is as its package has it.
X
t 0 "$S status | grep -c 'To merge' || true"
is <<'X'
0
X
# The setting that repacks without being asked each time, the option
# that leaves it out, and a file that says something else.
echo "repak=true" >root/etc/slxbps.conf
t 1 $S -y remove Q
is <<'X'
slxbps: DIR/root/etc/slxbps.conf: line 1: unknown setting "repak"
X
printf '# keep the way back\nrepack=true\n' >root/etc/slxbps.conf
# (The files Q was installed from were kept; without them, what is
# there afterwards is what the removal repacked.)
rm root/var/db/slxbps/files/Q-*
t 0 "$S -y remove Q >/dev/null && ls root/var/db/slxbps/files | grep '^Q-'"
is <<'X'
Q-1.1_1.noarch.xbps
X
t 0 "$S -y history --undo >/dev/null && rm root/var/db/slxbps/files/Q-* && $S -y remove --no-repack Q >/dev/null && $S list-installed | grep -c '^ii Q-'; ls root/var/db/slxbps/files | grep -c '^Q-' || true"
is <<'X'
0
0
X
# history-keep: the record is cut as operations are recorded.
echo "history-keep=2" >root/etc/slxbps.conf
t 0 "$S hold P >/dev/null && $S unhold P >/dev/null && ls root/var/db/slxbps/history | wc -l; $S status | grep -c 'history-keep=2'"
is <<'X'
2
1
X
rm root/etc/slxbps.conf
# check --reinstall: a file gone and a file changed are put right by
# installing the package again as it is recorded, on hold or not, and
# the history has nothing to say of it: nothing is at another version.
t 0 "$S hold P && rm root/usr/bin/p && echo broken >root/usr/bin/p2; ls root/var/db/slxbps/history | wc -l"
is <<'X'
3
X
t 1 $S -n check --reinstall P
is <<'X'
ERROR: P: unexistent file /usr/bin/p.
ERROR: P: hash mismatch for /usr/bin/p2.
ERROR: P: files check FAILED.
Failed to check `P'
To be installed again:
  P-1.0_1
Every version is available: 0 from the cache, 0 from the repositories, 1 from the package files slxbps kept.
Nothing was changed.
X
t 1 "$S check P 2>&1 | grep -c FAILED; test -e root/usr/bin/p"
is <<'X'
1
X
t 0 "$S -y check --reinstall P >/dev/null 2>&1; echo status \$?; cat root/usr/bin/p root/usr/bin/p2; $S li -H; ls root/var/db/slxbps/history | wc -l"
is <<'X'
status 0
four
four
P-1.0_1
3
X
t 0 $S check P
is <<'X'
X
# Nothing broken: the check, and nothing else.
t 0 $S -y check --reinstall P
is <<'X'
X
# Without the kept file: the repository has the very file that is
# installed, and that is the build wanted here.
t 1 "rm root/var/db/slxbps/files/P-1.0_1.noarch.xbps && rm root/usr/bin/p && $S -n check --reinstall P 2>/dev/null"
is <<'X'
To be installed again:
  P-1.0_1
Every version is available: 0 from the cache, 1 from the repositories.
Nothing was changed.
X
t 0 "$S -y check --reinstall P >/dev/null 2>&1 && cat root/usr/bin/p && $S check P"
is <<'X'
four
X
t 0 $S unhold P
# --ignore-conf-repos: only what -R names. The configured repositories
# have upgrades waiting or not; with one repository named and the
# others left out, a new root gets its packages from that one, and
# without -R there is none to ask.
t 0 "slxbps -r $d/newroot -C $d/root/etc/xbps.d -R $d/r3 --ignore-conf-repos -y install P >/dev/null 2>&1; slxbps -r $d/newroot list-installed"
is <<'X'
ii P-1.0_1 to repack
X
t 1 slxbps -r $d/newroot -C $d/root/etc/xbps.d --ignore-conf-repos list-upgrades
is <<'X'
slxbps: no repository is enabled: see "slxbps list-repo"; "slxbps add-repo NAME URL" adds one
X
# A root with no package database: a check says the same at the first run
# as at the next, and makes none.
mkdir -p $d/nodb
t 2 "slxbps -r $d/nodb check nosuch"
is <<'X'
slxbps: nosuch is not installed
X
t 2 "slxbps -r $d/nodb check nosuch; rv=\$?; ls -A $d/nodb; (exit \$rv)"
is <<'X'
slxbps: nosuch is not installed
X
# upgrade --exclude-from: nothing that matches a line of the file is
# on hold afterwards, and a file that is not there stops it.
printf '# none of these\nnothere*\nP\n' >$d/excl
t 0 "slxbps -r $d/uroot0 -R $d/r3 --ignore-conf-repos -y install P >/dev/null 2>&1; slxbps -r $d/uroot0 -R $d/r3 --ignore-conf-repos -y upgrade --exclude-from $d/excl 2>&1 | grep -c hold; slxbps -r $d/uroot0 list-installed --hold"
is <<'X'
0
X
t 1 slxbps -r $d/uroot0 -R $d/r3 --ignore-conf-repos -y upgrade --exclude-from $d/nofile
is <<'X'
slxbps: upgrade: --exclude-from: open DIR/nofile: no such file or directory; nothing was changed
X
# exclude= in the settings: every upgrade leaves out what matches, the
# list shows it, and the one that names a package asks for it.
cp -r $d/r3 $d/x3
X="slxbps -r $d/xroot -R $d/x3 --ignore-conf-repos"
$X -y install P >/dev/null 2>&1
(cd x3 && /ref/xbps-create -q -A noarch -n P-1.1_1 -s "to repack" ../p && /ref/xbps-rindex -a "$d"/x3/P-1.1_1.noarch.xbps >/dev/null 2>&1)
mkdir -p $d/xroot/etc && echo 'exclude=nothere* P*' >$d/xroot/etc/slxbps.conf
t 0 "$X list-upgrades | sed -n 2p; $X -y upgrade >/dev/null 2>&1; $X list-installed; $X list-installed --hold; $X status | grep '^Settings'"
is <<'X'
P  1.0_1  1.1_1  hold  DIR/x3
ii P-1.0_1 to repack
Settings:  upgrades leave out the packages that match nothere* P* (exclude)
X
# As the shell has it: "[!n]" is every name that starts with no "n".
echo 'exclude=[!n]*' >$d/xroot/etc/slxbps.conf
t 0 "$X list-upgrades | sed -n 2p"
is <<'X'
P  1.0_1  1.1_1  hold  DIR/x3
X
t 0 "$X -y upgrade P >/dev/null 2>&1; $X list-installed"
is <<'X'
ii P-1.1_1 to repack
X
# On a terminal, that there was nothing to do; in a pipe nothing.
cat >$d/onpty.py <<'X'
import os, pty, sys
sys.exit(os.waitstatus_to_exitcode(pty.spawn(sys.argv[1:])))
X
t 0 "for c in upgrade remove-orphans configure-pending check; do python3 $d/onpty.py $X \$c </dev/null | tr -d '\r'; $X \$c | wc -l; done"
is <<'X'
Every package is up to date.
0
No package is an orphan: every dependency that is installed is needed.
0
No package is pending.
0
Checked 1 package: no error was found.
0
X
echo 'exclude=[P' >$d/xroot/etc/slxbps.conf
t 1 $X -y upgrade
is <<'X'
slxbps: DIR/xroot/etc/slxbps.conf: line 1: exclude: "[P" is not a pattern
X
# One that another upgrade needs: nothing is upgraded, and what is in the
# way is said.
mkdir -p $d/x4 $d/x4root/etc $d/x4app/usr/share/app && echo app >$d/x4app/usr/share/app/app
(cd x4 && for v in 1.0_1 1.1_1; do
	/ref/xbps-create -q -A noarch -n LIB-$v -s lib ../p && /ref/xbps-create -q -A noarch -n APP-$v -s app -D "LIB>=$v" ../x4app || exit
	/ref/xbps-rindex -a "$d"/x4/*-$v.noarch.xbps >/dev/null 2>&1
	[ $v = 1.1_1 ] || slxbps -r $d/x4root -R $d/x4 --ignore-conf-repos -y install APP LIB >/dev/null 2>&1
done)
echo 'exclude=nothere L*' >$d/x4root/etc/slxbps.conf
X="slxbps -r $d/x4root -R $d/x4 --ignore-conf-repos"
t 19 "$X list-upgrades"
is <<'X'
MISSING: LIB>=1.1_1
ERROR: Transaction aborted due to unresolved dependencies.
slxbps: LIB>=1.1_1 is needed for the upgrade, and LIB is left out of it by exclude=L* in DIR/x4root/etc/slxbps.conf
X
t 0 "$X --json list-upgrades 2>/dev/null | grep -e needed -e '\"by\"'"
is <<'X'
  "needed": "LIB>=1.1_1",
  "by": "exclude=L* in DIR/x4root/etc/slxbps.conf"
X
t 19 "$X -y upgrade --no-sync"
has "LIB is left out of it by exclude=L* in"
t 0 "$X -y upgrade LIB >/dev/null 2>&1; $X -y upgrade >/dev/null 2>&1; $X list-installed | cut -d' ' -f2"
is <<'X'
APP-1.1_1
LIB-1.1_1
X
# list-newest: a repository is seen, then has a package more, which
# an update-repo writes down and the list shows.
cp -r $d/r3 $d/n3
N="slxbps -r $d/nroot -R $d/n3 --ignore-conf-repos"
t 0 "$N list-newest | cut -c1-47"
is <<'X'
Nothing new was noticed in the repositories yet
X
(cd n3 && /ref/xbps-create -q -A noarch -n Q-2.0_1 -s "new here" ../p && /ref/xbps-create -q -A noarch -n P-1.1_1 -s "to repack" ../p && /ref/xbps-rindex -a "$d"/n3/Q-2.0_1.noarch.xbps "$d"/n3/P-1.1_1.noarch.xbps >/dev/null 2>&1)
t 0 "$N update-repo >/dev/null 2>&1; wc -l <$d/nroot/var/db/slxbps/repo-news; $N list-newest | sed 's/20[0-9-]* [0-9:]*/WHEN/'; $N --json list-newest | grep -c '\"was\": \"\"'"
is <<'X'
2
PACKAGE  VERSION  WAS  NOTICED  REPOSITORY
P  1.1_1  1.0_1  WHEN  DIR/n3
Q  2.0_1  -  WHEN  DIR/n3

2 packages: 1 new, 1 with a new version
1
X
t 0 "$N list-newest --since \"$(date +%Y-%m-%d)\" | tail -1; $N list-newest --since 2099-01-01 | cut -c1-40"
is <<'X'
2 packages: 1 new, 1 with a new version
Nothing new was noticed since 2099-01-01
X
# Of one repository: the last time it had something, though another
# has something newer.
cp -r $d/r3 $d/n4
N="slxbps -r $d/nroot"
$N add-repo three $d/n3 >/dev/null; $N add-repo four $d/n4 >/dev/null; $N list-newest >/dev/null
(cd n4 && /ref/xbps-create -q -A noarch -n R-1.0_1 -s "later" ../p && /ref/xbps-rindex -a "$d"/n4/R-1.0_1.noarch.xbps >/dev/null 2>&1)
t 0 "$N ln | awk 'NR == 2 {print \$1}'; $N ln three | awk 'NR == 2, NR == 3 {print \$1}'; $N --json ln four | grep '\"name\"'; $N ln three $d/n4 | awk 'NR > 1 {print \$1}'"
is <<'X'
R
P
Q
    "name": "R",
R

1
X
t 2 $N list-newest nosuch
is <<'X'
slxbps: no repository nosuch: "slxbps list-repo" lists them
X
# config: what the tools work with, as this command reads it.
mkdir -p $d/croot/etc/xbps.d && printf 'repository=%s\nignorepkg=nothere\nkeepconf=true\n' "$d/r3" >$d/croot/etc/xbps.d/a.conf
t 0 "slxbps -r $d/croot config | grep -v '^Architecture'"
is <<'X'
Root directory:  DIR/croot
Configuration:  DIR/croot/etc/xbps.d, after DIR/croot/usr/share/xbps.d
Package database:  DIR/croot/var/db/xbps
Cache:  DIR/croot/var/cache/xbps
syslog:  yes
bestmatching:  no
keepconf:  yes
repository:  DIR/r3
ignorepkg:  nothere
noextract:  none
preserve:  none
X
# --unpack-only: the package is there and not configured, which the
# list of pending ones shows until it has been.
t 0 "slxbps -r $d/uroot -R $d/r3 --ignore-conf-repos -y install --unpack-only P >/dev/null 2>&1; slxbps -r $d/uroot list-pending; slxbps -r $d/uroot -y configure-pending >/dev/null 2>&1; slxbps -r $d/uroot list-pending"
is <<'X'
PACKAGE  STATE
P-1.0_1  unpacked
No package is pending.
X
# --memory-sync: what a remote repository has, asked without its
# index being written under the root directory.
(cd r3 && exec python3 -m http.server 18473 --bind 127.0.0.1 >/dev/null 2>&1) &
srv=$!
for i in 1 2 3 4 5 6 7 8 9 10; do python3 -c "import socket; socket.create_connection(('127.0.0.1', 18473), 1)" 2>/dev/null && break; sleep 0.3; done
t 0 "slxbps -r $d/memroot --ignore-conf-repos --memory-sync -R http://127.0.0.1:18473 search P 2>&1; find memroot -type f 2>/dev/null | wc -l"
is <<'X'
[-] P-1.0_1 to repack
0
X
# With what fetches and writes the indexes it is refused; an upgrade
# with it reads the repository and leaves no index either.
t 64 slxbps -r $d/memroot --ignore-conf-repos --memory-sync -R http://127.0.0.1:18473 update-repo
has "not with what fetches and writes them"
t 0 "slxbps -r $d/memroot --ignore-conf-repos --memory-sync -R http://127.0.0.1:18473 -y upgrade >/dev/null 2>&1; find memroot -name '*repodata*' | wc -l"
is <<'X'
0
X
kill $srv 2>/dev/null

# --bandwidth-limit: two signed repositories, one over https, at two
# host names. 300000 bytes that do not compress take 1.4 s at 200 KB a
# second, and what comes is what the repository has.
mkdir -p bw/s bw/h bwdest
head -c 300000 /dev/urandom >bwdest/payload
(cd bw/s && /ref/xbps-create -q -A noarch -n S-1.0_1 -s "over https" ../../bwdest)
(cd bw/h && /ref/xbps-create -q -A noarch -n H-1.0_1 -s "over http" ../../bwdest)
for r in s h; do slxbps index --sign-key /ct/fixtures/keys/rsa.pem --signed-by "Me <me@example.org>" bw/$r >/dev/null 2>&1; done
openssl req -x509 -newkey rsa:2048 -nodes -days 30 -subj /CN=localhost -addext subjectAltName=DNS:localhost \
	-keyout bw/key.pem -out bw/crt.pem 2>/dev/null
(cd bw/h && exec python3 -m http.server 18474 --bind 127.0.0.1 >/dev/null 2>&1) &
srv=$!
(cd bw/s && exec python3 -c "
import http.server, ssl
s = http.server.ThreadingHTTPServer(('127.0.0.1', 18475), http.server.SimpleHTTPRequestHandler)
c = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER); c.load_cert_chain('../crt.pem', '../key.pem')
s.socket = c.wrap_socket(s.socket, server_side=True); s.serve_forever()" >/dev/null 2>&1) &
srv2=$!
for p in 18474 18475; do for i in 1 2 3 4 5 6 7 8 9 10; do python3 -c "import socket; socket.create_connection(('127.0.0.1', $p), 1)" 2>/dev/null && break; sleep 0.3; done; done
export SSL_CA_CERT_FILE=$d/bw/crt.pem
B="slxbps -r $d/bwroot --ignore-conf-repos -R https://localhost:18475 -R http://127.0.0.1:18474"
t 0 "yes | $B -L 2000 update-repo >/dev/null 2>&1; $B list-available"
is <<'X'
[-] S-1.0_1 over https
[-] H-1.0_1 over http
X
took() { b=$(date +%s%N); "$@"; r=$?; ms=$((($(date +%s%N) - b) / 1000000)); [ $ms -ge $least ] && echo "slow enough" || echo "took only $ms ms"; return $r; }
least=2800
t 0 "took $B fetch -L 200 -o $d/bwgot2 S H | tail -n 1; cat bw/s/S*.xbps bw/h/H*.xbps | sha256sum >bw/want; cat bwgot2/S*.xbps bwgot2/H*.xbps | sha256sum | cmp - bw/want && echo same"
is <<'X'
slow enough
same
X
# slxbps is killed in the middle of the download: the tool goes on, and
# with the limit; what limits it ends with the tool.
relays() { cat /proc/[0-9]*/cmdline 2>/dev/null | tr '\0' '\n' | grep -c '^slxbps-relay$'; }
killed() {
	$B -L 100 -c $d/bw/cache -y install S >bw/killed 2>&1 & p=$!
	for i in 1 2 3 4 5 6 7 8 9 10; do [ "$(relays)" = 1 ] && break; sleep 0.2; done
	sleep 0.5; relays
	kill -KILL $p; wait $p 2>/dev/null
	for i in $(seq 100); do [ "$(relays)" = 0 ] && break; sleep 0.1; done
	/ref/xbps-query -r bwroot -l; relays || true
}
least=2500
t 0 "took killed"
is <<'X'
1
ii S-1.0_1 over https
0
slow enough
X
# A key that was not accepted is why a signature does not verify.
t 1 "echo n | $B -L 0 -r $d/bwroot3 update-repo >/dev/null 2>&1; $B -L 0 -y -r $d/bwroot3 install S >bw/nokey 2>&1; rv=\$?; grep -e 'RSA signature is not valid' -e 'was not accepted' bw/nokey; grep -c delete-cache bw/nokey; (exit \$rv)"
is <<'X'
ERROR: S-1.0_1: the RSA signature is not valid!
slxbps: the key of https://localhost:18475 was not accepted on this system, so that no package of it can be verified, and XBPS
0
X
# The setting does it too, and a server that is not there is the same
# error as without the limit. The tool stops reading the package when
# it has the list of its files, so not all of it is waited for.
mkdir -p bwroot/etc && echo bandwidth-limit=200 >bwroot/etc/slxbps.conf
least=500
t 0 "took $B files -a S | tail -n 2"
is <<'X'
/payload
slow enough
X
kill $srv $srv2 2>/dev/null; wait $srv $srv2 2>/dev/null
t 0 "$B -L 0 update-repo >bw/without 2>&1; echo \$? >>bw/without; $B update-repo >bw/with 2>&1; echo \$? >>bw/with; cmp bw/with bw/without && grep -c refused bw/with"
is <<'X'
2
X
# A limit that cannot be read is not passed over.
t 1 "echo bandwidth-limit=x >bwroot/etc/slxbps.conf; $B update-repo"
is <<'X'
slxbps: DIR/bwroot/etc/slxbps.conf: line 1: bandwidth-limit is a number of KB a second from 0 to 10000000, not "x"
nothing was fetched, as the limit for the downloads is not known; --bandwidth-limit KB, or 0, says it for one run
X
rm bwroot/etc/slxbps.conf
# What SOCKS has no word for slxbps says, in the words of the tool
# without a limit; the status is the same.
E="slxbps -r $d/bwroot2 --ignore-conf-repos"
t 0 "FORCE_IPV4=1 FORCE_IPV6=1 $E -R http://127.0.0.1:18474 update-repo >bw/without 2>&1; echo \$? >>bw/without; FORCE_IPV4=1 FORCE_IPV6=1 $E -R http://127.0.0.1:18474 -L 200 update-repo >bw/with 2>&1; echo \$? >>bw/with; cmp bw/with bw/without && grep -c 'Non-recoverable resolver failure' bw/with"
is <<'X'
1
X
said() { "$@" -L 0 update-repo >bw/without 2>&1; a=$?; "$@" -L 200 update-repo >bw/with 2>&1; b=$?; [ $a = $b ] && echo same status; sed -n 's/.*repodata.: //p' bw/without bw/with; grep ^slxbps bw/with; }
t 0 "said $E -R http://nowhere.invalid"
is <<'X'
same status
No address record
No route to host
slxbps: nowhere.invalid: No address record
X
t 0 "said env FORCE_IPV6=1 $E -R http://127.0.0.1:18474; said env FETCH_BIND_ADDRESS=192.0.2.1 $E -R http://127.0.0.1:18474"
is <<'X'
same status
Non-recoverable resolver failure
Network is unreachable
slxbps: 127.0.0.1: Non-recoverable resolver failure
same status
Non-recoverable resolver failure
Network is unreachable
slxbps: 127.0.0.1: Non-recoverable resolver failure
X
t 64 $B -L 200 hold S
has "hold downloads nothing"
unset SSL_CA_CERT_FILE

# index: a directory of packages made a repository, and kept one.
mkdir ix ixp
mk() { (cd ix && /ref/xbps-create -q -A noarch -n "$1" -s "indexed" ${2-} ../ixp); }
ixq() { printf '%s' "slxbps index $* > ix.out 2> ix.err; rv=\$?; grep -v -e '^index: ' -e '^Removed' -e '^Cleaning' -e '^stage: ' -e '^Initialized' -e '^signed ' ix.out ix.err | sed -e 's/^ix.out://' -e 's/^ix.err:/! /' -e 's/index of [a-z0-9_]*/index of ARCH/'; (exit \$rv)"; }
mk I-1.0_1; mk I-1.1_1; mk J-2.0_1
t 0 slxbps -n index ix
is <<'X'
to add:  I-1.1_1.noarch.xbps
to add:  J-2.0_1.noarch.xbps
Nothing was changed: this was a dry run.
X
t 0 "find ix -name '*repodata*' | wc -l"
is <<'X'
0
X
t 0 "$(ixq ix)"
is <<'X'
to add:  I-1.1_1.noarch.xbps
to add:  J-2.0_1.noarch.xbps
DIR/ix: 2 packages in the index of ARCH; 2 packages added
X
t 0 "slxbps -r $d/root --ignore-conf-repos -R $d/ix list-available | sort"
is <<'X'
[-] I-1.1_1 indexed
[-] J-2.0_1 indexed
X
# Up to date: nothing is run. A newer file, one gone, an older one
# left: added, dropped, and removed only when asked and confirmed.
t 0 "$(ixq ix)"
is <<'X'
DIR/ix: 2 packages in the index of ARCH
X
mk J-2.1_1; rm ix/I-1.1_1.noarch.xbps
t 0 "slxbps -n index --remove-obsolete ix"
is <<'X'
to add:  I-1.0_1.noarch.xbps
to add:  J-2.1_1.noarch.xbps
gone:  I-1.1_1
obsolete:  J-2.0_1.noarch.xbps
Nothing was changed: this was a dry run.
X
t 0 "$(ixq ix); slxbps -r $d/root --ignore-conf-repos -R $d/ix list-available | sort"
is <<'X'
to add:  I-1.0_1.noarch.xbps
to add:  J-2.1_1.noarch.xbps
gone:  I-1.1_1
DIR/ix: 2 packages in the index of ARCH; 2 packages added; 1 package dropped
[-] I-1.0_1 indexed
[-] J-2.1_1 indexed
X
t 0 "echo n | slxbps index --remove-obsolete ix >/dev/null 2>&1; ls ix | grep -c xbps$"
is <<'X'
3
X
# A file that is no package, and one not named as what it holds: said,
# with status 1; -r would remove them, so they are named as obsolete.
echo junk > ix/junk-1_1.noarch.xbps; cp ix/J-2.1_1.noarch.xbps ix/K-1_1.noarch.xbps
t 1 "$(ixq ix)"
is <<'X'
DIR/ix: 2 packages in the index of ARCH
! slxbps: index: junk-1_1.noarch.xbps is not a package of this architecture that can be read
! slxbps: index: K-1_1.noarch.xbps holds J-2.1_1 (noarch): xbps-rindex looks for a package under the name of what it holds, so this one cannot stay in an index
X
t 0 "$(ixq -y --remove-obsolete ix); ls ix | grep xbps$"
is <<'X'
obsolete:  J-2.0_1.noarch.xbps
obsolete:  K-1_1.noarch.xbps
obsolete:  junk-1_1.noarch.xbps
DIR/ix: 2 packages in the index of ARCH; 3 files removed
I-1.0_1.noarch.xbps
J-2.1_1.noarch.xbps
X
# A version that reverts a later one is the newer: added, and the
# later one is what is obsolete.
mk J-2.0_2 "-r 2.1_1"
t 0 "$(ixq -y --remove-obsolete ix); ls ix | grep xbps$"
is <<'X'
to add:  J-2.0_2.noarch.xbps
obsolete:  J-2.1_1.noarch.xbps
DIR/ix: 2 packages in the index of ARCH; 1 package added; 1 file removed
I-1.0_1.noarch.xbps
J-2.0_2.noarch.xbps
X
# Signed: the repository, and each package once. A package added
# later without the key is said, with status 1; another key signs
# them all again.
openssl genrsa -out $d/ixkey.pem 2048 2>/dev/null
openssl genrsa -out $d/ixkey2.pem 2048 2>/dev/null
t 64 slxbps index --sign-key $d/ixkey.pem ix
has "--sign-key and --signed-by go together"
t 1 "slxbps index --sign-key $d/ix/junk --signed-by x ix"
has "cannot be read"
t 0 "$(ixq --sign-key $d/ixkey.pem --signed-by "'Me <me@example.org>'" ix); ls ix | grep -c sig2$"
is <<'X'
DIR/ix: 2 packages in the index of ARCH; signed by Me <me@example.org>, 2 package signatures made
2
X
t 0 "$(ixq --sign-key $d/ixkey.pem --signed-by "'Me <me@example.org>'" ix); slxbps -r $d/root --ignore-conf-repos -R $d/ix status | grep -c ', signed'"
is <<'X'
DIR/ix: 2 packages in the index of ARCH; signed by Me <me@example.org>
1
X
mk L-1_1
t 1 "$(ixq ix)"
is <<'X'
to add:  L-1_1.noarch.xbps
DIR/ix: 3 packages in the index of ARCH; 1 package added
! slxbps: index: the repository is signed and 1 package has no signature that stands with its key, and would be refused by a system that fetches from it: --sign-key and --signed-by sign them
X
t 0 "$(ixq --sign-key $d/ixkey2.pem --signed-by "'Other <o@example.org>'" ix)"
is <<'X'
DIR/ix: 3 packages in the index of ARCH; signed by Other <o@example.org>, 3 package signatures made
X
t 0 "$(ixq --sign-key $d/ixkey2.pem --signed-by "'Other <o@example.org>'" ix)"
is <<'X'
DIR/ix: 3 packages in the index of ARCH; signed by Other <o@example.org>
X
# A package rebuilt under the same version is dropped by its hash and
# added again, then signed again; the index has the new file's hash.
rm -f ixp/new; echo rebuilt > ixp/new
(cd ix && rm L-1_1.noarch.xbps* && /ref/xbps-create -q -A noarch -n L-1_1 -s "indexed" ../ixp)
t 0 "$(ixq --sign-key $d/ixkey2.pem --signed-by "'Other <o@example.org>'" ix); slxbps -r $d/root --ignore-conf-repos -R $d/ix info -p filename-sha256 L | grep -c \$(sha256sum ix/L-1_1.noarch.xbps | cut -c1-64)"
is <<'X'
to add:  L-1_1.noarch.xbps
changed:  L-1_1
DIR/ix: 3 packages in the index of ARCH; 1 package added; 1 package dropped; signed by Other <o@example.org>, 1 package signature made
1
X
# --compression: each run that writes the index has it, and one that
# has nothing to write is made to; the packages in it, its key and
# their signatures stay.
fmt() { python3 -c "import glob; b = open(glob.glob('ix/*-repodata')[0], 'rb').read(6); print({b'\\x1f\\x8b': 'gzip', b'BZ': 'bzip2', b'\\x04\\x22': 'lz4', b'\\xfd7': 'xz', b'\\x28\\xb5': 'zstd'}.get(b[:2], 'none'))"; }
t 0 "for f in gzip bzip2 lz4 xz none; do $(ixq --compression \$f ix); fmt; slxbps -r $d/root --ignore-conf-repos -R $d/ix list-available | wc -l; /ref/xbps-query -i -R --repository=$d/ix -p pkgver L; done"
is <<'X'
compress:  the index, with gzip (now zstd)
DIR/ix: 3 packages in the index of ARCH
gzip
3
L-1_1
compress:  the index, with bzip2 (now gzip)
DIR/ix: 3 packages in the index of ARCH
bzip2
3
L-1_1
compress:  the index, with lz4 (now bzip2)
DIR/ix: 3 packages in the index of ARCH
lz4
3
L-1_1
compress:  the index, with xz (now lz4)
DIR/ix: 3 packages in the index of ARCH
xz
3
L-1_1
compress:  the index, with none (now xz)
DIR/ix: 3 packages in the index of ARCH
none
3
L-1_1
X
t 0 "slxbps -n index --compression zstd ix; fmt; $(ixq --compression none ix)"
is <<'X'
compress:  the index, with zstd (now none)
Nothing was changed: this was a dry run.
none
DIR/ix: 3 packages in the index of ARCH
X
t 0 "$(ixq --compression zstd --sign-key $d/ixkey2.pem --signed-by "'Other <o@example.org>'" ix); fmt"
is <<'X'
compress:  the index, with zstd (now none)
DIR/ix: 3 packages in the index of ARCH; signed by Other <o@example.org>
zstd
X
t 64 slxbps index --compression brotli ix
has "xbps-rindex writes none, gzip, bzip2, lz4, xz and zstd"
# A directory named as a package file is no package; -r removes it
# when it is empty, so it is named among the obsolete ones.
mkdir ix/M-1_1.noarch.xbps
t 1 "$(ixq -y --remove-obsolete --sign-key $d/ixkey2.pem --signed-by "'Other <o@example.org>'" ix); ls ix | grep -c -x M-1_1.noarch.xbps"
is <<'X'
obsolete:  M-1_1.noarch.xbps
DIR/ix: 3 packages in the index of ARCH; 1 file removed; signed by Other <o@example.org>
0
X
# One run takes a chain as -a does: a newer file, then one that
# reverts it.
mk N-1.10_1; t 0 "$(ixq --sign-key $d/ixkey2.pem --signed-by "'Other <o@example.org>'" ix)"
mk N-1.20_1; mk N-1.9_1 "-r 1.20_1"
t 0 "$(ixq -y --remove-obsolete --sign-key $d/ixkey2.pem --signed-by "'Other <o@example.org>'" ix); ls ix | grep '^N-'"
is <<'X'
to add:  N-1.9_1.noarch.xbps
obsolete:  N-1.10_1.noarch.xbps
obsolete:  N-1.20_1.noarch.xbps
DIR/ix: 4 packages in the index of ARCH; 1 package added; 2 files removed; signed by Other <o@example.org>, 1 package signature made
N-1.9_1.noarch.xbps
N-1.9_1.noarch.xbps.sig2
X

# remove --purge: a configuration file changed, and the new version
# XBPS left beside it at an upgrade; without --purge both stay.
S="slxbps -r $d/root"
mkdir -p pg pgp/etc pgp/usr/share/pg
echo readme > pgp/usr/share/pg/README
for v in 1.0_1 1.1_1; do
    echo "setting=$v" > pgp/etc/pg.conf
    (cd pg && /ref/xbps-create -q -A noarch -n PG-$v -s "purged" -F /etc/pg.conf ../pgp)
done
/ref/xbps-rindex -a "$d"/pg/PG-1.0_1.noarch.xbps >/dev/null 2>&1
t 0 "$S -y -R $d/pg install PG >/dev/null 2>&1; echo mine > root/etc/pg.conf"
/ref/xbps-rindex -a "$d"/pg/PG-1.1_1.noarch.xbps >/dev/null 2>&1
t 0 "$S -y -R $d/pg upgrade PG >/dev/null 2>&1; ls root/etc | grep pg.conf"
is <<'X'
pg.conf
pg.conf.new-1.1_1
X
t 0 "$S -R $d/pg -n remove --purge PG | grep -v -e '^PACKAGE' -e '^$' -e '^1 package'"
is <<'X'
PG  1.1_1  -  remove  DIR/pg
With --purge, also DIR/root/etc/pg.conf, changed since it was installed
With --purge, also DIR/root/etc/pg.conf.new-1.1_1
Nothing was changed: this was a dry run.
X
t 0 "ls root/etc | grep pg.conf | wc -l"
is <<'X'
2
X
t 0 "cp -a root root-nopurge && slxbps -r $d/root-nopurge -R $d/pg -y remove PG >/dev/null; ls root-nopurge/etc | grep pg.conf; rm -rf root-nopurge"
is <<'X'
pg.conf
pg.conf.new-1.1_1
X
t 0 "echo n | $S -R $d/pg remove --purge PG | tail -1; ls root/etc | grep pg.conf"
is <<'X'
Do you want to continue? [Y/n] Aborting!
pg.conf
pg.conf.new-1.1_1
X
t 0 "echo mine > root/etc/pg.conf.new-mine; echo later > root/etc/pg.conf.new-9.9_1; echo changed >> root/usr/share/pg/README; $S -R $d/pg -n remove --purge PG | grep purge"
is <<'X'
With --purge, also DIR/root/etc/pg.conf, changed since it was installed
With --purge, also DIR/root/usr/share/pg/README, changed since it was installed
With --purge, also DIR/root/etc/pg.conf.new-1.1_1
X
t 0 "$S -R $d/pg -y remove --purge PG | tail -1; ls root/etc | grep pg.conf; test -e root/usr/share/pg/README || echo README gone"
is <<'X'
Removed 1 file left beside configuration files.
pg.conf.new-9.9_1
pg.conf.new-mine
README gone
X

# search with several patterns: what each of them finds.
t 0 "$S -R $d/pg search pg 1.1; $S -R $d/pg search PURGED zzz; echo ---; $S -R $d/pg --json search pg PURGED | grep pkgver"
is <<'X'
[-] PG-1.1_1 purged
---
    "pkgver": "PG-1.1_1",
X

# search-file: several paths, and --regex.
t 0 "$S -y -R $d/pg install PG >/dev/null 2>&1; $S search-file /nowhere /etc/pg.conf; $S sf -e '^/etc/p.\.conf\$' '^/x'; $S sf -e /etc/pg.conf; $S sf '/etc/p?.conf'; $S -y -R $d/pg remove PG >/dev/null 2>&1"
is <<'X'
slxbps: no installed package has /nowhere
PG-1.1_1: /etc/pg.conf (configuration file)
PG-1.1_1: /etc/pg.conf (configuration file)
slxbps: no installed package has ^/x
PG-1.1_1: /etc/pg.conf (configuration file)
PG-1.1_1: /etc/pg.conf (configuration file)
X
# The names only, once each; the status of a path no package has.
t 0 "$S -y -R $d/pg install PG >/dev/null 2>&1; $S sf -q '/etc/*.conf' /etc/pg.conf; $S -y -R $d/pg remove PG >/dev/null 2>&1"
is <<'X'
P
PG
X
t 2 $S sf /etc/pg.conf
is <<'X'
slxbps: no installed package has /etc/pg.conf
X

# Safety: what a base meta package depends on is not removed without
# --ignore-safety, and the plan says why.
mkdir -p meta-empty
(cd pg && /ref/xbps-create -q -A noarch -n base-minimal-1.0_1 -s "base" -D "PG>=0" ../meta-empty)
/ref/xbps-rindex -a "$d"/pg/base-minimal-1.0_1.noarch.xbps >/dev/null 2>&1
t 0 "$S -y -R $d/pg install base-minimal >/dev/null 2>&1; $S list-installed | awk '{print \$2}'"
is <<'X'
P-1.0_1
PG-1.1_1
base-minimal-1.0_1
X
t 1 "$S -y -R $d/pg remove -F PG"
is <<'X'
slxbps: these packages are needed for the system to work, and are not removed:
  PG-1.1_1 (needed by base-minimal)
Nothing was changed. --ignore-safety removes them all the same.
X
t 1 "$S -y -R $d/pg autoremove base-minimal 2>&1 | sed -n 2,3p; $S -n -R $d/pg remove -F PG >/dev/null 2>&1"
is <<'X'
  PG-1.1_1 (needed by base-minimal)
  base-minimal-1.0_1 (a base meta package)
X
t 0 "$S -y -R $d/pg autoremove --ignore-safety base-minimal | tail -1; $S list-installed | awk '{print \$2}'"
is <<'X'
0 downloaded, 0 installed, 0 updated, 0 configured, 2 removed, 0 on hold.
P-1.0_1
X

# list-installed --install-info and info --short.
t 0 "$S li -i | awk '{ print \$1, \$2, \$3, \$4, \$NF }'"
is <<'X'
PACKAGE VERSION REASON FLAGS REPOSITORY
P 1.0_1 manual - DIR/r3
X
t 2 "$S -R $d/pg info -s P PG nothere"
is <<'X'
P-1.0_1 - to repack
PG-1.1_1 - purged
slxbps: no package nothere, installed or in the repositories
X

# Two repositories of three, the third left out; twice is once.
t 0 "$S -R $d/pg -R $d/r3 -R $d/r1 la $d/pg $d/r3 $d/pg | cut -d' ' -f2 | sort"
is <<'X'
P-1.0_1
PG-1.1_1
base-minimal-1.0_1
X
# One repository alone: list-available REPO, search --from.
t 0 "$S -R $d/pg -R $d/r3 la $d/pg | cut -d' ' -f2; $S -R $d/pg -R $d/r3 search --from $d/r3 P | cut -d' ' -f2"
is <<'X'
PG-1.1_1
base-minimal-1.0_1
P-1.0_1
X

# A new package that replaces one the system needs: XBPS would remove
# it, and install refuses as remove does.
mkdir -p ev
(cd ev && /ref/xbps-create -q -A noarch -n EVIL-1.0_1 -s "evil" --replaces "PG>=0" ../meta-empty)
/ref/xbps-rindex -a "$d"/ev/EVIL-1.0_1.noarch.xbps >/dev/null 2>&1
$S -y -R $d/pg install base-minimal >/dev/null 2>&1
t 1 "$S -y -R $d/pg -R $d/ev install EVIL"
is <<'X'
slxbps: these packages are needed for the system to work, and are not removed:
  PG-1.1_1 (needed by base-minimal)
Nothing was changed. --ignore-safety removes them all the same.
X
t 0 "$S -y -R $d/pg -R $d/ev install --ignore-safety EVIL >/dev/null; $S list-installed | awk '{print \$2}'"
is <<'X'
EVIL-1.0_1
P-1.0_1
base-minimal-1.0_1
X
$S -y autoremove --ignore-safety base-minimal EVIL >/dev/null 2>&1

# Going back: what only a newer version of the base meta package needs
# goes with that version; the meta package itself is still refused.
mkdir -p gb1 gb2
(cd gb1 && /ref/xbps-create -q -A noarch -n base-minimal-1.0_1 -s "base" ../meta-empty && /ref/xbps-create -q -A noarch -n LIBX-1.0_1 -s "lib" ../meta-empty && /ref/xbps-create -q -A noarch -n FIRST-1.0_1 -s "first" ../meta-empty)
(cd gb2 && /ref/xbps-create -q -A noarch -n base-minimal-1.1_1 -s "base" -D "LIBX>=0" ../meta-empty)
/ref/xbps-rindex -a "$d"/gb1/*.xbps >/dev/null 2>&1; /ref/xbps-rindex -a "$d"/gb2/*.xbps >/dev/null 2>&1
G="slxbps -r $d/groot --ignore-conf-repos -R $d/gb1"
t 0 "$G -y install FIRST >/dev/null 2>&1; $G -y install base-minimal >/dev/null 2>&1; slxbps -r $d/groot --ignore-conf-repos -R $d/gb2 -R $d/gb1 -y upgrade >/dev/null 2>&1; $G li | awk '{print \$2}'"
is <<'X'
FIRST-1.0_1
LIBX-1.0_1
base-minimal-1.1_1
X
t 0 "$G -y history -t 2 >/dev/null; $G li | awk '{print \$2}'"
is <<'X'
FIRST-1.0_1
base-minimal-1.0_1
X
t 1 "$G -y history -t 1 >gb.out 2>&1; rv=\$?; grep -A1 'not removed' gb.out; (exit \$rv)"
is <<'X'
slxbps: these packages are needed for the system to work, and are not removed:
  base-minimal (a base meta package)
X

# The repositories made of cached files for a takeback are gone after.
t 0 "ls -d root/var/db/slxbps/tmp-repo-* 2>/dev/null | wc -l"
is <<'X'
0
X

# ---------------------------------------------------------------- xbps updated first
# XBPS installs nothing while the xbps package has an update. With a
# base meta package installed, what an install removes is asked of a
# dry run first; that dry run stops for xbps too (that of an upgrade
# does not), and the update of xbps comes straight, then the rest:
# the tool's complaint is said once. An upgrade then: its dry run
# plans the update of xbps, the run stops for it.
cd /tmp && d=$(mktemp -d) && cd "$d"
mkdir sr sp
for v in xbps-1.0_1 app-1.0_1; do (cd sr && /ref/xbps-create -q -A noarch -n $v -s "$v" ../sp); done
(cd sr && /ref/xbps-create -q -A noarch -n base-system-1_1 -s base -D "xbps>=0 app>=0" ../sp && /ref/xbps-rindex -a "$d"/sr/*.xbps >/dev/null 2>&1)
S2="slxbps -r $d/sroot --ignore-conf-repos -R $d/sr"
t 0 "$S2 -y install base-system >/dev/null 2>&1; $S2 li | awk '{print \$2}'"
is <<'X'
app-1.0_1
base-system-1_1
xbps-1.0_1
X
for v in xbps-1.1_1 app-1.1_1 new-1.0_1; do (cd sr && /ref/xbps-create -q -A noarch -n $v -s "$v" ../sp); done
/ref/xbps-rindex -a "$d"/sr/xbps-1.1_1.noarch.xbps "$d"/sr/app-1.1_1.noarch.xbps "$d"/sr/new-1.0_1.noarch.xbps >/dev/null 2>&1
t 0 "$S2 -y install new >up.out 2>&1; grep -c 'must be updated' up.out; grep -c 'is updated first' up.out; $S2 li | awk '{print \$2}'"
is <<'X'
1
1
app-1.0_1
base-system-1_1
new-1.0_1
xbps-1.1_1
X
t 0 "$S2 -y upgrade >up.out 2>&1; grep -c 'must be updated' up.out; grep -c 'is updated first' up.out; grep -c 'will be updated' up.out; $S2 li | awk '{print \$2}'"
is <<'X'
0
0
1
app-1.1_1
base-system-1_1
new-1.0_1
xbps-1.1_1
X

# Going back while xbps has an update: XBPS installs no old version
# then, and removing first would leave the way back half gone. Nothing
# is changed, and what to do is said.
(cd sr && /ref/xbps-create -q -A noarch -n xbps-1.2_1 -s xbps-1.2_1 ../sp) && /ref/xbps-rindex -a "$d"/sr/xbps-1.2_1.noarch.xbps >/dev/null 2>&1
mkdir old && cp sr/xbps-1.0_1.noarch.xbps sr/app-1.0_1.noarch.xbps old/ && /ref/xbps-rindex -a "$d"/old/*.xbps >/dev/null 2>&1
t 16 "$S2 -R $d/old -y history -t 1 >tb.out 2>&1; rv=\$?; grep -c 'slxbps upgrade xbps' tb.out; $S2 li | awk '{print \$2}'; (exit \$rv)"
is <<'X'
1
app-1.1_1
base-system-1_1
new-1.0_1
xbps-1.1_1
X

# ---------------------------------------------------------------- the manager under another name
# slxbps as packages have it: a package of its own name that provides
# xbps and takes its place, with the real xbps in the repositories too.
# XBPS wants its update first as well, and has it under the name xbps
# alone. That is done, and the package manager stays the one it was.
cd /tmp && d=$(mktemp -d) && cd "$d"
mkdir sr sp
for v in xbps-1.0_1 app-1.0_1; do (cd sr && /ref/xbps-create -q -A noarch -n $v -s "$v" ../sp); done
mgr() { (cd "$d/sr" && /ref/xbps-create -q -A noarch -n slxbps-$1 -s "manager" --provides "xbps-1.0_1" --replaces "xbps>=0" ../sp) && /ref/xbps-rindex -a "$d/sr/slxbps-$1.noarch.xbps" >/dev/null 2>&1; }
(cd sr && /ref/xbps-create -q -A noarch -n base-system-1_1 -s base -D "xbps>=0 app>=0" ../sp && /ref/xbps-rindex -a "$d"/sr/*.xbps >/dev/null 2>&1)
mgr 1.0_1
S2="slxbps -r $d/sroot --ignore-conf-repos -R $d/sr"
t 0 "$S2 -y install slxbps base-system >/dev/null 2>&1; $S2 li | awk '{print \$2}'"
is <<'X'
app-1.0_1
base-system-1_1
slxbps-1.0_1
X
# Up to date, "upgrade xbps" is about that manager, and does not put
# the real xbps in its place.
t 0 "$S2 -y upgrade xbps >up.out 2>&1; $S2 li | awk '{print \$2}'"
is <<'X'
app-1.0_1
base-system-1_1
slxbps-1.0_1
X
mgr 1.1_1
(cd sr && /ref/xbps-create -q -A noarch -n app-1.1_1 -s app-1.1_1 ../sp) && /ref/xbps-rindex -a "$d"/sr/app-1.1_1.noarch.xbps >/dev/null 2>&1
t 0 "$S2 -n upgrade slxbps 2>/dev/null | sed -n 2p | awk '{print \$1, \$2, \$3, \$4}'"
is <<'X'
slxbps 1.0_1 1.1_1 update
X
t 0 "$S2 -n upgrade xbps 2>/dev/null | sed -n 2p | awk '{print \$1, \$2, \$3, \$4}'"
is <<'X'
slxbps 1.0_1 1.1_1 update
X
t 16 "$S2 -y upgrade -x slxbps >up.out 2>&1; rv=\$?; grep -c 'slxbps unhold slxbps' up.out; (exit \$rv)"
is <<'X'
1
X
t 0 "$S2 -y upgrade >up.out 2>&1; rv=\$?; grep -c 'The slxbps package is updated first' up.out; grep -c 'must be updated' up.out; $S2 li | awk '{print \$2}'; (exit \$rv)"
is <<'X'
1
0
app-1.1_1
base-system-1_1
slxbps-1.1_1
X
# An install is stopped by it in the same way.
mgr 1.2_1
(cd sr && /ref/xbps-create -q -A noarch -n new-1.0_1 -s new ../sp) && /ref/xbps-rindex -a "$d"/sr/new-1.0_1.noarch.xbps >/dev/null 2>&1
t 0 "$S2 -y install new >up.out 2>&1; rv=\$?; $S2 li | awk '{print \$2}'; (exit \$rv)"
is <<'X'
app-1.1_1
base-system-1_1
new-1.0_1
slxbps-1.2_1
X
# Going back, which that update stops, says how to have it.
mgr 1.3_1
mkdir old && cp sr/app-1.0_1.noarch.xbps sr/slxbps-1.0_1.noarch.xbps old/ && /ref/xbps-rindex -a "$d"/old/*.xbps >/dev/null 2>&1
t 16 "$S2 -R $d/old -y history -t 1 >tb.out 2>&1; rv=\$?; grep -c 'slxbps upgrade slxbps' tb.out; (exit \$rv)"
is <<'X'
1
X
t 0 "$S2 -y upgrade slxbps >up.out 2>&1; rv=\$?; $S2 li | awk '{print \$2}'; (exit \$rv)"
is <<'X'
app-1.1_1
base-system-1_1
new-1.0_1
slxbps-1.3_1
X

# ---------------------------------------------------------------- provides
# What has a command, a library or a virtual package, from the index:
# matched whole, a package once, from the first repository.
d=$(mktemp -d); cd "$d"; mkdir -p p1 p2 empty
(cd p1 && /ref/xbps-create -q -A noarch -n tool-1.0_1 -s "tool" --provides "cmd:tool-1.0_1 cmd:toolx-1.0_1" ../empty && /ref/xbps-create -q -A noarch -n libfoo-1.0_1 -s "lib" --shlib-provides "libfoo.so.1" ../empty && /ref/xbps-create -q -A noarch -n myawk-1.0_1 -s "awk" --provides "awk-0_1" ../empty)
(cd p2 && /ref/xbps-create -q -A noarch -n tool-0.9_1 -s "tool" --provides "cmd:tool-0.9_1" ../empty)
/ref/xbps-rindex -a "$d"/p1/*.xbps >/dev/null 2>&1; /ref/xbps-rindex -a "$d"/p2/*.xbps >/dev/null 2>&1
P="slxbps -r $d/root --ignore-conf-repos -R $d/p1 -R $d/p2"
$P -y install myawk >/dev/null 2>&1
t 2 "$P provides /usr/bin/tool libfoo.so.1 awk tool-x ool TOOL >pv.out 2>&1; rv=\$?; sed 's,$d,DIR,' pv.out; (exit \$rv)"
is <<'X'
slxbps: nothing in the repositories provides tool-x; "slxbps search-file -a" looks for a file of any name
slxbps: nothing in the repositories provides ool; "slxbps search-file -a" looks for a file of any name
slxbps: nothing in the repositories provides TOOL; "slxbps search-file -a" looks for a file of any name
PACKAGE           PROVIDES             REPOSITORY
[-] tool-1.0_1    command tool         DIR/p1
[-] libfoo-1.0_1  library libfoo.so.1  DIR/p1
[*] myawk-1.0_1   virtual awk          DIR/p1
X
t 0 "$P provides -i awk"
is <<'X'
PACKAGE          PROVIDES
[*] myawk-1.0_1  virtual awk
X
# A FIFO in place of an entry of the history is not waited on.
cp -a "$d/root" "$d/froot"; mkdir -p "$d/froot/var/db/slxbps/history"
rm -f "$d/froot/var/db/slxbps/history/00099999.plist"; mkfifo "$d/froot/var/db/slxbps/history/00099999.plist"
t 0 "timeout 20 slxbps -r $d/froot history >/dev/null"
has "00099999.plist: not a regular file"
t 1 "timeout 20 slxbps -r $d/froot -y history --undo"
rm -rf "$d/froot"
# On a terminal search-file shows what is found while the tool still
# looks: the last package is a FIFO, which it waits on.
mkdir -p slow live/usr/share/q; echo q >live/usr/share/q/f
(cd slow && /ref/xbps-create -q -A noarch -n qa-1.0_1 -s "q" ../live && /ref/xbps-create -q -A noarch -n qz-1.0_1 -s "q" ../live)
/ref/xbps-rindex -a "$d"/slow/*.xbps >/dev/null 2>&1
rm slow/qz-1.0_1.noarch.xbps; mkfifo slow/qz-1.0_1.noarch.xbps
cat >live.py <<'X'
import os, pty, select, signal, sys, time
pid, fd = pty.fork()
if pid == 0:
    os.execvp(sys.argv[1], sys.argv[1:])
out, end = b"", time.time() + 10
while b"\n" not in out and time.time() < end:
    if select.select([fd], [], [], 0.2)[0]:
        out += os.read(fd, 4096)
print(out.decode().replace("\r", ""), end="")
os.kill(pid, signal.SIGTERM)
os.waitpid(pid, 0)
X
t 0 "python3 live.py slxbps --no-color -r $d/root --ignore-conf-repos -R $d/slow search-file -a '*/q/f'"
is <<'X'
qa-1.0_1: /usr/share/q/f (regular file)
X
# The question comes when all of what it is about is on the terminal,
# and with "2>&1 | cat" too; an interrupt there ends the tool.
cat >ask.py <<'X'
import os, pty, select, sys, time
answer, tail, cmd = sys.argv[1].encode().decode("unicode_escape").encode(), sys.argv[2], sys.argv[3]
early, statuses = 0, set()
for _ in range(10):
    pid, fd = pty.fork()
    if pid == 0:
        os.execvp("sh", ["sh", "-c", "exec " + cmd + tail])
    out, end, asked = b"", time.time() + 20, False
    while time.time() < end:
        if not select.select([fd], [], [], 0.2)[0]:
            continue
        try:
            got = os.read(fd, 4096)
        except OSError:
            break
        out += got
        if not asked and b"[Y/n]" in out:
            asked = True
            before = out[:out.index(b"[Y/n]")]
            early += b"ask" not in before or b"disk:" not in before
            os.write(fd, answer)
    if not asked:
        print("no question:", out)
    statuses.add(os.waitstatus_to_exitcode(os.waitpid(pid, 0)[1]))
print("too early:", early, "status", sorted(statuses))
X
mkdir -p askr askp && echo a >askp/a
(cd askr && /ref/xbps-create -q -A noarch -n ask-1.0_1 -s "a" ../askp && /ref/xbps-rindex -a *.xbps >/dev/null 2>&1)
Q="slxbps -r $d/askroot --ignore-conf-repos -R $d/askr install ask"
t 1 "python3 ask.py 'n\\n' '' '$Q'; python3 ask.py '\\x03' '' '$Q'; python3 ask.py 'n\\n' ' 2>&1 | cat' '$Q'; ls askroot | grep -c '^a\$'"
is <<'X'
too early: 0 status [0]
too early: 0 status [130]
too early: 0 status [0]
0
X
# With no repository, a name that is not installed is said to be
# nowhere, and a virtual package is the installed one that provides it.
P0="slxbps -r $d/root --ignore-conf-repos"
for q in "files tool" "files --size tool" "info tool" "depends tool" "rdepends tool"; do
    t 2 $P0 $q
    has "slxbps: no package tool, installed or in the repositories"
done
t 2 $P0 info -a tool
has "slxbps: no package tool in the repositories"
t 0 "$P0 info -p pkgver awk; $P0 info -s awk; $P0 depends awk; $P0 rdepends awk"
is <<'X'
myawk-1.0_1
myawk-1.0_1 - awk
X
t 0 "$P0 check awk"
t 0 "$P0 check myawk-1.0_1 'myawk>=1' 'awk>=0'"
is </dev/null
t 2 "$P0 check awk-9.9_9 2>/dev/null"
is </dev/null
t 22 "$P0 search-file -e '('"
has "slxbps: search-file: ( is not a regular expression"
# A name is one package to every command: with a newer myawk in the
# repository, still the provider that is installed; and once a repository
# has a package of the very name, that one.
mkdir p3 p4
(cd p3 && /ref/xbps-create -q -A noarch -n myawk-2.0_1 -s "awk" --provides "awk-0_1" ../empty)
(cd p4 && /ref/xbps-create -q -A noarch -n awk-9_1 -s "the awk" ../empty)
/ref/xbps-rindex -a "$d"/p3/*.xbps >/dev/null 2>&1; /ref/xbps-rindex -a "$d"/p4/*.xbps >/dev/null 2>&1
for w in "p3 myawk-1.0_1" "p4 awk-9_1"; do
    A="slxbps -r $d/root --ignore-conf-repos -R $d/${w% *}"
    t 0 "$A info -p pkgver awk; $A --json info -p pkgver awk | grep -c '\"pkgver\": \"${w#* }\"'; $A depends -t awk; $A rdepends -t awk; $A graph awk | grep _1; $A blame awk | grep Package"
    is <<X
${w#* }
2
${w#* }
${w#* }
	"${w#* }"$([ "$w" = "p3 myawk-1.0_1" ] && echo ' [style=filled, fillcolor=lightblue]');
Package:    ${w#* }
X
done
# With --available the one xbps-query -R finds, which is not that of the
# provider installed; and a version that nothing provides is no package.
mkdir p5
(cd p5 && /ref/xbps-create -q -A noarch -n myawk-2.0_1 -s "awk" --provides "awk-0_1" ../empty &&
    /ref/xbps-create -q -A noarch -n aawk-1.0_1 -s "awk" --provides "awk-0_1" ../empty)
/ref/xbps-rindex -a "$d"/p5/*.xbps >/dev/null 2>&1
A="slxbps -r $d/root --ignore-conf-repos -R $d/p5"
t 0 "$A info -a -p pkgver awk; $A --json info -a awk | grep '\"pkgver\": \"[^\"]*\",\$' | tr -d ' ' | sort -u; $A depends -a -t awk; $A rdepends -a -t awk; $A graph -a awk | grep _1; $A blame -a awk | grep Package"
is <<'X'
aawk-1.0_1
"pkgver":"aawk-1.0_1",
aawk-1.0_1
aawk-1.0_1
	"aawk-1.0_1";
Package:    aawk-1.0_1
X
for q in info files "depends -t" "rdepends -t" graph blame "info -a" "graph -a" "depends -t -a"; do
    t 2 "$A $q awk-9.9_9"
    has "no package awk-9.9_9"
done

# The hook of a shell for a command it does not find: what has it, as
# the indexes say; the shell's own message when nothing does, or the
# name is a path. The status is 127 either way.
cat >hook.sh <<EOF
slxbps() { command slxbps -r $d/root --ignore-conf-repos -R $d/p1 -R $d/p2 "\$@"; }
. /shell/command-not-found.sh
EOF
t 127 "bash -c '. ./hook.sh; tool'"
is <<'X'
tool: command not found; "slxbps install tool" installs it
X
t 127 "bash -c '. ./hook.sh; TOOL; nosuchcmd'"
is <<'X'
TOOL: command not found
nosuchcmd: command not found
X
t 127 "bash -c '. ./hook.sh; ./tool'"
is <<'X'
bash: line 1: ./tool: No such file or directory
X

# needs-restart: a program running whose file was taken away; none
# after it ends. No package has it.
t 0 "slxbps needs-restart"
is <<'X'
No running program uses a file that was replaced.
X
cp /usr/bin/sleep /usr/local/bin/slx-sleepy && /usr/local/bin/slx-sleepy 300 & sp=$!
sleep 0.3; rm -f /usr/local/bin/slx-sleepy
t 0 "slxbps --no-color needs-restart | tr -s ' ' | sed 's/^$sp /PID /'"
is <<'X'
PID COMMAND USER UPDATED FILES
PID slx-sleepy root - slx-sleepy

1 process still runs the old code: restart it, or the service it belongs to.
X
t 0 "slxbps --json needs-restart | grep -c '\"/usr/local/bin/slx-sleepy\"'"
is <<'X'
1
X
kill $sp; wait $sp 2>/dev/null
t 1 "slxbps -r $d/root needs-restart"
is <<'X'
slxbps: needs-restart: it looks at the processes of this system, whose root is /, not DIR/root
X

# depends --tree: installed by the tools, drawn from their package
# database; the same packages as --full.
d=$(mktemp -d); cd "$d"; mkdir -p r empty
(cd r && /ref/xbps-create -q -A noarch -n ta-1_1 -s "a" -D "tb>=0 tc>=0" ../empty && /ref/xbps-create -q -A noarch -n tb-1_1 -s "b" -D "tc>=0" ../empty && /ref/xbps-create -q -A noarch -n tc-1_1 -s "c" ../empty)
/ref/xbps-rindex -a "$d"/r/*.xbps >/dev/null 2>&1
T="slxbps -r $d/root --ignore-conf-repos -R $d/r"
$T -y install ta >/dev/null 2>&1
t 0 "$T depends --tree ta; $T depends -t -a tb"
is <<'X'
ta-1_1
├── tb-1_1
│   └── tc-1_1
└── tc-1_1 (above)
tb-1_1
└── tc-1_1
X
# rdepends --tree, from the package database and from the index: the
# first level is what the tool says.
t 0 "$T rdepends tc; $T rdepends --tree tc; $T rdepends -t -a tc"
is <<'X'
ta-1_1
tb-1_1
tc-1_1
├── ta-1_1
└── tb-1_1
    └── ta-1_1 (above)
tc-1_1
├── ta-1_1
└── tb-1_1
    └── ta-1_1 (above)
X

# merge-conf: a configuration file changed here, then updated by the
# package: XBPS keeps it and writes the new version beside it.
d=$(mktemp -d); cd "$d"; mkdir -p r1 r2 v1/etc v2/etc
printf 'a=1\n' >v1/etc/cf.conf; printf 'a=1\nb=2\n' >v2/etc/cf.conf
(cd r1 && /ref/xbps-create -q -A noarch -n cf-1_1 -s "cf" --config-files /etc/cf.conf ../v1)
(cd r2 && /ref/xbps-create -q -A noarch -n cf-2_1 -s "cf" --config-files /etc/cf.conf ../v2)
/ref/xbps-rindex -a "$d"/r1/*.xbps >/dev/null 2>&1; /ref/xbps-rindex -a "$d"/r2/*.xbps >/dev/null 2>&1
M="slxbps -r $d/root --ignore-conf-repos"
$M -R $d/r1 -y install cf >/dev/null 2>&1; printf 'a=9\n' >$d/root/etc/cf.conf
$M -R $d/r2 -y upgrade >/dev/null 2>&1
t 0 "ls $d/root/etc; $M merge-conf"
is <<'X'
cf.conf
cf.conf.new-2_1
--- /etc/cf.conf
+++ /etc/cf.conf.new-2_1
@@ -1 +1,2 @@
-a=9
+a=1
+b=2

Nothing was changed: "slxbps merge-conf --keep" or "--use-new", with the files named or not, does it; on a terminal each is asked.
X
# The bash completion offers the files waiting, from --json.
cat >"$d/comp.sh" <<'COMP'
. /completions/slxbps.bash
slxbps() { command slxbps -r "$ROOT" --ignore-conf-repos "$@"; }
COMP_WORDS=(slxbps merge-conf ""); COMP_CWORD=2
_slxbps
printf '%s\n' "${COMPREPLY[@]}"
COMP
t 0 "ROOT=$d/root bash $d/comp.sh"
is <<'X'
/etc/cf.conf
X
t 0 "$M merge-conf --use-new; cat $d/root/etc/cf.conf $d/root/etc/cf.conf.old; ls $d/root/etc"
is <<'X'
/etc/cf.conf: the new version is in place; yours is /etc/cf.conf.old.
a=1
b=2
a=9
cf.conf
cf.conf.old
X
# A name mistyped: what it is close to, after the tool's error.
t 2 "$M -R $d/r2 -n install cff 2>&1; $M -n remove fc 2>&1; $M -R $d/r2 info cff-x 2>&1"
is <<'X'
ERROR: Package 'cff' not found in repository pool.
slxbps: cff: did you mean cf?
Package `fc' is not currently installed.
slxbps: fc: did you mean cf?
slxbps: no package cff-x, installed or in the repositories
X

# list-upgrades --long: what the index says of each version that comes.
d=$(mktemp -d); cd "$d"; mkdir -p o n empty
(cd o && /ref/xbps-create -q -A noarch -n lng-1.0_1 -s "long one" ../empty)
(cd n && /ref/xbps-create -q -A noarch -n lng-1.1_1 -s "long one, newer" --homepage https://example.org/lng --changelog https://example.org/lng/NEWS ../empty)
/ref/xbps-rindex -a "$d"/o/*.xbps >/dev/null 2>&1; /ref/xbps-rindex -a "$d"/n/*.xbps >/dev/null 2>&1
slxbps -r $d/root --ignore-conf-repos -R $d/o -y install lng >/dev/null 2>&1
t 0 "slxbps -r $d/root --ignore-conf-repos -R $d/n list-upgrades -l | tail -4"
is <<'X'

lng 1.1_1: long one, newer
  Homepage:  https://example.org/lng
  Changes:   https://example.org/lng/NEWS
X
# list-upgrades --install-info: what the package database says of the
# version installed, beside the one that comes.
t 0 "slxbps -r $d/root --ignore-conf-repos -R $d/n list-upgrades -i | awk 'NR == 1 || NR == 2 { print \$1, \$2, \$3, \$4, \$5, \$6, \$NF }' | sed \"s#$d#DIR#\""
is <<'X'
PACKAGE INSTALLED NEW ACTION REASON FLAGS FROM
lng 1.0_1 1.1_1 update manual - DIR/o
X
t 0 "slxbps --json -r $d/root --ignore-conf-repos -R $d/n list-upgrades -i | $J '[(p[\"name\"], p[\"install_info\"][\"version\"], p[\"install_info\"][\"automatic\"], p[\"install_info\"][\"install_date\"] != \"\") for p in d]'"
is <<'X'
[('lng', '1.0_1', False, True)]
X

# ---------------------------------------------------------------- the two package managers
# slxbps replaces xbps and is the package manager as xbps is: it is
# not removed; but going back to xbps, or forward to slxbps again,
# changes one for the other.
d=$(mktemp -d); cd "$d"; mkdir -p gm empty
(cd gm && /ref/xbps-create -q -A noarch -n xbps-1.0_1 -s "xbps" ../empty && /ref/xbps-create -q -A noarch -n slxbps-1.0_1 -s "slxbps" --replaces "xbps>=0" --provides "xbps-0.60.7_1" ../empty)
/ref/xbps-rindex -a "$d"/gm/*.xbps >/dev/null 2>&1
G="slxbps -r $d/root --ignore-conf-repos -R $d/gm"
t 0 "$G -y install xbps >/dev/null 2>&1; $G -y install slxbps >/dev/null 2>&1; $G li | awk '{print \$2}'"
is <<'X'
slxbps-1.0_1
X
t 1 "$G -y remove slxbps >gm.out 2>&1; rv=\$?; grep -A1 'not removed' gm.out; (exit \$rv)"
is <<'X'
slxbps: these packages are needed for the system to work, and are not removed:
  slxbps-1.0_1 (the package manager)
X
t 0 "$G -y history -t 1 >/dev/null 2>&1; $G li | awk '{print \$2}'; $G -y install slxbps >/dev/null 2>&1; $G li | awk '{print \$2}'"
is <<'X'
xbps-1.0_1
slxbps-1.0_1
X

# ---------------------------------------------------------------- a copy of another repository in the cache
# The same version from another repository, in the cache: XBPS checks
# it against the key of the one in use, says the signature is not
# valid and removes it. slxbps says what it most often is; run again,
# it is downloaded anew.
d=$(sh /ct/fixtures/txn-remote.sh); cd "$d"; U=$(cat url)
S="slxbps -r $d/root"
$S add-repo remote $U >/dev/null 2>&1; yes | $S update-repo >/dev/null 2>&1
mkdir -p root/var/cache/xbps
cp repo/A-1.0_1.noarch.xbps repo/A-1.0_1.noarch.xbps.sig2 root/var/cache/xbps/
printf x >> root/var/cache/xbps/A-1.0_1.noarch.xbps
t 1 "$S -y install A >bs.out 2>&1; rv=\$?; grep -e 'RSA signature is not valid' -e '^slxbps: the signature' -e 'delete-cache' bs.out; ls root/var/cache/xbps | grep -c '^A-'; (exit \$rv)"
is <<'X'
ERROR: A-1.0_1: the RSA signature is not valid!
slxbps: the signature of A-1.0_1 did not verify with the key of its repository, and XBPS removed the file.
the repository in use had a build of its own): "slxbps delete-cache" removes such copies. Run this
0
X
t 0 "$S -y install A >/dev/null 2>&1; $S li | awk '{print \$2}'"
is <<'X'
A-1.0_1
X
# A package the server has not: the download fails, and with --retry
# the run is tried again, once here, after 2 s; it changed nothing.
# With the file back, it goes.
mv repo/B-1.0_1.noarch.xbps repo/B.away
t 0 "$S --retry 1 -y install B >rt.out 2>rt.err; echo rv=\$?; grep -e 'failed to download' -e 'trying again' rt.err | sed '/^ERROR/s/: [^:]*\$//'; $S li | awk '{print \$2}'"
is <<'X'
rv=16
ERROR: [trans] failed to download `B-1.0_1' package from `URL/repo'
slxbps: a download failed; trying again in 2s (1 of 1)
ERROR: [trans] failed to download `B-1.0_1' package from `URL/repo'
A-1.0_1
X
mv repo/B.away repo/B-1.0_1.noarch.xbps
t 0 "$S --retry 1 -y install B >rt.out 2>&1; grep -c 'trying again' rt.out; $S li | awk '{print \$2}'"
is <<'X'
0
A-1.0_1
B-1.0_1
X
# history --revert: the install of B is taken back, and A, which came
# before it, stays; a second time B is gone, and said, and there is
# nothing left to take back.
t 0 "id=\$($S history | awk '\$4 == \"install\" {n = \$1} END {print n}'); $S -y history --revert \$id >rv.out 2>&1; echo rv=\$?; grep -c '^Taking back what operation' rv.out; $S li | awk '{print \$2}'; $S history | awk 'END {print \$4}'; $S -y history --revert \$id 2>&1 | sed 's/operation [0-9]*/operation N/'"
is <<'X'
rv=0
1
A-1.0_1
revert
slxbps: B was removed since operation N: left as it is
Nothing of what operation N did is left to take back.
X
# add-repo --sync: the index of the one added is fetched at once, and
# its key asked about; the repository is ready to install from.
mkdir -p sroot/var/db/xbps
t 0 "yes | slxbps -r $d/sroot add-repo -S remote $U >sy.out 2>&1; grep -c 'added: remote' sy.out; slxbps -r $d/sroot status --json | python3 -c 'import json,sys; print([(r[\"indexed\"], r[\"key_accepted\"]) for r in json.load(sys.stdin)[\"repositories\"]])'"
is <<'X'
1
[(True, True)]
X

# update-repo REPOSITORY: the index of the one named and no other, a
# disabled one too, though it stays disabled.
/ref/xbps-rindex --sign --signedby "Test <test@example.org>" --privkey key.pem "$d/repo2" >/dev/null 2>&1
mkdir -p nroot/var/db/xbps
N="slxbps -r $d/nroot"
$N add-repo remote $U >/dev/null; $N add-repo later ${U}2 >/dev/null; $N disable-repo later >/dev/null
t 0 "yes | $N update-repo later >ur.out 2>&1; grep -c 'is disabled' ur.out; ls nroot/var/db/xbps | grep ^http | sed 's/_[0-9]*_repo/_PORT_repo/'; $N list-repo | awk '{print \$2, \$3}'"
is <<'X'
0
http___127_0_0_1_PORT_repo2
NAME STATUS
remote enabled
later disabled
X
t 0 "yes | $N update-repo remote >/dev/null 2>&1; ls nroot/var/db/xbps | grep -c ^http"
is <<'X'
2
X
t 2 $N update-repo remote nosuch
is <<'X'
slxbps: no repository nosuch: "slxbps list-repo" lists them
X
# Each of those is in the history, and one that finds packages new and
# gone says how many; one that finds nothing changed is not. There is no
# way back from one.
mkdir -p hp/usr/share/hist
t 0 "$N -y install A >/dev/null 2>&1"
(cd repo2 && for p in H1-1.0_1 H2-1.0_1; do /ref/xbps-create -q -A noarch -n $p -s "new there" ../hp >/dev/null && /ref/xbps-rindex -a "$d/repo2/$p.noarch.xbps" >/dev/null 2>&1; done; touch -d '+5 seconds' *-repodata)
t 0 "for i in 1 2; do yes | $N update-repo later >/dev/null 2>&1; done; rm repo2/H1-1.0_1.noarch.xbps; /ref/xbps-rindex -c $d/repo2 >/dev/null 2>&1; touch -d '+10 seconds' repo2/*-repodata; $N update-repo later >/dev/null 2>&1; $N history | awk '{\$2 = \$3 = \"\"; print}' | sed 's/-r .*nroot //'"
is <<'X'
NO  CHANGES COMMAND
1  install +1 ~0 -0 -y install A
2  update-repo indexes +2 ~0 -0 update-repo later
3  update-repo indexes +0 ~0 -1 update-repo later
X
t 0 "$N history 3 | tail -2 | awk '{print \$1, \$3, \$4, \$5}'; $N --json history 3 | grep -c -e '\"before\": \"[0-9a-f]*\"' -e '\"gone\": 1'"
is <<'X'
REPOSITORY NEW UPDATED GONE
URL/repo2 0 0 1
2
X
t 1 $N -y history --takeback 3
is <<'X'
slxbps: history: operation 3 fetched indexes of repositories: it changed no package, and an index is not gone back to
slxbps: "slxbps history --takeback 1" goes back to the packages of that time
X

# upgrade --from: what one repository has, though another, asked first,
# has a newer version of another package; list-upgrades --from says so
# before. What it lacks stops it, and changes nothing.
mkdir -p froot/var/db/xbps
mk() { # directory pkgver file-directory [dependency]
    rm -rf pk && mkdir -p $1 pk/usr/share/$3 && echo $2 >pk/usr/share/$3/f
    (cd $1 && /ref/xbps-create -q -A noarch -n $2 -s "an upgrade" ${4:+-D "$4"} ../pk >/dev/null && /ref/xbps-rindex -a "$d/$1/$2.noarch.xbps" >/dev/null 2>&1)
}
mk up1 ONE-1.0_1 one; mk up1 TWO-1.0_1 two
mk up2 ONE-1.1_1 one; mk up3 TWO-1.2_1 two 'nowhere>=1'; mk up4 TWO-1.1_1 two
F="slxbps -r $d/froot"
$F -y -R $d/up1 install ONE TWO >/dev/null 2>&1
$F add-repo -p 10 up4 $d/up4 >/dev/null; $F add-repo up2 $d/up2 >/dev/null; $F add-repo up3 $d/up3 >/dev/null
t 0 "$F list-upgrades | awk '\$4 == \"update\" { print \$1, \$2, \$3 }'"
is <<'X'
ONE 1.0_1 1.1_1
TWO 1.0_1 1.1_1
X
t 0 "$F list-upgrades --from up2 | awk '\$4 == \"update\" { print \$1, \$2, \$3 }'"
is <<'X'
ONE 1.0_1 1.1_1
X
# Several: what each of them has, the first asked first.
t 0 "$F list-upgrades --from up4 --from up2 | awk '\$4 == \"update\" { print \$1, \$2, \$3 }'; $F info -s --from up2 --from up4 TWO; $F search --from up4 --from up2 'an upgrade' | cut -d' ' -f2"
is <<'X'
ONE 1.0_1 1.1_1
TWO 1.0_1 1.1_1
TWO-1.1_1 - an upgrade
TWO-1.1_1
ONE-1.1_1
X
t 0 "$F -y upgrade --from up2 >/dev/null 2>&1; $F li | awk '{print \$2}'; $F history | grep -c 'upgrade --from up2'"
is <<'X'
ONE-1.1_1
TWO-1.0_1
1
X
t 19 "$F -y upgrade --from up3 >uf.out 2>&1; rv=\$?; grep -q 'nowhere>=1' uf.out && echo said; $F li | awk '{print \$2}'; (exit \$rv)"
is <<'X'
said
ONE-1.1_1
TWO-1.0_1
X
t 2 $F upgrade --from nosuch
has "no repository nosuch"
# --repository is no name: refused, where XBPS went on with them all.
# (Here there is a directory up2, which it would be.)
t 64 "(cd / && $F -y upgrade --repository up2)"
is <<'X'
slxbps: upgrade: --repository up2: that is the name of a repository, and the option takes a URL or a directory, to be asked before the configured ones
"slxbps upgrade --from up2" asks that repository alone
X
# Nor is -r, eopkg's --repository: no root directory of that name is made.
t 64 "(mkdir -p nodir && cd nodir && $F -y upgrade -r up2)"
is <<'X'
slxbps: upgrade: --rootdir up2: that is the name of a repository, and the option, -r for short, takes the root directory of a system
"slxbps upgrade --from up2" asks that repository alone; a new root directory of that name is --rootdir ./up2
X
# Nor -c a component, nor -R the tries: the upgrade was of everything.
t 64 "(cd nodir && $F -y upgrade -c system.base)"
is <<'X'
slxbps: upgrade: -c system.base: the option is --cachedir here, and there is no such directory
-c is --component in eopkg: XBPS has no components; the meta packages (base-system, ...) group packages, and "slxbps depends" lists what one brings
A new cache directory of that name is -c ./system.base.
X
t 64 "(cd nodir && $F upgrade -yc system.base)"
has '-c is --component in eopkg'
t 0 "(cd nodir && $F list-upgrades -c pkgcache)"
hasnot 'component'
t 64 "$F -R 5 -y upgrade"
has '-R is --retry-attempts in eopkg; here it is "--retry 5"'
t 64 "$F -r '' -y remove nosuch"
is <<'X'
slxbps: remove: --rootdir is empty: the running system is --rootdir /, or no such option
X
t 64 "$F -c '' -y delete-cache"
is <<'X'
slxbps: delete-cache: --cachedir is empty: the usual directory is used without the option
X
t 64 "$F -C '' list-repo"
has "--config is empty"
# A tool prints the URL of a repository, slxbps with no password in it.
t 1 "(set +e; $F -r pwroot --ignore-conf-repos -R http://me:s3cr3t@127.0.0.1:1/x -d update-repo >pw.out 2>&1; rv=\$?; grep -c 's3cr3t' pw.out; grep -c '\[\*\] Updating repository .http://\*\*\*@127.0.0.1:1/x/' pw.out; grep -c '^ERROR: .*http://\*\*\*@127.0.0.1:1/x/' pw.out; exit \$rv)"
is <<'X'
0
1
1
X
t 0 "(cd nodir && $F -r newroot add-repo up2 $d/up2 && $F -r ./up3 add-repo up2 $d/up2 && ls)"
is <<'X'
added: up2 (DIR/up2)
added: up2 (DIR/up2)
newroot
up3
X
t 0 "$F -y upgrade >/dev/null 2>&1; $F li | awk '{print \$2}'"
is <<'X'
ONE-1.1_1
TWO-1.1_1
X

# info --from: the package as one repository has it, though it is
# installed and another is asked first.
t 0 "$F info -s TWO; $F info -s --from up3 TWO; $F info --from up3 -x TWO; $F --json info --from $d/up3 TWO | python3 -c 'import json,sys; print([(p[\"pkgver\"], p[\"source\"], p[\"properties\"][\"repository\"]) for p in json.load(sys.stdin)])'"
is <<'X'
TWO-1.1_1 - an upgrade
TWO-1.2_1 - an upgrade
nowhere>=1
[('TWO-1.2_1', 'repository', 'DIR/up3')]
X
t 2 $F info --from up3 ONE
has "no package ONE in the repository up3"

# --long of the lists: from the package database, and from the index of
# the repository asked.
(cd up2 && /ref/xbps-create -q -A noarch -n LG-1.0_1 -s "described" -H https://example.org/lg --changelog https://example.org/lg/news ../pk >/dev/null && /ref/xbps-rindex -a "$d/up2/LG-1.0_1.noarch.xbps" >/dev/null 2>&1)
$F -y install LG >/dev/null 2>&1
t 0 "$F li --long; echo; $F la -U -l up3; echo; $F la --long up2"
is <<'X'
LG-1.0_1: described
  Homepage:  https://example.org/lg
  Changes:   https://example.org/lg/news

ONE-1.1_1: an upgrade

TWO-1.1_1: an upgrade

[-] TWO-1.2_1: an upgrade

[*] LG-1.0_1: described
  Homepage:  https://example.org/lg
  Changes:   https://example.org/lg/news

[*] ONE-1.1_1: an upgrade
X
t 0 "$F --json li -l | grep -c '\"homepage\"'; $F --json la -l up2 | grep '\"changelog\"'; $F -y remove LG >/dev/null; rm up2/LG-*"
is <<'X'
1
    "changelog": "https://example.org/lg/news"
X
/ref/xbps-rindex -c $d/up2 >/dev/null 2>&1

# files --size: of the installed package, of one of the repositories
# and of a package file, the largest first; a link is left out, an
# empty file has no bytes.
rm -rf pk && mkdir -p pk/usr/share/sz pk/etc && printf 0123456789 >pk/usr/share/sz/ten && printf 012 >pk/etc/sz.conf && : >pk/usr/share/sz/empty && ln -s ten pk/usr/share/sz/link
(cd up2 && /ref/xbps-create -q -A noarch -n SZ-1.0_1 -s sizes -F /etc/sz.conf ../pk >/dev/null && /ref/xbps-rindex -a "$d/up2/SZ-1.0_1.noarch.xbps" >/dev/null 2>&1)
$F files -s SZ >sz.repo 2>&1
$F files -s $d/up2/SZ-1.0_1.noarch.xbps >sz.file 2>&1
$F -y install SZ >/dev/null 2>&1
t 0 "$F files -s SZ | tee sz.inst; cmp sz.inst sz.repo && cmp sz.inst sz.file && echo same"
is <<'X'
SIZE  FILE
10 B  /usr/share/sz/ten
3 B   /etc/sz.conf
0 B   /usr/share/sz/empty

3 files, 13 B
same
X
# files --long: the links too, with what the package says of each.
$F -R $d/up2 files -a -l SZ >sz.repo 2>&1
$F files --long $d/up2/SZ-1.0_1.noarch.xbps >sz.file 2>&1
t 0 "$F files -l --sort-by type SZ | sed -E 's/([0-9a-f]{8})[0-9a-f]{56}/\\1/'; $F files -l SZ | tee sz.inst >/dev/null; cmp sz.inst sz.repo && cmp sz.inst sz.file && echo same"
is <<'X'
TYPE           SIZE  SHA256    FILE
configuration  3 B   bf6aaaab  /etc/sz.conf
file           0 B   e3b0c442  /usr/share/sz/empty
file           10 B  84d89877  /usr/share/sz/ten
link           -     -         /usr/share/sz/link -> /usr/share/sz/ten

3 files, 13 B; 1 link
same
X
t 2 $F files --size nothing
has "no package nothing, installed or in the repositories"

# An option of eopkg that XBPS has nothing under is told why.
t 64 $F upgrade -b
is <<'X'
slxbps: upgrade: unknown option -b
-b, --bypass-update-repo, is eopkg's; here it is "--no-sync"
Try "slxbps help upgrade".
X
t 64 $F upgrade --security-only
is <<'X'
slxbps: upgrade: unknown option --security-only
--security-only is eopkg's: the repositories of XBPS do not say which versions mend a fault of security; "list-upgrades --long" shows where the changes of each are told
Try "slxbps help upgrade".
X
t 64 $F remove --ignore-dependency SZ
has "--ignore-dependency is eopkg's; here it is \"--force-revdeps\""
# What the check finds, for a program, with the status of the tool.
mkdir -p ckd/usr && echo one >ckd/usr/one && echo two >ckd/usr/two && ln -s one ckd/usr/ln
(mkdir -p ckr && cd ckr && /ref/xbps-create -q -A noarch -n CK-1.0_1 -s "to check" ../ckd && /ref/xbps-rindex -a CK-1.0_1.noarch.xbps >/dev/null 2>&1)
CK="slxbps -r $d/ckroot --ignore-conf-repos -R $d/ckr"
t 0 "$CK -y install CK >/dev/null 2>&1; $CK --json check"
is <<'X'
[]
X
t 1 "echo x >>ckroot/usr/one; rm ckroot/usr/two; ln -sf two ckroot/usr/ln; $CK --json -v check CK 2>&1 | grep -e kind -e file -e other; $CK --json check >/dev/null"
is <<'X'
    "kind": "changed",
    "file": "/usr/one",
    "kind": "missing",
    "file": "/usr/two",
    "message": "unexistent file /usr/two."
    "kind": "link",
    "file": "/usr/ln",
X
t 2 $CK --json check CJ
is <<'X'
slxbps: CJ is not installed
slxbps: CJ: did you mean CK?
[]
X
# check --config is eopkg's name of --conf-files, and the global option
# here: the package after it is not taken for a directory.
t 64 $F check --config SZ
is <<'X'
slxbps: check: --config is the configuration directory here, and is given no path
eopkg's "check --config" is "slxbps check --conf-files"; a directory is --config=DIR
Try "slxbps help check".
X
t 0 $F check --config $d/froot/etc/xbps.d SZ

# ---------------------------------------------------------------- links in the state, as root
# A /var of root's on another disk is root's choice and taken; a link
# that another user made, or one in a directory another user may
# write, is not written through: nothing is done, and the place it
# points at stays empty.
cd /tmp && d=$(mktemp -d) && cd "$d"
mkdir -p disk/var/db/xbps lroot && ln -s "$d/disk/var" lroot/var
S3="slxbps -r $d/lroot --ignore-conf-repos"
t 0 "$S3 list-installed; $S3 history --snapshot; ls disk/var/db/slxbps"
is <<'X'
Recorded the present state as operation 1: 0 packages.
history
lock
X
mkdir -p uroot/var/db/xbps elsewhere && chown nobody elsewhere && ln -s "$d/elsewhere" uroot/var/db/slxbps && chown -h nobody uroot/var/db/slxbps
t 1 "slxbps -r $d/uroot --ignore-conf-repos history --snapshot; rv=\$?; ls elsewhere | wc -l; (exit \$rv)"
is <<'X'
slxbps: DIR/uroot/var/db/slxbps is a symbolic link that another user than root may have made: slxbps does not write its state through one; nothing was done
0
X
mkdir -p oroot/var/db/xbps && chmod 1777 oroot/var/db && ln -s "$d/elsewhere" oroot/var/db/slxbps
t 0 "slxbps -r $d/oroot --ignore-conf-repos history --snapshot >/dev/null; ls elsewhere | wc -l"
is <<'X'
2
X
chmod 0777 oroot/var/db && rm -rf elsewhere/*
t 1 "slxbps -r $d/oroot --ignore-conf-repos history --snapshot; rv=\$?; ls elsewhere | wc -l; (exit \$rv)"
has "is a symbolic link that another user than root may have made"
has "0"

# A full disk: xbps-pkgdb and xbps-reconfigure end with status 0 and
# leave the package database as it was. (/dev/shm is small, and a file
# system of its own.)
w=$(mktemp -d /dev/shm/full.XXXXXX)
xbps-install -r $w/root -i -R $(sh /ct/fixtures/txn-repo.sh)/repo -y B ALT1 >/dev/null 2>&1
sed -i '/<key>ALT1</,$s/<string>installed</<string>unpacked</' $w/root/var/db/xbps/pkgdb-0.38.plist
cat /dev/zero >$w/fill 2>/dev/null
t 1 "slxbps -r $w/root --no-history hold B"
has "slxbps: xbps-pkgdb -m hold changed nothing for B: $w/root/var/db/xbps/pkgdb-0.38.plist was not written (is the disk full?)"
t 1 "slxbps -r $w/root --no-history configure-pending ALT1"
has "slxbps: configure-pending: still not configured: ALT1"
rm -f $w/fill
t 0 "slxbps -r $w/root --no-history hold B && slxbps -r $w/root --no-history configure-pending >/dev/null && slxbps -r $w/root list-installed -i"
hasnot "unpacked"
has "hold"
rm -rf $w

# ---------------------------------------------------------------- history --revert, and who needs what goes
# An upgrade of app brings newlib in. Taken back, newlib goes with it;
# but not when a package needs a library of it, or what only it provides
# any more: what xbps-remove would refuse is not begun.
cd /tmp && d=$(mktemp -d) && cd "$d"
mkdir r1 r2 r3
mk() { # directory pkgver [options of xbps-create]
    to=$1 pkgver=$2; shift 2
    rm -rf pk && mkdir -p pk/usr/share/${pkgver%-*} && echo $pkgver >pk/usr/share/${pkgver%-*}/f
    (cd $to && /ref/xbps-create -q -A noarch -n $pkgver -s "a test" "$@" ../pk >/dev/null && /ref/xbps-rindex -a "$d/$to/$pkgver.noarch.xbps" >/dev/null 2>&1)
}
mk r1 app-1.0_1; mk r1 other-1.0_1 -D "vnew>=0"; mk r1 oldprov-1.0_1 -P "vnew-1.0_1"
mk r2 app-2.0_1 -D "newlib>=1.0"; mk r2 newlib-1.0_1 -P "vnew-1.0_1" --shlib-provides "libnew.so.1"
mk r2 shu-1.0_1 --shlib-requires "libnew.so.1"; mk r3 oldprov-2.0_1
way() { # root first-packages then...: installs, upgrades app, does the rest
    mkdir -p $1/var/db/xbps; V="slxbps -r $d/$1 --ignore-conf-repos"
    $V -R $d/r1 -y install $2 && $V -R $d/r2 -R $d/r1 -y upgrade app && { [ -z "${3:-}" ] || $V -R $d/r3 -R $d/r2 -R $d/r1 -y $3; }
}
t 0 "way v1 app >/dev/null 2>&1 && \$V -R $d/r1 -y history --revert 2 >/dev/null && \$V li | awk '{print \$2}'"
is <<'X'
app-1.0_1
X
t 0 "way v2 app 'install shu' >/dev/null 2>&1; for n in -n ''; do \$V -R $d/r1 \$n -y history --revert 2 2>&1 | grep -v '^ *[0-9]' | grep -e slxbps: -e ' removed '; done; \$V li | awk '{print \$2}'; \$V history | awk 'END {print \$4, \$5}'"
is <<'X'
slxbps: newlib, which operation 2 installed, is needed by shu: left as it is
slxbps: newlib, which operation 2 installed, is needed by shu: left as it is
app-1.0_1
newlib-1.0_1
shu-1.0_1
revert +0
X
t 0 "way v3 'app oldprov other' 'upgrade oldprov' >/dev/null 2>&1; for n in -n ''; do \$V -R $d/r1 \$n -y history --revert 2 2>&1 | grep -v '^ *[0-9]' | grep -e slxbps: -e ' removed '; done; \$V li | awk '{print \$2}'; \$V history | awk 'END {print \$4, \$5}'"
is <<'X'
slxbps: newlib, which operation 2 installed, is needed by other: left as it is
slxbps: newlib, which operation 2 installed, is needed by other: left as it is
app-1.0_1
newlib-1.0_1
oldprov-2.0_1
other-1.0_1
revert +0
X

# rnew replaces rold: xbps-remove takes rold away with it, though rapp
# needs it. What came for rapp is left when it cannot go first; one that
# nothing needs goes first, and rold comes back after it.
mk r1 rold-1.0_1; mk r1 rapp-1.0_1 -D "rold>=0"
mk r2 rnew-1.0_1 -R "rold>=0"; mk r2 rapp-2.0_1 -D "rnew>=0"
rway() { # root command...: installs, does the command with the new repository
    mkdir -p $1/var/db/xbps; V="slxbps -r $d/$1 --ignore-conf-repos -R $d/r2 -R $d/r1"
    slxbps -r $d/$1 --ignore-conf-repos -R $d/r1 -y install $2 && $V -y $3
}
for back in "--revert 2" "--takeback 1"; do
    root=v4${back##* }
    t 0 "rway $root rapp upgrade >/dev/null 2>&1; for n in -n '' ''; do \$V \$n -y history $back 2>&1 | grep -e '^slxbps: rnew' -e ' removed ' -e 'nothing else'; done; \$V li | awk '{print \$2}'; \$V check >/dev/null 2>&1; echo \$?"
    is <<'X'
slxbps: rnew replaces rold, which xbps-remove would remove with it, and cannot be removed before: left as it is
slxbps: rnew replaces rold, which xbps-remove would remove with it, and cannot be removed before: left as it is
slxbps: rnew replaces rold, which xbps-remove would remove with it: left as it is
There is nothing else to do.
rapp-1.0_1
rnew-1.0_1
rold-1.0_1
0
X
done
t 0 "rway v5 rold 'install rnew' >/dev/null 2>&1; \$V -y history --revert 2 2>&1 | grep -e slxbps: -e ' removed ' -e ' successfully'; \$V li | awk '{print \$2}'"
is <<'X'
  removed    rnew-1.0_1
Removed `rnew-1.0_1' successfully.
rold-1.0_1: installed successfully.
rold-1.0_1
X

# Both are there, and nothing needs rnew: removing it would take rold
# away, which rapp needs. What rnew needs stays with it, the other orphan
# goes. With rold on hold rnew goes alone, and what nothing needs goes
# along as ever.
mk r3 rold-1.0_1; mk r3 rapp-1.0_1 -D "rold>=0"; mk r3 rdep-1.0_1; mk r3 stray-1.0_1
mk r3 rnew-1.0_1 -R "rold>=0" -D "rdep>=0"
W="slxbps -r $d/v6 --ignore-conf-repos -R $d/r3"
mkdir -p v6/var/db/xbps
t 0 "{ \$W -y install rnew stray && \$W -y install rapp && \$W mark auto rnew stray; } >/dev/null 2>&1; \$W li | awk '{print \$2}'"
is <<'X'
rapp-1.0_1
rdep-1.0_1
rnew-1.0_1
rold-1.0_1
stray-1.0_1
X
cp -a v6 v7
for c in "remove rnew" "autoremove rnew" "-n remove rnew"; do
    t 1 "\$W -y $c 2>&1 | sed 's/autoremove/remove/'; \$W -y $c >/dev/null 2>&1"
    is <<'X'
slxbps: rnew replaces rold, which rapp needs and xbps-remove would remove with it.
Nothing was changed. To keep rold:
  slxbps hold rold
  slxbps remove rnew
  slxbps unhold rold
--force-revdeps removes them all the same.
X
done
t 0 "for n in -n '' ''; do \$W \$n -y remove-orphans 2>&1 | grep -e '^slxbps:' -e '^Removed' -e ' remove '; done; \$W li | awk '{print \$2}'; \$W check >/dev/null 2>&1; echo \$?"
is <<'X'
slxbps: rnew replaces rold, which rapp needs and xbps-remove would remove with it: left as it is
stray  1.0_1  -  remove  DIR/r3
slxbps: rnew replaces rold, which rapp needs and xbps-remove would remove with it: left as it is
Removed `stray-1.0_1' successfully.
slxbps: rnew replaces rold, which rapp needs and xbps-remove would remove with it: left as it is
rapp-1.0_1
rdep-1.0_1
rnew-1.0_1
rold-1.0_1
0
X
t 0 "{ \$W hold rold && \$W -y remove rnew && \$W unhold rold; } >/dev/null 2>&1; \$W li | awk '{print \$2}'"
is <<'X'
rapp-1.0_1
rdep-1.0_1
rold-1.0_1
X
W="slxbps -r $d/v7 --ignore-conf-repos -R $d/r3"
t 0 "\$W -y remove rapp >/dev/null 2>&1; \$W -y remove-orphans 2>&1 | grep -e slxbps: -e '^Removed' | sort; \$W li | awk '{print \$2}'"
is <<'X'
Removed `rdep-1.0_1' successfully.
Removed `rnew-1.0_1' successfully.
Removed `rold-1.0_1' successfully.
Removed `stray-1.0_1' successfully.
X

# One that replaces two, of which one is needed: neither goes, and two was
# asked for by the user. One that is needed by what is left is left too,
# with what it replaces.
mkdir -p r4; mk r4 rold-1.0_1; mk r4 rtwo-1.0_1; mk r4 rapp-1.0_1 -D "rold>=0"; mk r4 rtool-1.0_1; mk r4 stray-1.0_1
mk r4 rhelp-1.0_1 -R "rtool>=0"; mk r4 rnew-1.0_1 -R "rold>=0 rtwo>=0" -D "rhelp>=0"; mk r4 rnewer-1.0_1 -R "rnew>=0"
W="slxbps -r $d/v8 --ignore-conf-repos -R $d/r4"
mkdir -p v8/var/db/xbps
t 0 "{ \$W -y install rnew stray && \$W -y install rapp rtwo rtool && \$W mark auto rnew stray; } >/dev/null 2>&1; \$W -y remove-orphans 2>&1 | grep -e slxbps: -e '^Removed'; \$W li | awk '{print \$2}'"
is <<'X'
slxbps: rnew replaces rold, which rapp needs and xbps-remove would remove with it: left as it is
Removed `stray-1.0_1' successfully.
rapp-1.0_1
rhelp-1.0_1
rnew-1.0_1
rold-1.0_1
rtool-1.0_1
rtwo-1.0_1
X
# Of a chain XBPS takes one link only: rold stays, and nothing is refused.
for c in "remove rnewer" remove-orphans; do
    rm -rf v9 && mkdir -p v9/var/db/xbps && W="slxbps -r $d/v9 --ignore-conf-repos -R $d/r4"
    t 0 "{ \$W -y install rnewer && \$W -y install rnew && \$W -y install rapp && \$W mark auto rnewer rnew rhelp; } >/dev/null 2>&1; \$W -y $c 2>&1 | grep -e slxbps: -e '^Removed .rn'; \$W li | awk '{print \$2}' | grep -v rhelp"
    is <<'X'
Removed `rnew-1.0_1' successfully.
Removed `rnewer-1.0_1' successfully.
rapp-1.0_1
rold-1.0_1
X
done

# A package database that cannot be read: nothing is checked, and neither
# the database nor the cache is touched, which the C tools would do.
W="slxbps -r $d/v10"
mkdir -p v10/var/db/xbps v10/var/cache/xbps v10/etc/xbps.d
echo "repository=$d/r4" >v10/etc/xbps.d/r.conf
echo garbage >v10/var/db/xbps/pkgdb-0.38.plist
cp r4/*.xbps v10/var/cache/xbps
for c in check "check rapp" "check --only pkgdb rapp" "check --reinstall" "delete-cache --all" "delete-cache --all --uninstalled"; do
    t 1 "\$W -y $c 2>&1 | grep -e slxbps: -e ^Removed; cat v10/var/db/xbps/pkgdb-0.38.plist; ls v10/var/cache/xbps | wc -l; \$W -y $c >/dev/null 2>&1"
    is <<'X'
slxbps: cannot read the package database: Invalid argument
garbage
8
X
done
# Nor do the packages kept for going back go, with an empty cache.
rm v10/var/cache/xbps/*; mkdir -p v10/var/db/slxbps/files; cp r4/rold-1.0_1.noarch.xbps v10/var/db/slxbps/files
t 1 "\$W -y delete-cache --all 2>&1 | grep slxbps:; ls v10/var/db/slxbps/files | wc -l; \$W -y delete-cache --all >/dev/null 2>&1"
is <<'X'
slxbps: cannot read the package database: Invalid argument
1
X
t 1 "\$W -n remove-orphans 2>&1 | grep slxbps:; \$W -n remove-orphans >/dev/null 2>&1"
is <<'X'
slxbps: cannot read the package database: Invalid argument
X
# A root without one is no error: there is nothing to check.
rm v10/var/db/xbps/pkgdb-0.38.plist
t 0 $W check
t 0 $W check --only files

# ---------------------------------------------------------------- a lost package database
w=$(sh /ct/fixtures/txn-repo.sh); R="slxbps -r $w/root --ignore-conf-repos -R $w/repo"; db=$w/root/var/db/xbps/pkgdb-0.38.plist
t 0 "$R -y install C ALT1 && $R hold B && cmp $db $w/root/var/db/slxbps/pkgdb.plist"
cp $db $w/good
t 0 $R rebuild-db
has "The package database can be read: 4 packages. It is left as it is."
# Cut short, and gone: the tools have nothing to go by.
head -c 700 $w/good >$db
t 1 $R -y install E
has "\"slxbps rebuild-db\" can put back the copy slxbps has of it"
t 0 "$R -n rdb && cmp -n 700 $w/good $db"
has "It agrees with the lists of files on the disk."
t 0 "$R -y rebuild-db && cmp $db $w/good && /ref/xbps-pkgdb -r $w/root -a"
has "The package database is back."
t 0 "wc -c <$w/root/var/db/slxbps/pkgdb.broken"
is <<'X'
700
X
rm $db
t 1 $R -y install E
has "there are packages: \"slxbps rebuild-db\" puts back the copy of it"
t 0 "echo n | $R rebuild-db; ls $db 2>/dev/null | wc -l"
has "Do you want to put the copy back? [y/N]"
t 0 "$R -y rebuild-db && cmp $db $w/good && $R list-installed --hold && $R -y install E"
has "B-1.0_1"
# Changed by the tools alone since the copy was made: named, and put
# right by installing or removing again.
t 0 "/ref/xbps-remove -y -r $w/root E ALT1 && /ref/xbps-install -y -r $w/root -i --repository=$w/repo F1 && rm $db"
t 1 $R -y rebuild-db
has "the copy has packages whose list of files is gone:"
has "  ALT1"
has "the copy lacks packages whose list of files is on the disk:"
has "  F1"
t 0 "$R -y rebuild-db --force 2>/dev/null && $R -y install --force F1 && $R -y remove -f ALT1 E"
t 0 $R rebuild-db
hasnot "slxbps install --force"
t 0 "$R list-installed; /ref/xbps-pkgdb -r $w/root -a"
has "F1-1.0_1"
hasnot "ALT1-1.0_1"
rm -f $db $w/root/var/db/slxbps/pkgdb.plist
t 1 $R -y rebuild-db --force
has "Without one it cannot be rebuilt. Nothing was changed."
rm -rf $w

if [ -n "${STEPS:-}" ] && [ "$steps" != "$STEPS" ]; then
    echo "FAIL [$tools] $steps steps ran, tools/stats counts $STEPS"
    fails=$((fails + 1))
fi
if [ $fails = 0 ]; then
    echo "frontend [$tools]: $steps steps, all as expected"
else
    echo "frontend [$tools]: $steps steps, $fails FAILED"
fi
[ $fails = 0 ]
