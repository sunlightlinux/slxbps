#!/bin/sh
# http-answers.sh: start fixtures/http-answers.py and print a new
# directory to work in. The URL of the server is in its file "url",
# the requests go to its file "log".
set -e
d=$(mktemp -d)
cd "$d"
port=$(($(cat /tmp/txn-port 2>/dev/null || echo 18000) + 1))
echo $port > /tmp/txn-port
python3 /ct/fixtures/http-answers.py "$port" "$d/log" >/dev/null 2>&1 &
n=0
while ! python3 -c "import socket; socket.create_connection(('127.0.0.1', $port))" 2>/dev/null; do
	n=$((n + 1)); [ $n -lt 100 ] || exit 1
	sleep 0.1
done
echo "http://127.0.0.1:$port" > url
echo "$d"
