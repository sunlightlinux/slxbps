# http-headers.py PORT LOG [tls]: an HTTP server on the loopback that serves
# the current directory and writes to LOG, for every request, its first
# line and its headers in sorted order, the port left out of Host.
# What is below /private/ is the same files for a request with an
# Authorization header, and 401 for one without; /to/WHERE is a 302 to
# WHERE, which is given %-quoted. As a proxy it serves
# its own files for any host, and refuses CONNECT with 407. With "tls"
# it speaks HTTPS with server.pem, asks for a client certificate that
# client.pem is the authority of, and logs the name in it.
import http.server
import ssl
import sys
import urllib.parse

port, log = int(sys.argv[1]), sys.argv[2]
tls = len(sys.argv) > 3


class Handler(http.server.SimpleHTTPRequestHandler):
    def log_request_headers(self):
        with open(log, "a") as f:
            f.write("%s %s %s\n" % (self.command, self.path, self.request_version))
            for k, v in sorted(self.headers.items()):
                f.write("  %s: %s\n" % (k, v.replace(":%d" % port, ":PORT")))
            if tls and self.connection.getpeercert():
                f.write("  (certificate of %s)\n" % self.connection.getpeercert()["subject"][0][0][1])

    def do_GET(self):
        self.log_request_headers()
        if self.path.startswith("http://"):
            self.path = "/" + self.path.split("/", 3)[3]
        if self.path.startswith("/to/"):
            self.send_response(302)
            self.send_header("Location", urllib.parse.unquote(self.path[4:]))
            self.send_header("Content-Length", "0")
            self.end_headers()
            return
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



class Server(http.server.HTTPServer):
    def handle_error(self, *args):
        pass


server = Server(("127.0.0.1", port), Handler)
if tls:
    ctx = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    # A key that is too small for a client is served all the same.
    ctx.set_ciphers("DEFAULT:@SECLEVEL=0")
    ctx.load_cert_chain("server.pem")
    ctx.load_verify_locations("client.pem")
    ctx.verify_mode = ssl.CERT_OPTIONAL
    server.socket = ctx.wrap_socket(server.socket, server_side=True)
server.serve_forever()
