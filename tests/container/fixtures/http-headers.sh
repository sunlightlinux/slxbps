#!/bin/sh
# http-headers.sh [tls]: start fixtures/http-headers.py in a new directory
# that has a file named "file", and print the directory. The URL of the
# directory is in its file "url", the requests go to its file "log".
# With "tls" it is an https one, and there are self-signed certificates
# with their keys: server.pem, of 127.0.0.1, also as hashed/HASH.0, and
# client.pem, also apart in client.crt and client.key.
set -e
d=$(mktemp -d)
cd "$d"
echo data > file
scheme=http
if [ "$1" = tls ]; then
	scheme=https
	for n in server client; do
		openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -days 30 \
			-subj "/CN=$n" -addext subjectAltName=IP:127.0.0.1 -keyout $n.key -out $n.crt 2>/dev/null
		cat $n.crt $n.key > $n.pem
	done
	mkdir hashed
	cp server.crt "hashed/$(openssl x509 -noout -hash -in server.crt).0"
	export SSL_CA_CERT_FILE="$d/server.crt"
fi
# A port of its own for every call: the servers are left running.
port=$(($(cat /tmp/txn-port 2>/dev/null || echo 18000) + 1))
echo $port > /tmp/txn-port
python3 /ct/fixtures/http-headers.py "$port" "$d/log" $1 >/dev/null 2>&1 &
n=0
while ! /ref/xbps-fetch -o /dev/null "$scheme://127.0.0.1:$port/file" >/dev/null 2>&1; do
    n=$((n + 1)); [ $n -lt 100 ] || exit 1
    sleep 0.1
done
: > log
echo "$scheme://127.0.0.1:$port" > url
echo "$d"
