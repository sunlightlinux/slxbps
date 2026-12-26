#!/bin/sh
# hostile-repo.sh VARIANT [ARG]: a repository with one package, T-1.0_1
# (a file usr/share/t/readme), changed by /aux/pkgtamper VARIANT (its
# index instead, for a VARIANT that starts with "index-"), and
# beside it an empty root and a directory "outside" with a file
# "victim", mode 600, that nothing installed into the root may touch.
# With VARIANT alternatives the package is made with ARG as its
# alternatives ("group:link:target ...") and nothing is changed after.
# ARG may use @D@ for the directory. Prints the directory.
set -e
d=$(mktemp -d)
chmod 755 "$d"
cd "$d"
mkdir -p root outside repo pkg/usr/share/t
echo secret > outside/victim
chmod 600 outside/victim
echo readme > pkg/usr/share/t/readme
find pkg outside -exec touch -h -d @1700000000 {} +
arg=$(echo "${2:-}" | sed "s#@D@#$d#g")
cd repo
if [ "${1:-}" = alternatives ]; then
    /ref/xbps-create -q -A noarch -s test --alternatives "$arg" -n T-1.0_1 ../pkg
    /ref/xbps-rindex -a "$PWD"/T-1.0_1.noarch.xbps >/dev/null 2>&1
    echo "$d"
    exit 0
fi
/ref/xbps-create -q -A noarch -s test -n T-1.0_1 ../pkg
if [ "${1#index-}" != "$1" ]; then
    /ref/xbps-rindex -a "$PWD"/T-1.0_1.noarch.xbps >/dev/null 2>&1
    /aux/pkgtamper x86_64-repodata new "$1" "$arg"
    mv new x86_64-repodata
elif [ -n "$1" ]; then
    /aux/pkgtamper T-1.0_1.noarch.xbps new "$1" "$arg"
    mv new T-1.0_1.noarch.xbps
    /ref/xbps-rindex -a "$PWD"/T-1.0_1.noarch.xbps >/dev/null 2>&1
fi
echo "$d"
