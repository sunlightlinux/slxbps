# zstd-frame.py window|sized LOG MANTISSA | segment MIB: the tar archive of
# standard input, on standard output, in a zstd frame of raw blocks and
# of repeated bytes. "window" gives the window in the frame header, and
# "sized" the size of the content too;
# "segment" makes a frame of one segment of that size, the archive
# padded with zeros.
import struct
import sys

data = sys.stdin.buffer.read()
if sys.argv[1] == "window":
    header = bytes([0, (int(sys.argv[2]) - 10) << 3 | int(sys.argv[3])])
elif sys.argv[1] == "sized":
    header = bytes([0xc0, (int(sys.argv[2]) - 10) << 3 | int(sys.argv[3])]) + struct.pack("<Q", len(data))
else:
    data += bytes((int(sys.argv[2]) << 20) - len(data))
    header = b"\xe0" + struct.pack("<Q", len(data))
out = [b"\x28\xb5\x2f\xfd", header]
size = 128 << 10
for i in range(0, len(data), size):
    block = data[i:i + size]
    kind = 1 if block == block[:1] * len(block) else 0
    last = i + size >= len(data)
    out.append(struct.pack("<I", last | kind << 1 | len(block) << 3)[:3])
    out.append(block[:1] if kind else block)
sys.stdout.buffer.write(b"".join(out))
