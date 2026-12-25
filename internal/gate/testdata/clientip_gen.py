import json
import os
import sys
import tempfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
TMP = Path(tempfile.mkdtemp(prefix="tm-clientip-"))
(TMP / "dynamic.yml").write_text("http:\n  routers: {}\n")
os.environ.update(SETTINGS_PATH=str(TMP / "manager.yml"), CONFIG_PATHS=str(TMP / "dynamic.yml"),
                  BACKUP_DIR=str(TMP / "backups"), TRAEFIK_API_URL="http://traefik.invalid",
                  GIT_CONFIG_GLOBAL=str(TMP / "gitconfig"), SECRET_KEY="clientip-secret-key-0123456789abcdef")
os.environ.pop("TRUSTED_PROXIES", None)
os.environ.pop("TM_TRUSTED_PROXIES_DEFAULT", None)
sys.path.insert(0, str(ROOT / "contract" / "tools"))

import host_v1  # noqa: E402

V1 = host_v1.use()

import logging  # noqa: E402

logging.disable(logging.CRITICAL)

import core.monitor as monitor  # noqa: E402

monitor.start = lambda: False

import app as tm  # noqa: E402
from core import env  # noqa: E402

NARROW = "127.0.0.0/8,::1/128,172.16.0.0/12"
PEERS = ["127.0.0.1", "10.1.2.3", "203.0.113.9", "::1", "::ffff:10.0.0.5", "fe80::1%eth0", "2001:db8::7",
         "100.64.0.9", "192.168.1.1", "not-an-ip", ""]
XFFS = [None, "1.2.3.4%x", "1.2.3.4%", "fe80::1%eth0", "fe80::1%" + "a" * 100, "", "1.1.1.1", "1.1.1.1, 2.2.2.2", "1.1.1.1,2.2.2.2,3.3.3.3", " 1.1.1.1 ,  2.2.2.2 ", ",", "1.1.1.1,",
        ",2.2.2.2", "1.1.1.1,,2.2.2.2", '"1.1.1.1, 9.9.9.9", 2.2.2.2', '"unclosed, 2.2.2.2', '"a\\"b", 2.2.2.2',
        "x" * 40, "2001:db8::1, 1.1.1.1", "1.1.1.1;for=x", "\t1.1.1.1\t", '""', '"", 2.2.2.2', "1.1.1.1 , ",
        "[2001:db8::1]:443", "unknown", "1.1.1.1 , 2.2.2.2"]
SETTINGS = [("", "1"), ("", "2"), ("", "0"), ("", "-3"), ("", "x"), ("", "3"), ("*", "1"),
            ("203.0.113.0/24", "1"), ("203.0.113.9", "2"), ("10.0.0.0/8, ::1", "1"), ("garbage, 2001:db8::/32", "1"),
            ("10.0.0.0/33", "1"), ("  ", "1")]


def remote(peer, xff):
    seen = {}

    def inner(environ, start_response):
        seen["addr"] = environ.get("REMOTE_ADDR")
        start_response("200 OK", [])
        return [b""]

    environ = {"REMOTE_ADDR": peer, "wsgi.url_scheme": "http", "HTTP_HOST": "x"}
    if xff is not None:
        environ["HTTP_X_FORWARDED_FOR"] = xff
    fix = tm._TrustedProxyFix(inner, env.proxy_fix_hops())
    fix(environ, lambda *a: None)
    return seen["addr"]


cases = []
for mode in ("", "v1", "narrow", " narrow ", "other"):
    for trusted, hops in SETTINGS:
        if mode and (trusted.strip() or hops not in ("1", "2")):
            continue
        os.environ["TRUSTED_PROXIES"] = trusted.strip() or (NARROW if mode.strip() == "narrow" else "")
        os.environ["PROXY_FIX_HOPS"] = hops
        env.TRUSTED_PROXIES = env.trusted_proxies()
        for peer in PEERS:
            for xff in XFFS:
                cases.append({"mode": mode, "trusted": trusted, "hops": hops, "peer": peer, "xff": xff,
                              "remote": remote(peer, xff)})
text = json.dumps(cases, indent=0, ensure_ascii=False) + "\n"
target = HERE / "clientip.json"
if "--check" in sys.argv:
    if not target.exists() or target.read_text() != text:
        sys.exit(f"{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}")
    sys.exit(0)
target.write_text(text)
print(len(cases), "cases")
