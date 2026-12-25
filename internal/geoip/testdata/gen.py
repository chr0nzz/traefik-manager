import base64
import json
import os
import sys
import tempfile
from pathlib import Path

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
sys.path.insert(0, str(HERE))

import maxminddb  # noqa: E402
import mmdb  # noqa: E402

GOOD = mmdb.build()
IPS = ["8.8.8.8", "8.8.9.1", "1.1.1.1", "9.9.9.9", "9.9.9.8", "192.0.2.1", "192.0.2.200", "198.51.100.7", "203.0.113.1", "203.0.113.70", "203.0.113.130",
       "203.0.113.200", "2001:4860:4860::8888", "2001:4860:4860:0:0:0:0:8888", "2001:DB8::1", "2001:db8::", "::", "::1", "::8.8.8.8", "::ffff:8.8.8.8",
       "::ffff:808:808", "fe80::1%eth0", "2001:db8::1%x", "2001:db8::1%", "8.8.8", "08.8.8.8", "8.8.8.8 ", "8.8.8.8/24", "x", "", "134744072", "0x8.8.8.8",
       "256.1.1.1", "[2001:db8::1]", "8.8.8.8:53", "\u0668.8.8.8", "1.1.1.1\n", "2001:db8:::1", "12345::", "::ffff:8.8.8.8.8", "1:2:3:4:5:6:7:8:9"]
files = {
    "good": GOOD, "v4": mmdb.build(version=4), "r28": mmdb.build(record_size=28), "r32": mmdb.build(record_size=32), "city": mmdb.build(kind="DBIP-City-Lite"),
    "empty": b"", "text": b"hello\n", "marker-only": b"\xab\xcd\xefMaxMind.com", "no-node-count": mmdb.build(drop=("node_count",)),
    "no-type": mmdb.build(drop=("database_type",)), "cut-front": GOOD[200:], "cut-end": GOOD[:-20], "trailing": GOOD + b"x" * 1000,
    "marker-far": GOOD + b"\0" * (128 * 1024), "marker-edge": GOOD + b"\0" * (128 * 1024 - 400), "gzip-head": b"\x1f\x8b" + GOOD, "tiny": mmdb.build({"8.8.8.0/24": mmdb.country("US")}),
}


def find(reader, ip):
    try:
        rec = reader.get(ip) or {}
    except Exception:
        rec = {}
    country = rec.get("country") or {}
    cc = str(country.get("iso_code") or "").upper()
    name = ((country.get("names") or {}).get("en")) or cc
    return [cc, name] if cc else None


out = {}
for name, blob in files.items():
    with tempfile.NamedTemporaryFile(delete=False) as f:
        f.write(blob)
    try:
        reader = maxminddb.open_database(f.name)
    except Exception:
        out[name] = {"pad": len(blob) if name.startswith("marker-") else 0, "file": None if name.startswith("marker-") else base64.b64encode(blob).decode(), "opens": False}
        continue
    finally:
        os.unlink(f.name)
    keep = name.startswith("marker-")
    out[name] = {"pad": len(blob) if keep else 0, "file": None if keep else base64.b64encode(blob).decode(), "opens": True, "found": {ip: find(reader, ip) for ip in IPS}}
    reader.close()
text = json.dumps(out, indent=1, sort_keys=True) + "\n"
target = HERE / "databases.json"
if "--check" in sys.argv:
    sys.exit(0 if target.exists() and target.read_text() == text else f"{target.name} is out of date")
target.write_text(text)
print({k: v["opens"] for k, v in out.items()})
