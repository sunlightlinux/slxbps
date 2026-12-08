#!/bin/sh
# inside.sh — runs in the reference container; see run.sh.
#
# t STATUS COMMAND runs a command and checks its exit status; what it
# printed, with the fixture's directory written as DIR, is then looked
# at by "is" (the whole output) and "has"/"hasnot" (a line or part).
# Columns are as wide as their longest value, a directory name or a
# date among them, so runs of blanks count as two.
set -u
export PATH=/slx:/usr/bin:/bin
tools=${SLXBPS_TOOLS:-/slx}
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
t 0 $S list-upgrades
is <<'X'
PACKAGE  INSTALLED  NEW    ACTION  REPOSITORY
A        1.0_1      1.1_1  update  DIR/repo2
B        1.0_1      1.1_1  update  DIR/repo2
X
t 0 $S -n upgrade
t 0 $S history
hasnot "upgrade"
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
t 0 $S --no-history -y install C
t 0 $S history -l 1
has "autoremove"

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

# ---------------------------------------------------------------- going back with the cache
# A signed remote repository that moves on: the old versions are only
# in the cache, with the signatures they came with.
d=$(sh /ct/fixtures/txn-remote.sh); cd "$d"; U=$(cat url)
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
# The index is asked for with If-Modified-Since, to the second.
touch -d '+5 seconds' repo/x86_64-repodata
t 0 $S -y upgrade
has "B-1.1_1: updated successfully."
t 0 $S -n history -t 1
has "Every version is available: 2 from the cache, 0 from the repositories."
# A cached package that was changed has no signature that stands.
cp root/var/cache/xbps/A-1.0_1.noarch.xbps keep.xbps
echo x >>root/var/cache/xbps/A-1.0_1.noarch.xbps
t 1 $S -y history -t 1
is <<'X'
Going back to the state after operation 1 (install, DATE):

  downgraded A 1.1_1 -> 1.0_1
  downgraded B 1.1_1 -> 1.0_1

slxbps: these cached packages have no signature by a repository key you trust:
  A-1.0_1
Nothing was changed. --unverified installs them as they are.
X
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

# ---------------------------------------------------------------- the rest
t 0 $S info B
has "pkgver: B-1.0_1"
t 0 $S info C
has "pkgver: C-1.0_1"
t 2 $S info nothing
has "no package nothing, installed or in the repositories"
t 0 $S blame B
has "Package:    B-1.0_1"
t 0 $S search-file /usr/bin/a
has "A-1.0_1: /usr/bin/a (regular file)"
t 0 $S search A
has "[-] A-1.1_1"
has "[-] C-1.0_1"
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
t 2 $S why nothing
has "nothing is not installed"
t 64 $S instal B
has 'Did you mean "install"?'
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
t 64 $S --json search A
has "search has no --json output"

if [ $fails = 0 ]; then
    echo "frontend [$tools]: $steps steps, all as expected"
else
    echo "frontend [$tools]: $steps steps, $fails FAILED"
fi
[ $fails = 0 ]
