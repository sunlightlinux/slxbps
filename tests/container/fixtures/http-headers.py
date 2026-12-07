# http-headers.py PORT LOG: an HTTP server on the loopback that serves
# the current directory and writes to LOG, for every request, its first
# line and its headers in sorted order, the port left out of Host.
import http.server
import sys

port, log = int(sys.argv[1]), sys.argv[2]


class Handler(http.server.SimpleHTTPRequestHandler):
    def do_GET(self):
        with open(log, "a") as f:
            f.write("%s %s %s\n" % (self.command, self.path, self.request_version))
            for k, v in sorted(self.headers.items()):
                f.write("  %s: %s\n" % (k, v.replace(":%d" % port, ":PORT")))
        return super().do_GET()

    do_HEAD = do_GET

    def log_message(self, *args):
        pass


http.server.HTTPServer(("127.0.0.1", port), Handler).serve_forever()
