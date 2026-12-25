import json
import os
import sys
import tempfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
ROOT = HERE.parents[2]
TMP = Path(tempfile.mkdtemp(prefix="tm-host-"))
(TMP / "dynamic.yml").write_text("http:\n  routers: {}\n")
os.environ.update(SETTINGS_PATH=str(TMP / "manager.yml"), CONFIG_PATHS=str(TMP / "dynamic.yml"),
                  BACKUP_DIR=str(TMP / "backups"), TRAEFIK_API_URL="http://traefik.invalid",
                  GIT_CONFIG_GLOBAL=str(TMP / "gitconfig"), SECRET_KEY="hostname-secret-key0-0123456789abcdef")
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

from werkzeug.wrappers import Request  # noqa: E402

PEERS = ["127.0.0.1", "203.0.113.9", "::1", "not-an-ip"]
HOSTS = ["localhost", "localhost:5000", "TM.Example.com", "tm.example.com:443", "[::1]:5000", "[::1]", "a_b.test", "a b",
         "", "tm.example.com.", "\u00e4.test", "x:y:z", "[fe80::1%eth0]", "1.2.3.4:80", "host:", ":80", "-", "..",
         "[2001:db8::1]:x", "tm.example.com:99999999"]
XFHS = [None, "", "tm.proxy.test", "TM.Proxy.Test:8443", "evil.test, tm.proxy.test", "tm.proxy.test, evil.test",
        "tm.proxy.test/x", '"tm.proxy.test"', '"a, b", c.test', ",", "a.test,", ",b.test", " b.test ", "[::1]:5000",
        "a b", "\u00e4.test", '"unclosed, b.test', "x" * 300, 'tm.proxy.test, ""', '""']


def host(peer, h, xfh):
    seen = {}

    def inner(environ, start_response):
        seen["host"] = Request(environ).host.split(":")[0].lower()
        start_response("200 OK", [])
        return [b""]

    environ = {"REMOTE_ADDR": peer, "wsgi.url_scheme": "http", "SERVER_NAME": "srv", "SERVER_PORT": "5000"}
    if h is not None:
        environ["HTTP_HOST"] = h
    if xfh is not None:
        environ["HTTP_X_FORWARDED_HOST"] = xfh
    fix = tm._TrustedProxyFix(inner, env.proxy_fix_hops())
    fix(environ, lambda *a: None)
    return seen["host"]


cases = []
for trusted in ("", "*", "203.0.113.0/24"):
    os.environ["TRUSTED_PROXIES"] = trusted
    os.environ["PROXY_FIX_HOPS"] = "1"
    env.TRUSTED_PROXIES = env.trusted_proxies()
    for peer in PEERS:
        for h in HOSTS:
            for xfh in XFHS:
                cases.append({"trusted": trusted, "peer": peer, "host": h, "xfh": xfh, "name": host(peer, h, xfh)})
text = json.dumps(cases, indent=0, ensure_ascii=False) + "\n"
target = HERE / "host.json"
if "--check" in sys.argv:
    if not target.exists() or target.read_text() != text:
        sys.exit(f"{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}")
    sys.exit(0)
target.write_text(text)
print(len(cases), "cases")
