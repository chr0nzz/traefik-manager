import json
import os
import socket
import sys
import tempfile
from pathlib import Path
from urllib.parse import urljoin

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
TMP = Path(tempfile.mkdtemp(prefix="tm-reach-"))
os.environ.update(SETTINGS_PATH=str(TMP / "manager.yml"), GIT_CONFIG_GLOBAL=str(TMP / "gitconfig"))
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()

from core import reachability as reach  # noqa: E402

DNS = {
    "idp.example.test": ["203.0.113.10"],
    "both.example.test": ["203.0.113.11", "2001:db8::11"],
    "meta.example.test": ["169.254.169.254"],
    "mixed.example.test": ["203.0.113.12", "169.254.1.1"],
    "six.example.test": ["2001:db8::12"],
    "loop6.example.test": ["::1"],
    "localhost": ["127.0.0.1", "::1"],
    "lan.example.test": ["10.0.0.5"],
    "multi.example.test": ["224.0.0.1"],
}


def fake_getaddrinfo(host, port, *args, **kwargs):
    if host in DNS:
        ips = DNS[host]
    else:
        try:
            socket.inet_pton(socket.AF_INET, host)
            ips = [host]
        except OSError:
            try:
                socket.inet_pton(socket.AF_INET6, host)
                ips = [host]
            except OSError:
                raise socket.gaierror(-2, "Name or service not known")
    return [(socket.AF_INET6 if ":" in ip else socket.AF_INET, socket.SOCK_STREAM, 6, "", (ip, 0)) for ip in ips]


socket.getaddrinfo = fake_getaddrinfo

SSRF = [
    ("https://idp.example.test/realm", False), ("http://idp.example.test:8080/x", False), ("https://both.example.test", False),
    ("https://meta.example.test/", False), ("https://mixed.example.test", False), ("https://six.example.test", False),
    ("https://loop6.example.test", False), ("http://localhost:5000", False), ("http://lan.example.test", False),
    ("http://multi.example.test", False), ("http://unknown.example.test", False), ("http://169.254.169.254/latest", False),
    ("http://127.0.0.1:8080", False), ("http://[::1]:8080", False), ("http://[2001:db8::1]/", False),
    ("http://0.0.0.0", False), ("http://240.0.0.1", False), ("http://10.0.0.1/a/b", False),
    ("https://IDP.example.test", True), ("http://0177.0.0.1", True), ("http://127.1", True), ("http://0x7f000001", True),
    ("http://idp.example.test%2f@169.254.169.254", True), ("http://user@idp.example.test", True),
    ("http://idp.example.test./", True), ("http://[::ffff:169.254.1.1]", True), ("http://[fe80::1%25eth0]", True),
    ("http://idp.example.test:0", True), ("http://idp.example.test:99999", True), ("http://idp.example.test/a b", True),
    ("http:///nohost", True), ("http://", True), ("ftp://idp.example.test", True), ("http://idp.example.test\\@169.254.169.254", True),
]
ssrf = [[u, reach.ssrf_ok(u), odd] for u, odd in SSRF]

BASES = ["https://idp.example.test/realm/.well-known/openid-configuration", "http://idp.example.test:8080/a/b"]
LOCS = [("https://other.example.test/x", False), ("/abs/path", False), ("rel/path", False), ("../up", False),
        ("../../../../top", False), ("./same", False), ("?q=1", False), ("/p?q=1&r=2", False), ("//lan.example.test/p", False),
        ("https://idp.example.test", False), ("http://idp.example.test:8080", False), ("/a%20b", False), ("#frag", True),
        ("/a b", True), ("\\\\evil", True), ("javascript:alert(1)", True), ("HTTPS://IDP.EXAMPLE.TEST/", True),
        ("https:other", True), ("", True), (" /lead", True), ("/x#y", True)]
joins = [[b, loc, urljoin(b, loc), odd] for b in BASES for loc, odd in LOCS]


class Resp:
    def __init__(self, status, location=None):
        self.status_code = status
        self.headers = {"Location": location} if location is not None else {}


def walk(start, script):
    seen = []

    def getter(target, **kwargs):
        seen.append(target)
        status, loc = script.get(target, (200, None))
        return Resp(status, loc)

    try:
        resp = reach.safe_get(start, getter=getter, timeout=5)
        return {"targets": seen, "status": resp.status_code}
    except reach.BlockedTarget as e:
        return {"targets": seen, "blocked": str(e.args[0])}


WALKS = [
    ("https://idp.example.test/r", {}),
    ("https://idp.example.test/r", {"https://idp.example.test/r": (302, "/r2")}),
    ("https://idp.example.test/r", {"https://idp.example.test/r": (301, "https://meta.example.test/x")}),
    ("https://idp.example.test/r", {"https://idp.example.test/r": (307, "ftp://idp.example.test/x")}),
    ("https://idp.example.test/r", {"https://idp.example.test/r": (308, "")}),
    ("https://idp.example.test/r", {"https://idp.example.test/r": (304, "/x")}),
    ("https://idp.example.test/r", {"https://idp.example.test/r": (303, "../a?b=1")}),
    ("https://idp.example.test/r", {"https://idp.example.test/r": (302, "//lan.example.test/p")}),
    ("https://idp.example.test/0", {f"https://idp.example.test/{i}": (302, f"/{i + 1}") for i in range(10)}),
    ("https://idp.example.test/0", {f"https://idp.example.test/{i}": (302, f"/{i + 1}") for i in range(5)}),
    ("https://idp.example.test/0", {f"https://idp.example.test/{i}": (302, f"/{i + 1}") for i in range(6)}),
    ("https://meta.example.test/", {}),
    ("ftp://x", {}),
    ("https://idp.example.test/r", {"https://idp.example.test/r": (302, "https://both.example.test")}),
]
walks = [{"start": s, "script": {k: list(v) for k, v in sc.items()}, **walk(s, sc)} for s, sc in WALKS]

text = json.dumps({"dns": DNS, "ssrf": ssrf, "joins": joins, "walks": walks}, indent=0) + "\n"
target = HERE / "walk.json"
if "--check" in sys.argv:
    if not target.exists() or target.read_text() != text:
        sys.exit(f"{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}")
    sys.exit(0)
target.write_text(text)
print(len(ssrf), len(joins), len(walks))
