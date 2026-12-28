# http-answers.py PORT LOG: an HTTP server on the loopback that answers
# what the path asks it to, and writes to LOG, for every request, its
# first line and its headers in sorted order, the port left out.
#
#   /s/CODE          the status CODE, with a body and no Location
#   /r/CODE/WHERE    the status CODE with "Location: WHERE", WHERE
#                    given %-quoted; in it HERE is 127.0.0.1:PORT and
#                    NAMED is localhost:PORT
#   /loop/N          302 to /loop/N+1
#   /lm/WHEN         200 with "Last-Modified: WHEN", WHEN %-quoted; one
#                    such header for each part of WHEN that a "|" ends
#   /raw/NAME        the bytes of RAW[NAME], whatever they are, and the
#                    connection is closed
#   /reset           no answer: the connection is reset
#   /auth/...        401 without an Authorization header
#   anything else    200 and "data of PATH", or 304 to a request with
#                    If-Modified-Since
import http.server
import socket
import struct
import sys
import urllib.parse

port, log = int(sys.argv[1]), sys.argv[2]

BODY = b"0123456789" * 3
RAW = {
    # less than Content-Length says
    "short": b"HTTP/1.1 200 OK\r\nContent-Length: 40\r\n\r\n" + BODY,
    # a chunk that is not all there
    "chunkedcut": b"HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\na\r\n0123456789\r\n14\r\n0123",
    # a chunk length that is no number
    "chunkedbad": b"HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\n\r\na\r\n0123456789\r\nzz\r\n",
    # more than Content-Length says
    "long": b"HTTP/1.1 200 OK\r\nContent-Length: 20\r\n\r\n" + BODY,
    # the status line and nothing more
    "statusonly": b"HTTP/1.1 200 OK\r\n",
    # a length for a body that comes in chunks
    "lenchunk": b"HTTP/1.1 200 OK\r\nTransfer-Encoding: chunked\r\nContent-Length: 5\r\n\r\na\r\n0123456789\r\n0\r\n\r\n",
    "lenjunk": b"HTTP/1.1 200 OK\r\nContent-Length: 30x\r\n\r\n" + BODY,
    "lentwo": b"HTTP/1.1 200 OK\r\nContent-Length: 30\r\nContent-Length: 20\r\n\r\n" + BODY,
    "garbage": b"garbage\r\n\r\n",
    "nocolon": b"HTTP/1.1 200 OK\r\nContent-Length: 30\r\nBogus line\r\n\r\n" + BODY,
    "early": b"HTTP/1.1 103 Early Hints\r\n\r\nHTTP/1.1 200 OK\r\nContent-Length: 30\r\n\r\n" + BODY,
}


class Handler(http.server.BaseHTTPRequestHandler):
    protocol_version = "HTTP/1.1"

    def answer(self, code, location=None, body=b""):
        self.send_response(code)
        if location is not None:
            self.send_header("Location", location)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def do_GET(self):
        with open(log, "a") as f:
            f.write("%s %s\n" % (self.command, self.path))
            for k, v in sorted(self.headers.items()):
                if k != "User-Agent":
                    f.write("  %s: %s\n" % (k, v.replace(":%d" % port, ":PORT")))
        part = self.path.split("/", 3)
        if part[1] == "s":
            # 204 and 304 have no body, by their definition.
            code = int(part[2])
            return self.answer(code, body=b"" if code in (204, 304) else b"answer\n")
        if part[1] == "r":
            where = urllib.parse.unquote(part[3])
            where = where.replace("HERE", "127.0.0.1:%d" % port).replace("NAMED", "localhost:%d" % port)
            return self.answer(int(part[2]), where)
        if part[1] == "reset":
            self.connection.setsockopt(socket.SOL_SOCKET, socket.SO_LINGER, struct.pack("ii", 1, 0))
            self.close_connection = True
            # Closed here, before the server shuts it down in good order.
            self.rfile.close()
            self.wfile.close()
            self.connection.close()
            return
        if part[1] == "raw":
            self.wfile.write(RAW[part[2]])
            self.close_connection = True
            return
        if part[1] == "lm":
            self.send_response(200)
            for when in urllib.parse.unquote(part[2]).split("|"):
                self.send_header("Last-Modified", when)
            self.send_header("Content-Length", str(len(BODY)))
            self.end_headers()
            self.wfile.write(BODY)
            return
        if part[1] == "loop":
            return self.answer(302, "/loop/%d" % (int(part[2]) + 1))
        if part[1] == "auth" and "Authorization" not in self.headers:
            return self.answer(401)
        if "If-Modified-Since" in self.headers:
            return self.answer(304)
        self.answer(200, body=("data of %s\n" % self.path).encode())

    def log_message(self, *args):
        pass


class Server(http.server.ThreadingHTTPServer):
    def handle_error(self, *args):
        pass


Server(("127.0.0.1", port), Handler).serve_forever()
