#!/usr/bin/python3
# fixture.py DIR — what inside.sh measures on:
#
#   DIR/index/x86_64-repodata  an index of 8000 packages, near the size
#                              of a distribution's, without the packages
#   DIR/files/pNNNN/           the files of 300 packages, 8500 in all,
#                              most of them small
#
# Everything is made up from the numbers of the packages: each run
# measures the same.
import io
import os
import plistlib
import sys
import tarfile

top = sys.argv[1]
N = 8000

index = {}
for i in range(N):
    name = "pkg%05d" % i
    # Two packages that much of the index needs, and a few below it: the
    # dependencies lead down, without a cycle.
    deps = ["pkg00000>=1.0_1", "pkg00001>=0"][: min(i, 2)]
    deps += ["pkg%05d>=1.0_1" % (i // k) for k in (2, 3, 5) if 1 < i // k < i]
    d = {
        "architecture": "x86_64",
        "build-date": "2026-12-20 10:00 UTC",
        "filename-sha256": "%064x" % i,
        "filename-size": i * 1000 + 1,
        "homepage": "https://example.org/" + name,
        "installed_size": i * 4000 + 1,
        "license": "GPL-2.0-or-later, MIT",
        "maintainer": "Some One <someone@example.org>",
        "pkgver": name + "-1.0_1",
        "short_desc": "A package & what it is for, number %d" % i,
        "source-revisions": name + ":0123456789",
        "shlib-provides": ["lib%s.so.1" % name],
        "shlib-requires": ["libpkg%05d.so.1" % (i // 2)],
    }
    if deps:
        d["run_depends"] = deps
    if i % 4 == 3:
        d["provides"] = ["cmd:tool%05d-1.0_1" % i, "virtual%05d-1.0_1" % i]
    index[name] = d

os.makedirs(top + "/index")
with tarfile.open(top + "/index/x86_64-repodata", "w:gz") as tar:
    for member, data in (
        ("index.plist", plistlib.dumps(index)),
        ("index-meta.plist", b""),
        ("stage.plist", b""),
    ):
        t = tarfile.TarInfo(member)
        t.size = len(data)
        tar.addfile(t, io.BytesIO(data))

for i in range(300):
    name = "p%04d" % i
    for j in range((5, 12, 20, 40, 65)[i % 5]):
        sub = ("usr/bin", "usr/lib/" + name, "usr/share/doc/" + name)[j % 3]
        os.makedirs("%s/files/%s/%s" % (top, name, sub), exist_ok=True)
        with open("%s/files/%s/%s/%s-%d" % (top, name, sub, name, j), "w") as f:
            f.write(("%s %d %d\n" % (name, i, j)) * (1 + i * j % 400))
