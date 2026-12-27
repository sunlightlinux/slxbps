#!/bin/sh
# Print the path of a new directory like the one of txn-repo.sh, whose
# repo/ is signed and served over HTTP by a server left running. The
# address is in the file url of that directory.
#
#   key.pem   the key the repository is signed with, made for this run
#   root/     an empty root directory
#
# With "badsig" as argument the signature of A is the one of another
# package; with "tampered", A's binary package was modified after it
# was signed.
set -e
# A port of its own for every call: the servers are left running.
port=$(($(cat /tmp/txn-port 2>/dev/null || echo 18000) + 1))
echo $port > /tmp/txn-port
d=$(sh /ct/fixtures/txn-repo.sh)
cd "$d"
openssl genrsa -out key.pem 2048 2>/dev/null
/ref/xbps-rindex --sign --signedby "Test <test@example.org>" --privkey key.pem "$d/repo" >/dev/null 2>&1
/ref/xbps-rindex --sign-pkg --privkey key.pem "$d"/repo/*.xbps >/dev/null 2>&1
case ${1:-} in
badsig) cp repo/B-1.0_1.noarch.xbps.sig2 repo/A-1.0_1.noarch.xbps.sig2 ;;
tampered) echo x >> repo/A-1.0_1.noarch.xbps ;;
esac
/aux/fileserver "$d" "$port" >/dev/null 2>&1 &
i=0
# Not to /dev/null: xbps-fetch puts a new file in place of what it is
# given, and root's /dev/null was a regular file from then on.
while ! /ref/xbps-fetch -o "$d/probe" "http://127.0.0.1:$port/repo/x86_64-repodata" >/dev/null 2>&1; do
	i=$((i + 1)); [ $i -lt 50 ] || exit 1
	sleep 0.1
done
rm -f "$d/probe"
echo "http://127.0.0.1:$port/repo" > url
echo "$d"
