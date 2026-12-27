#!/usr/bin/env python3
# pty-phrase.py KEYS[,KEYS...] COMMAND [ARG...]: run COMMAND on a terminal
# of its own and type KEYS at its questions for a passphrase, one at each:
# a line, "intr" (Ctrl-C), "quit" (Ctrl-\) or "susp" (Ctrl-Z). With "bg"
# the command is a background job of the terminal, and nothing is typed.
# Print what it wrote, how it ended, and whether the terminal has its
# echo.
import os, pty, resource, signal, sys, termios, time

resource.setrlimit(resource.RLIMIT_CORE, (0, 0))
keys = sys.argv[1].split(",")
pid, fd = pty.fork()
if pid == 0:
    if keys != ["bg"]:
        os.execvp(sys.argv[2], sys.argv[2:])
    job = os.fork()
    if job == 0:
        os.setpgid(0, 0)
        os.execvp(sys.argv[2], sys.argv[2:])
    status = os.waitpid(job, os.WUNTRACED)[1]
    if os.WIFSTOPPED(status):
        os.write(1, b"stopped by %d" % os.WSTOPSIG(status))
        os.kill(job, signal.SIGKILL)
        os.waitpid(job, 0)
        os._exit(0)
    os._exit(os.waitstatus_to_exitcode(status) & 255)


def echo():
    return bool(termios.tcgetattr(fd)[3] & termios.ECHO)


signal.alarm(20)
out, asked = b"", 0
while True:
    try:
        data = os.read(fd, 4096)
    except OSError:
        break
    if not data:
        break
    out += data
    if keys != ["bg"] and out.count(b"phrase:") > asked and asked < len(keys):
        # The echo is taken off after the question is written.
        for _ in range(200):
            if not echo():
                break
            time.sleep(0.01)
        os.write(fd, {"intr": b"\x03", "quit": b"\x1c", "susp": b"\x1a"}.get(keys[asked], keys[asked].encode() + b"\n"))
        asked += 1
status = os.waitpid(pid, 0)[1]
print(out.decode().replace("\r\n", "\n"))
print("signal %d" % os.WTERMSIG(status) if os.WIFSIGNALED(status) else "status %d" % os.WEXITSTATUS(status), "echo", echo())
