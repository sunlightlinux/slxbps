#!/bin/sh
# http-headers.sh: start fixtures/http-headers.py in a new directory
# that has a file named "file", and print the directory. The URL of the
# directory is in its file "url", the requests go to its file "log".
set -e
d=$(mktemp -d)
cd "$d"
echo data > file
# A port of its own for every call: the servers are left running.
port=$(($(cat /tmp/txn-port 2>/dev/null || echo 18000) + 1))
echo $port > /tmp/txn-port
python3 /ct/fixtures/http-headers.py "$port" "$d/log" >/dev/null 2>&1 &
n=0
while ! /ref/xbps-fetch -o /dev/null "http://127.0.0.1:$port/file" >/dev/null 2>&1; do
    n=$((n + 1)); [ $n -lt 100 ] || exit 1
    sleep 0.1
done
: > log
echo "http://127.0.0.1:$port" > url
echo "$d"
