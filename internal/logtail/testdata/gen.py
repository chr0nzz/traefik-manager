import base64
import gzip
import hashlib
import io
import json
import os
import random
import sys
import tempfile
from pathlib import Path

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()

from core import log_tail  # noqa: E402

rnd = random.Random(20261223)
LINE = b'10.0.0.1 - - [22/Dec/2026:10:00:00 +0000] "GET /%d HTTP/1.1" 200 5 "-" "-" 1 "a@file" "http://b" 1ms\n'
CHUNK = log_tail.READ_CHUNK
BAD = [b"\xff", b"\xc3", b"\xc3\x28", b"\xe2\x82", b"\xe2\x82\xac", b"\xe2\x28\xa1", b"\xf0\x9f\x98", b"\xf0\x9f\x98\x80", b"\xed\xa0\x80", b"\xf5\x80\x80\x80",
       b"\xc0\x80", b"\xe0\x80\x80", b"\xf4\x90\x80\x80", b"\x80\x80", b"\xf0\x80\x80\x80", b"\xe1\x80\xc3", b"\xf1\x80\x80\xe1\x80"]
files = {
    "empty": b"", "newline": b"\n", "blank": b" \t\r\n\x0b\x0c\n   \n", "one": b"one", "one-nl": b"one\n", "crlf": b"a\r\nb\r\n\r\nc", "spaces": b"  left  \n\tboth\t \n",
    "nel": "a\u0085\nb\u2028\nc\u00a0 \n\u3000\nd\x1c\n".encode(), "hostile": b'</script><img src=x>\n\x1b[31mred\x1b[0m\n\x00nul\x07\n"q\\"\n\x7f\n',
    "bad-utf8": b"\n".join(b"a" + b + b"z" + b for b in BAD), "bad-end": b"\n".join(BAD), "wide": "\u00fc\u20ac\U0001f600\n".encode() * 5,
    "log": b"".join(LINE % i for i in range(3000)), "log-open": b"".join(LINE % i for i in range(1500))[:-7],
    "long-line": b"a\n" + b"x" * (3 * CHUNK + 5) + b"\nb\n", "long-first": b"x" * (2 * CHUNK) + b"\nb", "long-last": b"a\n" + b"y" * (2 * CHUNK + 1),
}
for d in (-2, -1, 0, 1, 2):
    files[f"edge{d}"] = b"a" * 100 + b"\n" + b"b" * (CHUNK - 1 + d) + b"\n"
    files[f"edge-open{d}"] = b"c\n" + b"d" * (CHUNK + d)
    files[f"split{d}"] = b"x" * 50 + "\u20ac\n".encode() + b"y" * (CHUNK - 3 + d)
for i in range(60):
    parts = [rnd.choice(BAD + [b"\n", b"\n", b"abc", b" ", b"\r\n", b'"', b"\xc3\xa9"]) for _ in range(rnd.randrange(1, 60))]
    files[f"random{i}"] = b"".join(parts)
for i in range(12):
    files[f"mixed{i}"] = b"".join(bytes(rnd.choice(b"ab \xc3") for _ in range(rnd.randrange(0, 9000))) + b"\n" for _ in range(rnd.randrange(5, 40)))

out = []
blobs = {}
for name, blob in files.items():
    fd, path = tempfile.mkstemp()
    os.write(fd, blob)
    os.close(fd)
    blobs[name] = base64.b64encode(blob).decode()
    size = len(blob)
    for limit in (0, 1, 2, 3, 50, 1000, 50000):
        for most in (log_tail.MAX_BYTES, 0, 1, 10, 57, 1000, CHUNK, 2 * CHUNK) if size < 5000 or limit in (3, 50000) else (log_tail.MAX_BYTES,):
            lines = log_tail.tail_lines(path, limit, most)
            digest = hashlib.sha256("\n".join(lines).encode()).hexdigest()
            out.append([name, limit, most, len(lines), digest])
    os.unlink(path)
blob = json.dumps({"files": blobs, "cases": out}, sort_keys=True).encode() + b"\n"
target = HERE / "tail.json.gz"
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.relative_to(ROOT)} is out of date")
    sys.exit(0)
buf = io.BytesIO()
with gzip.GzipFile(fileobj=buf, mode="wb", mtime=0, filename="") as gz:
    gz.write(blob)
target.write_bytes(buf.getvalue())
print(len(files), "files,", len(out), "cases")
