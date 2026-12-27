#!/usr/bin/env python3
# pty-quit.py KEY COMMAND [ARG...]: run COMMAND on a terminal of its own,
# press KEY ("quit" is Ctrl-\, "intr" is Ctrl-C) at its first question
# ("[Y/n]" or "[y/N]"), and print what it wrote after that and how it
# ended.
import os, pty, resource, sys

resource.setrlimit(resource.RLIMIT_CORE, (0, 0))
pid, fd = pty.fork()
if pid == 0:
    os.execvp(sys.argv[2], sys.argv[2:])
out, asked = b"", None
while True:
    try:
        data = os.read(fd, 4096)
    except OSError:
        break
    if not data:
        break
    out += data
    if asked is None and (b"[Y/n]" in out or b"[y/N]" in out):
        asked = len(out)
        os.write(fd, {"quit": b"\x1c", "intr": b"\x03"}[sys.argv[1]])
status = os.waitpid(pid, 0)[1]
if asked is None:
    print("no question:", out)
else:
    print("then:", out[asked:])
print("signal", os.WTERMSIG(status)) if os.WIFSIGNALED(status) else print("status", os.WEXITSTATUS(status))
