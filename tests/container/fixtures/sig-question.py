#!/usr/bin/env python3
# sig-question.py SIGNAL default|ignored COMMAND [ARG...]: run COMMAND,
# started with the default action of SIGNAL or with it ignored, send it
# SIGNAL at its first question ("[Y/n]" or "[y/N]"), answer "n" if it is
# still there after a while, and print what it wrote after the question
# and how it ended.
import os, resource, signal, subprocess, sys, threading

resource.setrlimit(resource.RLIMIT_CORE, (0, 0))
sig = getattr(signal, sys.argv[1])
action = {"default": signal.SIG_DFL, "ignored": signal.SIG_IGN}[sys.argv[2]]
p = subprocess.Popen(sys.argv[3:], stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                     stderr=subprocess.STDOUT, preexec_fn=lambda: signal.signal(sig, action))
out, asked = b"", None
while True:
    data = os.read(p.stdout.fileno(), 4096)
    if not data:
        break
    out += data
    if asked is None and (b"[Y/n]" in out or b"[y/N]" in out):
        asked = len(out)
        p.send_signal(sig)

        def answer():
            try:
                p.wait(3)
            except subprocess.TimeoutExpired:
                os.write(p.stdin.fileno(), b"n\n")
        threading.Thread(target=answer).start()
status = p.wait()
print("no question:" if asked is None else "%s %s:" % (sys.argv[1], sys.argv[2]), out[asked or 0:][:60],
      "signal %d" % -status if status < 0 else "status %d" % status)
