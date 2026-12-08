#!/bin/sh
# inside-builder.sh — runs in the reference container; see builder.sh.
#
# Every command is run with the C tools and with the Go tools, each in
# a directory of its own, /w/ref and /w/slx. Standard output with the
# exit status, and standard error, must be the same. The one thing
# masked is the revision after "GIT:", which xbps-dgraph writes in the
# first line of a graph.
set -u

MIRROR="${MIRROR:-https://repo-default.voidlinux.org/current}"
fail=0
n=0

# same NAME COMMAND: @T@ is the tools' directory, @W@ the working one.
same() {
    name=$1; shift
    for t in ref slx; do
        cmd=$(echo "$*" | sed "s#@T@#/$t#g;s#@W@#/w/$t#g")
        (eval "$cmd") 2>/tmp/$t.err | sed "s#/w/$t#W#g;s/ GIT: [^ ]* / GIT: REV /" >/tmp/$t.out
        sed -i "s#/w/$t#W#g" /tmp/$t.err
    done
    n=$((n + 1))
    if ! cmp -s /tmp/ref.out /tmp/slx.out || ! cmp -s /tmp/ref.err /tmp/slx.err; then
        echo "DIFF $name"
        diff /tmp/ref.out /tmp/slx.out | head -n "${VERBOSE:-8}"
        diff /tmp/ref.err /tmp/slx.err | head -n "${VERBOSE:-8}"
        fail=1
    fi
}

mkdir -p /etc/xbps.d /w/ref /w/slx /c
echo "repository=$MIRROR" >/etc/xbps.d/00-repository-main.conf
/ref/xbps-install -Sy git >/tmp/tools.log 2>&1 ||
    { echo "builder: cannot install git"; tail -n 5 /tmp/tools.log; exit 1; }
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
same "checkvers"             "$C; echo \$?"
same "checkvers, cached"     "$C; echo \$?"
same "checkvers cache file"  "sha256sum <@W@/vp/.xbps-checkvers-0.58.plist"
same "checkvers -s"          "$C -s; echo \$?"
same "checkvers -I"          "$C -I; echo \$?"
same "checkvers -I -s"       "$C -I -s; echo \$?"
same "checkvers -e"          "$C -e; echo \$?"
same "checkvers -f"          "$C -s -f '%n|%r|%s|%t|%R'; echo \$?"
same "checkvers -m"          "$C -m -s bash gcc linux no-such-package; echo \$?"
same "checkvers --staging"   "$C --staging; echo \$?"

# xbps-dgraph: graphs of real packages, from the repository and from
# the package database.
for p in bash gcc git perl xbps curl 'bash>=5' no-such-package; do
    for mode in "-R -f" "-R -m" "-f" "-m"; do
        same "dgraph $mode $p" "@T@/xbps-dgraph $mode '$p'; echo \$?"
    done
done
same "dgraph -M -R -f"       "@T@/xbps-dgraph -M -R -f curl; echo \$?"
same "dgraph -g"             "cd @W@ && @T@/xbps-dgraph -g; echo \$?; cat xbps-dgraph.conf"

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
member() { echo "tar -xOf @W@/repo/x86_64-repodata $1 | sha256sum"; }
same "rindex -a"             "$R -a @W@/repo/*.xbps 2>&1 | sort; $(member index.plist)"
same "rindex -a, again"      "$R -a @W@/repo/*.xbps 2>&1 | sort; $(member index.plist)"
same "rindex -f -a"          "$R -f -a @W@/repo/bash-*.xbps 2>&1; $(member index.plist)"
same "rindex -s"             "$R --privkey @W@/rsa.pem --signedby 'Test <t@example.org>' -s @W@/repo 2>&1; $(member index-meta.plist); $(member index.plist)"
same "rindex -S"             "$R --privkey @W@/rsa.pem --signedby 'Test <t@example.org>' -S @W@/repo/*.xbps 2>&1 | sort; cd @W@/repo && sha256sum *.sig2"
same "rindex -S, again"      "$R --privkey @W@/rsa.pem -S @W@/repo/bash-*.xbps 2>&1"
same "rindex -s, PKCS#8 key" "$R --privkey @W@/pkcs8.pem --signedby Other -s @W@/repo 2>&1; $(member index-meta.plist)"
same "rindex -c"             "rm @W@/repo/perl-5*.xbps; $R -c @W@/repo 2>&1 | sort; $(member index.plist)"
same "rindex -C -c"          "echo x >>\$(ls @W@/repo/git-2*.xbps); $R -C -c @W@/repo 2>&1 | sort; $(member index.plist)"
same "rindex -r"             "cp /c/perl-5*.xbps @W@/repo/; $R -r @W@/repo 2>&1 | sort; ls @W@/repo"
same "rindex --compression"  "for c in none gzip bzip2 lz4 xz zstd; do $R --compression \$c -f -a @W@/repo/bash-*.xbps >/dev/null 2>&1; echo \$c \$?; $(member index.plist); done"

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
