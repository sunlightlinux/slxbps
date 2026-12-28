# http-answers.py PORT LOG: an HTTP server on the loopback that answers
# what the path asks it to, and writes to LOG, for every request, its
# first line and its headers in sorted order, the port left out.
#
#   /s/CODE          the status CODE, with a body and no Location
#   /r/CODE/WHERE    the status CODE with "Location: WHERE", WHERE
#                    given %-quoted; in it HERE is 127.0.0.1:PORT and
#                    NAMED is localhost:PORT
#   /loop/N          302 to /loop/N+1
#   /auth/...        401 without an Authorization header
#   anything else    200 and "data of PATH", or 304 to a request with
#                    If-Modified-Since
import http.server
import sys
import urllib.parse

port, log = int(sys.argv[1]), sys.argv[2]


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
