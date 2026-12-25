import gzip
import json
import random
import sys
import unicodedata
from pathlib import Path

HERE = Path(__file__).resolve().parent
TABLE = HERE.parent / "pyprintable.go"
DATA = HERE / "printable.json.gz"

if unicodedata.unidata_version != "14.0.0":
    sys.exit(f"needs Python 3.11 (Unicode 14.0.0, like the v1 image), got {unicodedata.unidata_version}")

ranges = []
start = None
for cp in range(0x80, 0x110000):
    printable = 0xD800 <= cp <= 0xDFFF or chr(cp).isprintable()
    if not printable and start is None:
        start = cp
    if printable and start is not None:
        ranges.append((start, cp - 1))
        start = None
if start is not None:
    ranges.append((start, 0x10FFFF))

lines = ["package settings", "", "var pyNonPrintable = [][2]rune{"]
row = []
for a, b in ranges:
    row.append("{0x%X, 0x%X}" % (a, b))
    if len(row) == 6:
        lines.append("\t" + ", ".join(row) + ",")
        row = []
if row:
    lines.append("\t" + ", ".join(row) + ",")
lines.append("}")
table = "\n".join(lines) + "\n"

bits = bytearray(0x110000 // 8)
for cp in range(0x110000):
    if 0xD800 <= cp <= 0xDFFF or not chr(cp).isprintable():
        bits[cp // 8] |= 1 << (cp % 8)

rnd = random.Random(11)
pool = [chr(c) for c in range(0, 0x80)] + ["'", '"', "\\", "\u0085", "\u00a0", "\u00ad", "\u2028", "\u2029", "\ufeff", "\u200b",
                                           "\u3000", "\ue000", "\U000f0000", "\U0010ffff", "\U0001f600", "\u0378", "\U000e0001",
                                           "\u061c", "\u00e9", "\uffff", "\ufffe", "\U0001fbca", "\u0890", "\u2bff"]
samples = ["", "'", '"', "'\"", "a'b", 'a"b', "\\", "\u2028", "\ufeff", "a\u0085b", "\x7f\x80\x9f\xa0\xad", "\U000e007f\U0010fffd"]
while len(samples) < 4000:
    samples.append("".join(rnd.choice(pool) for _ in range(rnd.randint(1, 8))))
vectors = [[s, repr(s)] for s in samples]

blob = json.dumps({"unicode": unicodedata.unidata_version, "bits": gzip.compress(bytes(bits), mtime=0).hex(),
                   "vectors": vectors}, ensure_ascii=True, separators=(",", ":")).encode() + b"\n"
if "--check" in sys.argv:
    bad = []
    if not TABLE.exists() or TABLE.read_text() != table:
        bad.append(TABLE.name)
    if not DATA.exists() or gzip.decompress(DATA.read_bytes()) != blob:
        bad.append(DATA.name)
    if bad:
        sys.exit(", ".join(bad) + " out of date")
    print(f"{TABLE.name}, {DATA.name}: {len(ranges)} ranges, {len(vectors)} vectors, up to date")
else:
    TABLE.write_text(table)
    DATA.write_bytes(gzip.compress(blob, mtime=0))
    print(f"wrote {len(ranges)} ranges to {TABLE.name} and {len(vectors)} vectors to {DATA.name}")
