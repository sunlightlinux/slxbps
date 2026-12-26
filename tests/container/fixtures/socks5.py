# socks5.py DIR: a SOCKS 5 proxy on the loopback for the server whose
# URL is in DIR/url. Whatever name it is asked for it connects to that
# server, and writes to DIR/socks.log what it was asked; the names
# reply-N.invalid it answers with the status N, and at eof.invalid it
# hangs up. It takes a user and password when they are offered, and only
# "me:mine". Its port goes to DIR/socks when it is ready. DIR/deaf has a
# port where a connection is neither made nor refused.
import os
import re
import socket
import sys
import threading

d = sys.argv[1]
with open(d + "/url") as f:
    target = ("127.0.0.1", int(f.read().rsplit(":", 1)[1]))


def put(name, text):
    with open(d + "/" + name + ".new", "w") as f:
        f.write(text)
    os.rename(d + "/" + name + ".new", d + "/" + name)


def log(text):
    with open(d + "/socks.log", "a") as f:
        f.write(text + "\n")


def copy(a, b):
    try:
        while data := a.recv(65536):
            b.sendall(data)
        b.shutdown(socket.SHUT_WR)
    except OSError:
        pass


def serve(c):
    f = c.makefile("rb")
    methods = f.read(f.read(2)[1])
    log("methods %s" % list(methods))
    if 2 in methods:
        c.sendall(b"\5\2")
        user = f.read(f.read(2)[1]).decode()
        pwd = f.read(f.read(1)[0]).decode()
        log("user %s password %s" % (user, pwd))
        if (user, pwd) != ("me", "mine"):
            c.sendall(b"\1\1")
            return
        c.sendall(b"\1\0")
    else:
        c.sendall(b"\5\0")
    kind, n = f.read(5)[3:]
    host = f.read(n).decode()
    log("type %d %s:%d" % (kind, host, int.from_bytes(f.read(2), "big")))
    if host == "eof.invalid":
        return
    m = re.match(r"reply-(\d+)\.", host)
    c.sendall(bytes([5, int(m[1]) if m else 0, 0, 1, 0, 0, 0, 0, 0, 0]))
    if m:
        return
    with socket.create_connection(target) as out:
        t = threading.Thread(target=copy, args=(c, out))
        t.start()
        copy(out, c)
        t.join()


def run(c):
    with c:
        try:
            serve(c)
        except (OSError, IndexError, ValueError):
            pass


deaf = socket.socket()
deaf.bind(("127.0.0.1", 0))
deaf.listen(0)
full = []
for _ in range(8):
    s = socket.socket()
    s.setblocking(False)
    s.connect_ex(deaf.getsockname())
    full.append(s)
put("deaf", str(deaf.getsockname()[1]))

listener = socket.socket()
listener.bind(("127.0.0.1", 0))
listener.listen(16)
put("socks", str(listener.getsockname()[1]))
while True:
    threading.Thread(target=run, args=(listener.accept()[0],), daemon=True).start()
