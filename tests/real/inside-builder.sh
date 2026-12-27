#!/bin/sh
# inside-builder.sh — runs in the reference container; see builder.sh.
#
# Every command is run with the C tools and with the Go tools, each in
# a directory of its own, /w/ref and /w/slx. Standard output, standard
# error and the exit status must be the same, and the status the one the
# command is to end with (lib.sh). The one thing
# masked is the revision after "GIT:", which xbps-dgraph writes in the
# first line of a graph.
set -u

MIRROR="${MIRROR:-https://repo-default.voidlinux.org/current}"
. /real/lib.sh

mkdir -p /etc/xbps.d /w/ref /w/slx /c
echo "repository=$MIRROR" >/etc/xbps.d/00-repository-main.conf
# tar reads an index through the program of its compression.
/ref/xbps-install -Sy git zstd xz lz4 bzip2 >/tmp/tools.log 2>&1 ||
    { echo "builder: cannot install git and the compressors"; tail -n 5 /tmp/tools.log; exit 1; }
git clone -q --depth 1 https://github.com/void-linux/void-packages.git /vp ||
    { echo "builder: cannot clone void-packages"; exit 1; }
# xbps-checkvers prints in the order readdir() gives the templates:
# both get a copy made the same way, which has the same order.
cp -a /vp /w/ref/vp
cp -a /vp /w/slx/vp
templates=$(ls /w/ref/vp/srcpkgs | wc -l)

# xbps-checkvers: every template of the tree against the repository
# and against the installed packages; the second run reads the cache
# the first wrote, and the cache itself is compared.
C="@T@/xbps-checkvers -D @W@/vp"
# Without -s and -I only what is installed is looked at, and there may
# be nothing to say.
same -q "checkvers"          "$C"
same -q "checkvers, cached"  "$C"
same "checkvers cache file"  "sha256sum <@W@/vp/.xbps-checkvers-0.58.plist"
same "checkvers -s"          "$C -s"
same "checkvers -I"          "$C -I"
same "checkvers -I -s"       "$C -I -s"
same "checkvers -e"          "$C -e"
same "checkvers -f"          "$C -s -f '%n|%r|%s|%t|%R'"
same "checkvers -m"          "$C -m -s bash gcc linux no-such-package"
same -q "checkvers --staging" "$C --staging"

# xbps-dgraph: graphs of real packages, from the repository and from
# the package database.
for p in bash gcc git perl xbps curl 'bash>=5' no-such-package; do
    for mode in "-R -f" "-R -m" "-f" "-m"; do
        # gcc and curl are not installed in the image.
        case "$p:$mode" in
            no-such-package:* | gcc:-f | gcc:-m | curl:-f | curl:-m) want=1 ;;
            *) want=0 ;;
        esac
        same -s $want "dgraph $mode $p" "@T@/xbps-dgraph $mode '$p'"
    done
done
same "dgraph -M -R -f"       "@T@/xbps-dgraph -M -R -f curl"
same "dgraph -g"             "cd @W@ && @T@/xbps-dgraph -g && cat xbps-dgraph.conf"

# xbps-rindex: real packages indexed, signed, cleaned.
/ref/xbps-install -c /c -yD bash coreutils perl git gcc >/tmp/dl.log 2>&1 ||
    { echo "builder: cannot download packages"; tail -n 5 /tmp/dl.log; exit 1; }
packages=$(ls /c/*.xbps | wc -l)
for t in ref slx; do
    mkdir -p /w/$t/repo
    cp /c/*.xbps /w/$t/repo/
    cp /keys/rsa.pem /keys/pkcs8.pem /w/$t/
done
R="@T@/xbps-rindex"
member() { echo "tar -xOf @W@/repo/x86_64-repodata $1 >@W@/member && sha256sum <@W@/member"; }
same "rindex -a"             "sorted $R -a @W@/repo/*.xbps && $(member index.plist)"
same "rindex -a, again"      "sorted $R -a @W@/repo/*.xbps && $(member index.plist)"
same "rindex -f -a"          "$R -f -a @W@/repo/bash-*.xbps 2>&1 && $(member index.plist)"
same "rindex -s"             "$R --privkey @W@/rsa.pem --signedby 'Test <t@example.org>' -s @W@/repo 2>&1 && $(member index-meta.plist) && $(member index.plist)"
same "rindex -S"             "sorted $R --privkey @W@/rsa.pem --signedby 'Test <t@example.org>' -S @W@/repo/*.xbps && cd @W@/repo && sha256sum *.sig2"
same -q "rindex -S, again"   "$R --privkey @W@/rsa.pem -S @W@/repo/bash-*.xbps 2>&1"
same "rindex -s, PKCS#8 key" "$R --privkey @W@/pkcs8.pem --signedby Other -s @W@/repo 2>&1 && $(member index-meta.plist)"
same "rindex -c"             "rm @W@/repo/perl-5*.xbps && sorted $R -c @W@/repo && $(member index.plist)"
same "rindex -C -c"          "echo x >>\$(ls @W@/repo/git-2*.xbps) && sorted $R -C -c @W@/repo && $(member index.plist)"
same "rindex -r"             "cp /c/perl-5*.xbps @W@/repo/ && sorted $R -r @W@/repo && ls @W@/repo"
# GNU tar does not tell lz4 by itself.
same "rindex --compression"  "for c in none gzip bzip2 lz4 xz zstd; do $R --compression \$c -f -a @W@/repo/bash-*.xbps >/dev/null 2>&1 && echo \$c && tar \$([ \$c = lz4 ] && echo -Ilz4) -xOf @W@/repo/x86_64-repodata index.plist >@W@/member && sha256sum <@W@/member || exit 1; done"

# Each reads the signed repository the other made.
for pair in "ref slx" "slx ref"; do
    set -- $pair
    r=/r/$1$2
    mkdir -p $r/var/db/xbps/keys
    yes | /$2/xbps-install -r $r -R /w/$1/repo -S >/dev/null 2>&1
    /$2/xbps-query -r $r --repository=/w/$1/repo -L 2>&1 | grep -q 'RSA signed' &&
        /$2/xbps-install -r $r -R /w/$1/repo -n bash >/dev/null 2>&1 ||
        { echo "DIFF the $2 tools cannot use the repository the $1 tools signed"; fail=1; }
done

echo "builder: $n commands on $templates templates and $packages packages"
if [ $fail = 0 ]; then echo "builder: the same with both"; else echo "builder: differences"; fi
exit $fail
