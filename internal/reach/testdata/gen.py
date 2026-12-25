import ipaddress
import json
import random
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]

rng = random.Random(20261219)
addrs = set()
edges4 = ["0.0.0.0", "0.0.0.1", "127.0.0.1", "169.253.255.255", "169.254.0.0", "169.254.255.255", "169.255.0.0",
          "223.255.255.255", "224.0.0.0", "239.255.255.255", "240.0.0.0", "255.255.255.255", "10.0.0.1",
          "100.64.0.1", "192.168.1.1", "172.16.0.1", "198.18.0.1", "192.0.2.1", "203.0.113.9", "1.1.1.1"]
edges6 = ["::", "::1", "::2", "0:ff:ffff:ffff:ffff:ffff:ffff:ffff", "100::", "1ff:ffff::", "200::", "3ff::", "400::",
          "7ff::", "800::", "fff::", "1000::", "1fff::", "2000::", "2001:db8::1", "2002::1", "3fff::1", "4000::",
          "5fff::", "6000::", "8000::", "a000::", "c000::", "dfff::", "e000::", "efff::", "f000::", "f7ff::", "f800::",
          "fbff::", "fc00::1", "fdff::1", "fe00::", "fe7f::", "fe80::", "fe80::1", "febf::", "fec0::", "feff::",
          "ff00::", "ff02::1", "ffff::", "64:ff9b::a9fe:1", "::169.254.1.1", "::ffff:169.254.1.1", "::ffff:127.0.0.1",
          "::ffff:0.0.0.0", "::ffff:224.0.0.1", "::ffff:240.0.0.1", "::ffff:8.8.8.8", "::ffff:0:0", "2002:a9fe:101::1"]
addrs.update(edges4)
addrs.update(edges6)
for _ in range(3000):
    addrs.add(str(ipaddress.IPv4Address(rng.getrandbits(32))))
    addrs.add(str(ipaddress.IPv6Address(rng.getrandbits(128))))
    addrs.add(str(ipaddress.IPv6Address((rng.getrandbits(16) << 112) | rng.getrandbits(32))))
    addrs.add("::ffff:" + str(ipaddress.IPv4Address(rng.getrandbits(32))))
out = []
for a in sorted(addrs):
    ip = ipaddress.ip_address(a)
    out.append([a, bool(ip.is_link_local or ip.is_multicast or ip.is_reserved or ip.is_unspecified)])
text = json.dumps(out, separators=(",", ":")) + "\n"
target = HERE / "blocked.json"
if "--check" in sys.argv:
    if not target.exists() or target.read_text() != text:
        sys.exit(f"{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}")
    sys.exit(0)
target.write_text(text)
print(len(out), "addresses")
