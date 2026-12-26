# http-headers.py PORT LOG: an HTTP server on the loopback that serves
# the current directory and writes to LOG, for every request, its first
# line and its headers in sorted order, the port left out of Host.
# What is below /private/ is the same files for a request with an
# Authorization header, and 401 for one without. As a proxy it serves
# its own files for any host, and refuses CONNECT with 407.
import http.server
import sys

port, log = int(sys.argv[1]), sys.argv[2]


class Handler(http.server.SimpleHTTPRequestHandler):
    def log_request_headers(self):
        with open(log, "a") as f:
            f.write("%s %s %s\n" % (self.command, self.path, self.request_version))
            for k, v in sorted(self.headers.items()):
                f.write("  %s: %s\n" % (k, v.replace(":%d" % port, ":PORT")))

    def do_GET(self):
        self.log_request_headers()
        if self.path.startswith("http://"):
            self.path = "/" + self.path.split("/", 3)[3]
        if self.path.startswith("/private/"):
            if "Authorization" not in self.headers:
                return self.send_error(401)
            self.path = self.path[len("/private"):]
        return super().do_GET()

    do_HEAD = do_GET

    def do_CONNECT(self):
        self.log_request_headers()
        self.send_error(407)

    def log_message(self, *args):
        pass


http.server.HTTPServer(("127.0.0.1", port), Handler).serve_forever()
