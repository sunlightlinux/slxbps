#!/bin/sh
# http-cut.sh: start a server that answers every request with the first
# 100 of 1000 bytes and then closes the connection, and print its URL.
set -e
port=$(($(cat /tmp/txn-port 2>/dev/null || echo 18000) + 1))
echo $port > /tmp/txn-port
python3 - "$port" >/dev/null 2>&1 <<'EOF' &
import socket, sys, time
s = socket.socket()
s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
s.bind(("127.0.0.1", int(sys.argv[1])))
s.listen(5)
while True:
    c, _ = s.accept()
    if c.recv(4096):
        c.sendall(b"HTTP/1.1 200 OK\r\nContent-Length: 1000\r\n\r\n" + b"x" * 100)
        time.sleep(0.2)
    c.close()
EOF
n=0
while ! python3 -c "import socket, sys; socket.create_connection(('127.0.0.1', $port))" 2>/dev/null; do
	n=$((n + 1)); [ $n -lt 100 ] || exit 1
	sleep 0.1
done
echo "http://127.0.0.1:$port"
