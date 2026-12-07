# repodata-show.py FILE... - what is in a repository data archive (or
# any archive the tools write): the first bytes, which say how it is
# compressed, the checksum of the tar stream inside, and every member
# with its header fields and its contents. lz4 is not opened: Python
# has no reader for it.
import bz2, gzip, hashlib, io, lzma, sys, tarfile

for name in sys.argv[1:]:
    raw = open(name, "rb").read()
    print("magic", raw[:4].hex())
    if raw[:4] == b"\x28\xb5\x2f\xfd":
        from compression import zstd
        tar = zstd.decompress(raw)
    elif raw[:2] == b"\x1f\x8b":
        tar = gzip.decompress(raw)
    elif raw[:3] == b"BZh":
        tar = bz2.decompress(raw)
    elif raw[:6] == b"\xfd7zXZ\x00":
        tar = lzma.decompress(raw)
    elif raw[:4] == b"\x04\x22\x4d\x18":
        continue
    else:
        tar = raw
    print("tar", len(tar), hashlib.sha256(tar).hexdigest())
    with tarfile.open(fileobj=io.BytesIO(tar)) as t:
        for m in t:
            print("member", m.name, oct(m.mode), m.uid, m.gid, m.uname, m.gname, m.size, m.mtime, m.type)
            sys.stdout.write(t.extractfile(m).read().decode("utf-8", "replace"))
