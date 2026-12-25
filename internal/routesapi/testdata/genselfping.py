import gzip
import io
import json
import os
import shutil
import socket
import sys
import threading
import types
from pathlib import Path
from urllib.parse import quote

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
os.environ["TM_VIEWS_PREFIX"] = "tm-selfping-"
os.environ["TM_VIEWS_SECRET_KEY"] = "selfping-corpus-secret-key-0123456789abcd"
sys.path.insert(0, str(HERE.parents[1] / "viewtest"))
sys.path.insert(0, str(HERE.parents[1] / "routes" / "testdata"))

import harness  # noqa: E402
from harness import BASE, CALLERS, CFG, CSRF, NOW, OTP_KEY, OUTBOUND, ROOT, SETTINGS, TMP, V1, run  # noqa: E402

import requests  # noqa: E402
from requests.structures import CaseInsensitiveDict  # noqa: E402
from urllib3.exceptions import ProtocolError  # noqa: E402
import http.client  # noqa: E402

import shapes  # noqa: E402
from core import config as cfg_mod  # noqa: E402
from core import env as env_mod  # noqa: E402
from core import reachability as reach_mod  # noqa: E402

C = str(CFG)
ENV_SRC = (V1 / "core" / "env.py").read_text()
ENV_BLOCK = ENV_SRC[ENV_SRC.index("_config_dir = os.environ.get('CONFIG_DIR', '').strip()"):
                    ENV_SRC.index("MULTI_CONFIG = len(CONFIG_PATHS) > 1") + len("MULTI_CONFIG = len(CONFIG_PATHS) > 1")]
env_mod.BACKUP_DIR = str(CFG / "backups")
os.umask(0o022)
TREE = []
_orig_reset = harness.reset


def _clear(path):
    for p in path.iterdir():
        if p.name in (".secret_key", ".otp_key"):
            continue
        if p.is_symlink() or p.is_file():
            p.unlink()
        else:
            for sub in p.rglob("*"):
                if not sub.is_symlink():
                    os.chmod(sub, 0o755 if sub.is_dir() else 0o644)
            os.chmod(p, 0o755)
            shutil.rmtree(p)


CLOCK = {"n": 0}
CLOCK_LOCK = threading.Lock()


def _monotonic():
    with CLOCK_LOCK:
        x = float(CLOCK["n"])
        CLOCK["n"] += 1
    return 1000 + 0.0137 * x + 0.001 * x * x


reach_mod.time = types.SimpleNamespace(monotonic=_monotonic)


def _reset(spec, rates=None):
    _clear(CFG)
    _orig_reset(spec, rates)
    for e in TREE:
        p = CFG / e["path"]
        p.parent.mkdir(parents=True, exist_ok=True)
        if e.get("dir"):
            p.mkdir(parents=True, exist_ok=True)
        elif e.get("link") is not None:
            os.symlink(e["link"].replace("<CFG>", C), p)
        elif "file" in e:
            if p.is_symlink() or p.exists():
                p.unlink()
            p.write_text(e["file"])
    for e in reversed(TREE):
        if e.get("mode"):
            os.chmod(CFG / e["path"], e["mode"])
    exec(ENV_BLOCK, env_mod.__dict__)
    harness.tm.ACTIVE_CONFIG_DIR = env_mod.ACTIVE_CONFIG_DIR
    env_mod._config_scan_at = 0.0
    env_mod._config_scan_mtime = 0
    cfg_mod.forget_parse()
    CLOCK["n"] = 0


harness.reset = _reset

DNS = {
    "app.test": ["203.0.113.10"], "lan.test": ["10.0.0.5"], "meta.test": ["169.254.169.254"],
    "mixed.test": ["203.0.113.11", "169.254.169.254"], "v6.test": ["2001:db8::1"], "v6ll.test": ["fe80::1"],
    "mapped.test": ["::ffff:169.254.169.254"], "loop.test": ["127.0.0.1"], "zero.test": ["0.0.0.0"],
    "mc.test": ["224.0.0.1"], "res.test": ["240.0.0.1"], "bcast.test": ["255.255.255.255"], "auth.test": ["203.0.113.20"],
    "backend.test": ["10.0.0.6"], "s1.test": ["10.0.1.1"], "s2.test": ["10.0.1.2"], "s3.test": ["10.0.1.3"],
    "s4.test": ["10.0.1.4"], "s5.test": ["10.0.1.5"], "s6.test": ["10.0.1.6"], "s7.test": ["10.0.1.7"],
    "localhost": ["127.0.0.1"], "tm.example.com": ["203.0.113.40"], "tm.proxy.test": ["203.0.113.41"],
    "cgnat.test": ["100.64.0.1"], "v6loop.test": ["::1"], "traefik": ["203.0.113.31"], "nat64.test": ["64:ff9b::a9fe:a9fe"],
    "site6.test": ["fec0::1"], "ula.test": ["fd00::1"],
}
_real_gai = socket.getaddrinfo


def _fake_gai(host, port, *args, **kwargs):
    if host in DNS:
        ips = DNS[host]
    else:
        try:
            socket.inet_pton(socket.AF_INET6 if ":" in host else socket.AF_INET, host)
            ips = [host]
        except OSError:
            try:
                ips = [socket.inet_ntoa(socket.inet_aton(host))]
            except OSError:
                raise socket.gaierror(-2, "Name or service not known")
    return [(socket.AF_INET6 if ":" in ip else socket.AF_INET, socket.SOCK_STREAM, 6, "", (ip, 0)) for ip in ips]


socket.getaddrinfo = _fake_gai

SENT_HEADERS = ("Content-Type", "Authorization", "X-Title", "X-Priority", "X-Tags", "X-Api-Key")
RAISE = {
    "refused": lambda: requests.exceptions.ConnectionError(ConnectionRefusedError(111, "Connection refused")),
    "reset": lambda: requests.exceptions.ConnectionError(ConnectionResetError(104, "Connection reset by peer")),
    "closed": lambda: requests.exceptions.ConnectionError(ProtocolError(
        "Connection aborted.", http.client.RemoteDisconnected("Remote end closed connection without response"))),
    "no_route": lambda: requests.exceptions.ConnectionError(OSError(113, "No route to host")),
    "network": lambda: requests.exceptions.ConnectionError(OSError(101, "Network is unreachable")),
    "timeout": lambda: requests.exceptions.ConnectTimeout("timed out"),
    "read_timeout": lambda: requests.exceptions.ReadTimeout("Read timed out."),
    "dns": lambda: requests.exceptions.ConnectionError(socket.gaierror(-2, "Name or service not known")),
}


def _fake_send(self, request, **kw):
    verify = kw.get("verify", True)
    body = request.body.decode() if isinstance(request.body, bytes) else request.body
    OUTBOUND["sent"].append({"method": request.method, "url": request.url, "body": body,
                             "headers": {k: request.headers[k] for k in SENT_HEADERS if k in request.headers},
                             "verify": verify is not False, "timeout": kw.get("timeout")})
    script = OUTBOUND["script"]
    spec = script.get(request.method + " " + request.url, script.get(request.url))
    if spec and spec.get("raise"):
        maker = RAISE.get(spec["raise"])
        raise maker() if maker else requests.exceptions.ConnectionError(spec["raise"])
    r = requests.Response()
    r.url, r.request = request.url, request
    if spec is None:
        r.status_code, r.reason, r._content, r.headers = 404, "Not Found", b"", CaseInsensitiveDict()
    else:
        r.status_code, r.reason = spec["status"], spec.get("reason", "OK")
        r.headers = CaseInsensitiveDict(spec.get("headers", {}))
        r._content = spec.get("body", "").encode()
    r.raw = io.BytesIO(r._content)
    r.encoding = requests.utils.get_encoding_from_headers(r.headers)
    return r


requests.sessions.Session.send = _fake_send
for k in ("REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE", "HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy", "ALL_PROXY",
          "CONFIG_DIR", "CONFIG_PATH", "BACKUP_KEEP_COUNT", "TRAEFIK_INSECURE_SKIP_VERIFY"):
    os.environ.pop(k, None)

CALLERS["german"] = ("auth", {"X-CSRF-Token": CSRF, "Accept-Language": "de"})
CALLERS["xfh"] = ("auth", {"X-CSRF-Token": CSRF, "X-Forwarded-Host": "tm.proxy.test"})
CALLERS["xfh-port"] = ("auth", {"X-CSRF-Token": CSRF, "X-Forwarded-Host": "TM.Proxy.Test:8443"})
CALLERS["xfh-list"] = ("auth", {"X-CSRF-Token": CSRF, "X-Forwarded-Host": "evil.test, tm.proxy.test"})
CALLERS["xfh-first"] = ("auth", {"X-CSRF-Token": CSRF, "X-Forwarded-Host": "tm.proxy.test, evil.test"})
CALLERS["xfh-bad"] = ("auth", {"X-CSRF-Token": CSRF, "X-Forwarded-Host": "tm.proxy.test/x"})
CALLERS["xfh-quoted"] = ("auth", {"X-CSRF-Token": CSRF, "X-Forwarded-Host": '"tm.proxy.test"'})
CALLERS["xfh-empty"] = ("auth", {"X-CSRF-Token": CSRF, "X-Forwarded-Host": ""})
CALLERS["xfh-meta"] = ("auth", {"X-CSRF-Token": CSRF, "X-Forwarded-Host": "meta.test"})
CALLERS["xfh-v6"] = ("auth", {"X-CSRF-Token": CSRF, "X-Forwarded-Host": "[::1]:5000"})


def snapshot():
    out = {}
    for root, dirs, files in os.walk(CFG):
        rel = os.path.relpath(root, CFG)
        parts = [] if rel == "." else rel.split(os.sep)
        if parts and parts[0] == ".locks":
            continue
        for d in dirs:
            p = os.path.join(root, d)
            key = "/".join(parts + [d])
            if key == ".locks":
                continue
            if os.path.islink(p):
                out[key] = "link:" + os.readlink(p).replace(C, "<CFG>")
                continue
            out[key + "/"] = "dir:%o" % (os.lstat(p).st_mode & 0o777)
        for f in files:
            p = os.path.join(root, f)
            key = "/".join(parts + [f])
            if (not parts and f in SKIP) or f.endswith(".lock"):
                continue
            st = os.lstat(p)
            if os.path.islink(p):
                out[key] = "link:" + os.readlink(p).replace(C, "<CFG>")
                continue
            try:
                data = open(p, "rb").read().decode("utf-8", "replace")
            except OSError:
                data = "<unreadable>"
            out[key] = "%o:" % (st.st_mode & 0o777) + data.replace(C, "<CFG>")
    return out


SKIP = {".secret_key", ".otp_key", "notifications.yml", ".rate_limits.json", "manager.yml"}


def _restore_modes():
    for root, dirs, files in os.walk(CFG):
        for d in dirs:
            p = os.path.join(root, d)
            if not os.path.islink(p):
                os.chmod(p, 0o755)


SETTINGS.clear()
LAYOUT_ENV = {
    "single": {"CONFIG_PATHS": "<CFG>/dynamic.yml"},
    "multi": {"CONFIG_PATHS": "<CFG>/dynamic.yml,<CFG>/b.yml"},
    "dir": {"CONFIG_DIR": "<CFG>/tree"},
}
TS = BASE + "traefik_api_url: http://traefik:8080\n"


def setting(extra, layout="single", full=None):
    text = full if full is not None else TS + extra
    for name, v in SETTINGS.items():
        if v["yaml"] == text and v["layout"] == layout:
            return name
    name = f"s{len(SETTINGS)}@{layout}"
    env = {k: v.replace("<CFG>", C) for k, v in LAYOUT_ENV[layout].items()}
    SETTINGS[name] = {"yaml": text, "env": env, "layout": layout}
    return name


cases = []


def run_case(name, tree, setting_name, caller, method, path, body=None, ctype=None, script=None, record_tree=True):
    TREE[:] = list(tree)
    OUTBOUND["script"] = script or {}
    OUTBOUND["sent"] = []
    try:
        c = run(setting_name, caller, (name, method, path, body, ctype))
        after = snapshot() if record_tree else None
    finally:
        _restore_modes()
    c["tree"] = [dict(e) for e in TREE]
    if after is not None:
        c["after_tree"] = after
    c["cfg"] = True
    c["resp_body"] = c["resp_body"].replace(C, "<CFG>")
    c["logs"] = [[lvl, msg.replace(C, "<CFG>")] for lvl, msg in c["logs"]]
    c["sent_any_order"] = "servers=" in path
    if c["sent_any_order"]:
        c["sent"] = sorted(c["sent"], key=lambda s: s["url"])
    cases.append(c)
    return c


def q(**kw):
    parts = []
    for k, v in kw.items():
        for item in (v if isinstance(v, list) else [v]):
            parts.append(f"{k}={quote(item, safe='')}")
    return "/api/ping?" + "&".join(parts)


def ans(status, location=None, reason="OK"):
    out = {"status": status, "reason": reason}
    if location is not None:
        out["headers"] = {"Location": location}
    return out


def head(url, spec):
    return {"HEAD " + url: spec}


def get(url, spec):
    return {"GET " + url: spec}


def raise_(kind):
    return {"raise": kind}


APP = "https://app.test/"
BACK = "http://backend.test:8080/"
ping_plain = setting("")
ping_self = setting("self_route: {domain: ' TM.Example.com ', service_url: 'http://tm:5000', router_name: tm, entry_point: web}\n")
ping_self_odd = setting("self_route: [1]\n")
ping_self_uni = setting("self_route: {domain: 'tm.ex\u00e4mple.com'}\n")
ping_self_kelvin = setting("self_route: {domain: 'tm.example.\u212aom'}\n")
ping_unreadable = setting("x: [\n")
ping_tree = [{"path": "dynamic.yml", "file": "http:\n  routers: {}\n"}]


def ping(name, path, script=None, settings=(None,), callers=("session",)):
    for st in settings:
        for caller in callers:
            run_case(f"ping-{name}", ping_tree, st or ping_plain, caller, "GET", path, script=script, record_tree=False)


ping("no-url", "/api/ping", callers=("session", "key", "anon", "badkey", "german"))
ping("empty", "/api/ping?url=")
ping("spaces", "/api/ping?url=%20%20")
ping("ftp", q(url="ftp://app.test/"))
ping("upper-scheme", q(url="HTTP://app.test/"))
ping("no-scheme", q(url="app.test"))
ping("javascript", q(url="javascript:alert(1)"))
ping("ok", q(url="https://app.test"), head(APP, ans(200)), callers=("session", "key", "anon", "badkey", "german"))
ping("ok-strip", "/api/ping?url=%20https://app.test%20%0A", head(APP, ans(200)))
ping("ok-plus", "/api/ping?url=+https://app.test+", head(APP, ans(200)))
ping("ok-path", q(url="https://app.test/a/b"), head("https://app.test/a/b", ans(200)))
ping("ok-port", q(url="http://app.test:8080"), head("http://app.test:8080/", ans(200)))
for host in ("meta.test", "mixed.test", "v6ll.test", "mapped.test", "zero.test", "mc.test", "res.test", "bcast.test",
             "nodns.test", "169.254.169.254", "[fe80::1]", "[::1]", "[::ffff:169.254.169.254]", "[::]", "0.0.0.0",
             "224.0.0.1", "255.255.255.255", "v6loop.test", "nat64.test", "site6.test", "[fe80::abcd]", "240.1.2.3",
             "169.254.0.1", "[ff02::1]"):
    ping(f"refused-{host}", q(url=f"http://{host}/latest/meta-data/"), {}, callers=("session", "german"))
for host in ("lan.test", "loop.test", "cgnat.test", "v6.test", "10.0.0.5", "127.0.0.1", "192.168.1.1", "172.16.0.1",
             "[2001:db8::5]", "ula.test", "[fd00::2]", "100.64.0.9"):
    url = f"http://{host}/"
    ping(f"allowed-{host}", q(url=f"http://{host}"), head(url, ans(200)))
for raw in ("http://2852039166/", "http://0xa9fea9fe/", "http://0251.0376.0251.0376/", "http://0/", "http://169.254.43518/",
            "http://[::ffff:a9fe:a9fe]/", "http://[fe80::1%25eth0]/", "http://App.Test/", "http://user@app.test/",
            "http://user:pw@meta.test/", "http://app.test:99999/", "http://app.test:/", "http://app.test/%2e%2e/",
            "http://app.test/?x=1", "http://app.test/#f", "http://app.test./", "http://[::1/", "http://app.test\\@meta.test/",
            "http://app.test%2f@meta.test/", "http:///app.test", "http://", "https://\u00e4pp.test/", "http://app_test/",
            "http://0x7f.1/", "http://127.1/", "http://[0:0:0:0:0:ffff:a9fe:a9fe]/", "http://[::ffff:127.0.0.1]/",
            "http://app.test:0/", "http://app.test:08080/", "http://app.test /"):
    ping(f"odd-{raw}", q(url=raw), {})
ping("odd-semicolon", "/api/ping?url=https://app.test;x=1", head(APP, ans(200)))
ping("odd-pct", "/api/ping?url=https://app.test/%zz", {})
ping("odd-utf8", "/api/ping?url=https://app.test/%ff", {})

ping("self-localhost", q(url="http://localhost"), {}, callers=("session", "key"))
ping("self-localhost-path", q(url="https://localhost:8443/x"), {})
ping("self-127", q(url="http://127.0.0.1"), head("http://127.0.0.1/", ans(200)))
ping("self-meta-first", q(url="http://meta.test"), {}, callers=("session", "xfh-meta"))
for caller in ("xfh", "xfh-port", "xfh-list", "xfh-first", "xfh-bad", "xfh-quoted", "xfh-empty", "xfh-v6"):
    ping(f"self-{caller}", q(url="https://tm.proxy.test/"), head("https://tm.proxy.test/", ans(200)), callers=(caller,))
    ping(f"self-{caller}-local", q(url="http://localhost/"), head("http://localhost/", ans(200)), callers=(caller,))
ping("self-domain", q(url="https://tm.example.com"), head("https://tm.example.com/", ans(200)),
     settings=(ping_plain, ping_self, ping_self_odd, ping_self_uni, ping_self_kelvin))
ping("self-domain-other", q(url="https://app.test"), head(APP, ans(200)), settings=(ping_self, ping_self_uni))
ping("unreadable", q(url="https://app.test"), head(APP, ans(200)), settings=(ping_unreadable,), callers=("session", "anon"))

AUTH = "https://auth.test/login"
for code in (200, 204, 301, 304, 400, 401, 403, 404, 418, 500, 501, 505, 599):
    ping(f"head-{code}", q(url="https://app.test"), head(APP, ans(code)))
for code in (405, 501):
    ping(f"nohead-{code}-get-ok", q(url="https://app.test"), {**head(APP, ans(code)), **get(APP, ans(200))})
    ping(f"nohead-{code}-get-same", q(url="https://app.test"), {**head(APP, ans(code)), **get(APP, ans(405))})
    ping(f"nohead-{code}-get-502", q(url="https://app.test"), {**head(APP, ans(code)), **get(APP, ans(502))})
    ping(f"nohead-{code}-get-raises", q(url="https://app.test"), {**head(APP, ans(code)), **get(APP, raise_("refused"))})
    ping(f"nohead-{code}-get-redirect", q(url="https://app.test"), {**head(APP, ans(code)), **get(APP, ans(302, AUTH))})
for code in (502, 503, 504):
    ping(f"bad-{code}", q(url="https://app.test"), {**head(APP, ans(code)), **get(APP, ans(code))})
    ping(f"bad-{code}-get-ok", q(url="https://app.test"), {**head(APP, ans(code)), **get(APP, ans(200))})
    ping(f"bad-{code}-get-raises", q(url="https://app.test"), {**head(APP, ans(code)), **get(APP, raise_("timeout"))})
    ping(f"bad-{code}-fb-up", q(url="https://app.test", fallback="http://backend.test:8080"),
         {**head(APP, ans(code)), **get(APP, ans(code)), **head(BACK, ans(200))})
    ping(f"bad-{code}-fb-down", q(url="https://app.test", fallback="http://backend.test:8080"),
         {**head(APP, ans(code)), **get(APP, ans(code)), **head(BACK, raise_("refused"))}, callers=("session", "german"))
KINDS = ("refused", "reset", "closed", "no_route", "network", "timeout", "read_timeout", "dns", "weird failure")
for kind in KINDS:
    ping(f"raise-{kind}", q(url="https://app.test"), {**head(APP, raise_(kind)), **get(APP, ans(200))}, callers=("session", "german"))
    ping(f"raise-{kind}-get-fails", q(url="https://app.test"), {**head(APP, raise_(kind)), **get(APP, raise_("refused"))})
    ping(f"raise-{kind}-fb-up", q(url="https://app.test", fallback="http://backend.test:8080"),
         {**head(APP, raise_(kind)), **get(APP, raise_(kind)), **head(BACK, ans(204))})
    ping(f"raise-{kind}-fb-same", q(url="https://app.test", fallback="http://backend.test:8080"),
         {**head(APP, raise_(kind)), **get(APP, raise_(kind)), **head(BACK, raise_(kind)), **get(BACK, raise_(kind))})
    ping(f"auth-fb-{kind}", q(url="https://app.test", fallback="http://backend.test:8080"),
         {**head(APP, ans(302, AUTH)), **head(BACK, raise_(kind)), **get(BACK, ans(200))}, callers=("session", "german"))
    ping(f"auth-fb-{kind}-twice", q(url="https://app.test", fallback="http://backend.test:8080"),
         {**head(APP, ans(302, AUTH)), **head(BACK, raise_(kind)), **get(BACK, raise_(kind))}, callers=("session", "german"))
for code in (200, 301, 401, 405, 500, 502, 503, 504):
    ping(f"auth-fb-answers-{code}", q(url="https://app.test", fallback="http://backend.test:8080"),
         {**head(APP, ans(302, AUTH)), **head(BACK, ans(code)), **get(BACK, ans(code))}, callers=("session", "german"))
ping("auth-no-fallback", q(url="https://app.test"), head(APP, ans(302, AUTH)), callers=("session", "german"))
for fb in ("ftp://backend.test", "backend.test", "http://meta.test/", "http://nodns.test/", "http://169.254.169.254/"):
    ping(f"auth-fb-refused-{fb}", q(url="https://app.test", fallback=fb), head(APP, ans(302, AUTH)))
ping("auth-fb-odd", q(url="https://app.test", fallback="http://Backend.test/"), head(APP, ans(302, AUTH)))
ping("auth-fb-strip", "/api/ping?url=https://app.test&fallback=%20http://backend.test:8080%20",
     {**head(APP, ans(302, AUTH)), **head(BACK, ans(200))})
ping("auth-fb-first", "/api/ping?url=https://app.test&fallback=http://backend.test:8080&fallback=http://meta.test",
     {**head(APP, ans(302, AUTH)), **head(BACK, ans(200))})
for code in (301, 302, 303, 307, 308):
    ping(f"redirect-{code}-auth", q(url="https://app.test"), head(APP, ans(code, AUTH)))
for loc in ("/login", "login", "https://app.test/login", "https://APP.test/x", "//auth.test/x", "HTTPS://Auth.Test/",
            "https:auth.test", "http://auth.test", "http:auth.test", "javascript:alert(1)", "http://[::1]:80/",
            "http://auth.test:8080", " https://auth.test", "https://user@auth.test", "http://[bad/", "\\\\auth.test",
            "http://169.254.169.254/latest", "http://meta.test/", "//", "?next=/", "#x", "ftp://auth.test/",
            "https://auth.test\u00e4/", "https://AUTH.test%2f/", "http://app.test.", "data:text/html,x", "\t//auth.test",
            "https://\u212auth.test/", "https://\u0130.test/", "https://[fe80::1%25eth0]/"):
    ping(f"loc-{loc}", q(url="https://app.test"), head(APP, ans(302, loc)))
    ping(f"loc-fb-{loc}", q(url="https://app.test", fallback="http://backend.test:8080"),
         {**head(APP, ans(302, loc)), **head(BACK, raise_("refused"))})
ping("loc-empty", q(url="https://app.test"), head(APP, ans(302, "")))
ping("loc-none", q(url="https://app.test"), head(APP, ans(302)))
ping("loc-200", q(url="https://app.test"), head(APP, ans(200, AUTH)))

S = [f"http://s{i}.test:80" for i in range(1, 8)]


def surl(u):
    return u.replace(":80", ":80/") if u.endswith(":80") else u + "/"


def pool_script(states, extra=None):
    out = dict(extra or {})
    for u, st in states.items():
        key = surl(u)
        if isinstance(st, int):
            out.update(head(key, ans(st)))
            out.update(get(key, ans(st)))
        else:
            out.update(head(key, raise_(st)))
            out.update(get(key, raise_(st)))
    return out


ping("pool-up", q(url="https://app.test", servers=S[:2]), pool_script({S[0]: 200, S[1]: 204}))
ping("pool-degraded", q(url="https://app.test", servers=S[:3]), pool_script({S[0]: 200, S[1]: "refused", S[2]: 502}),
     callers=("session", "german"))
ping("pool-down", q(url="https://app.test", servers=S[:2]), pool_script({S[0]: 503, S[1]: "reset"}))
ping("pool-unknown", q(url="https://app.test", servers=S[:2]), pool_script({S[0]: 200, S[1]: "timeout"}, head(APP, ans(200))))
ping("pool-unknown-dns", q(url="https://app.test", servers=S[:2]), pool_script({S[0]: "dns", S[1]: 200}, head(APP, ans(502))))
ping("pool-one", q(url="https://app.test", servers=S[:1]), pool_script({S[0]: 502}, head(APP, ans(200))))
ping("pool-filtered", q(url="https://app.test", servers=[S[0], "ftp://s2.test", "s3.test", ""]),
     pool_script({S[0]: 200}, head(APP, ans(200))))
ping("pool-filtered-two", q(url="https://app.test", servers=[S[0], "x", S[1]]), pool_script({S[0]: 200, S[1]: "closed"}))
ping("pool-meta", q(url="https://app.test", servers=[S[0], "http://meta.test/"]), pool_script({S[0]: 200}, head(APP, ans(200))))
ping("pool-seven", q(url="https://app.test", servers=S), pool_script({u: (200 if i % 2 else "refused") for i, u in enumerate(S)}))
ping("pool-dup", q(url="https://app.test", servers=[S[0], S[0]]), pool_script({S[0]: 200}))
ping("pool-nohead", q(url="https://app.test", servers=S[:2]),
     {**head(surl(S[0]), ans(405)), **get(surl(S[0]), ans(200)), **head(surl(S[1]), ans(501)), **get(surl(S[1]), ans(502))})
ping("pool-odd", q(url="https://app.test", servers=[S[0], "http://S2.test/"]), pool_script({S[0]: 200}))
ping("pool-space", q(url="https://app.test", servers=[S[0], " " + S[1]]), pool_script({S[0]: 200, S[1]: 200}))
ping("pool-self", q(url="http://localhost", servers=S[:2]), pool_script({S[0]: 200, S[1]: 200}))

for c in cases:
    if c["request"].startswith("ping-"):
        c.pop("after_tree", None)

EP = "http://traefik:8080/api/entrypoints?per_page=1000"
CTJ = {"Content-Type": "application/json"}


def eps(obj, headers=None, raw=False):
    h = dict(CTJ)
    h.update(headers or {})
    return {"status": 200, "headers": h, "body": obj if raw else json.dumps(obj)}


EPS = {
    "std": {EP: eps([{"name": "web", "address": ":80"}, {"name": "websecure", "address": ":443"}])},
    "first": {EP: eps([{"name": "https", "address": ":8443"}, {"name": "web", "address": ":80"}])},
    "slash": {EP: eps([{"name": "web", "address": ":80/tcp"}, {"name": "tls", "address": "0.0.0.0/443"}])},
    "noname": {EP: eps([{"address": ":443/udp"}])},
    "noaddr": {EP: eps([{"name": "a"}, {"name": "b"}])},
    "empty": {EP: eps([])},
    "down": {EP: {"raise": "refused"}},
    "e500": {EP: {"status": 500, "reason": "Internal Server Error"}},
    "dict": {EP: eps({"web": {"address": ":80"}})},
    "str": {EP: eps("websecure")},
    "zero": {EP: eps(0)},
    "list-int": {EP: eps([1])},
    "name-int": {EP: eps([{"name": 5, "address": ":443"}])},
    "name-null": {EP: eps([{"name": None, "address": ":443"}])},
    "addr-int": {EP: eps([{"name": "x", "address": 443}])},
    "addr-null": {EP: eps([{"name": "x", "address": None}, {"name": "y", "address": ":443"}])},
    "paged": {EP: eps([{"name": "web", "address": ":80"}], {"X-Next-Page": "2"}),
              EP + "&page=2": eps([{"name": "secure", "address": ":443"}])},
    "name-empty": {EP: eps([{"name": "", "address": ":443"}])},
    "unicode": {EP: eps([{"name": "s\u00e9cure", "address": ":443"}])},
}

ROUTES_A = ("http:\n  routers:\n    other:\n      rule: Host(`other.test`)\n      service: other\n"
            "    tm-old:\n      rule: Host(`manager.test`) && PathPrefix(`/`)\n      service: tm-svc@file\n      entryPoints: [web, websecure]\n"
            "  services:\n    other:\n      loadBalancer:\n        servers:\n        - url: http://other:1\n"
            "    tm-svc:\n      loadBalancer:\n        servers:\n        - {}\n        - url: ''\n        - url: http://traefik-manager:5000\n")
SELF_FILES = {
    "plain": ROUTES_A,
    "neg": "http:\n  routers:\n    a: {rule: '!Host(`manager.test`)', service: s}\n    b: {rule: 'Host(`x.test`) || Host(`manager.test`)', service: s}\n"
           "    c: {rule: 'Host(`MANAGER.test`)', service: s, entryPoints: []}\n  services:\n    s: {loadBalancer: {servers: [{url: 'http://s'}]}}\n",
    "nosvc": "http:\n  routers:\n    m: {rule: Host(`manager.test`)}\n",
    "svc-missing": "http:\n  routers:\n    m: {rule: Host(`manager.test`), service: gone}\n",
    "svc-list": "http:\n  routers:\n    m: {rule: Host(`manager.test`), service: s}\n  services: [1]\n",
    "lb-str": "http:\n  routers:\n    m: {rule: Host(`manager.test`), service: s}\n  services:\n    s: {loadBalancer: x}\n",
    "servers-dict": "http:\n  routers:\n    m: {rule: Host(`manager.test`), service: s}\n  services:\n    s: {loadBalancer: {servers: {a: 1}}}\n",
    "servers-str": "http:\n  routers:\n    m: {rule: Host(`manager.test`), service: s}\n  services:\n    s: {loadBalancer: {servers: abc}}\n",
    "server-str": "http:\n  routers:\n    m: {rule: Host(`manager.test`), service: s}\n  services:\n    s: {loadBalancer: {servers: [abc]}}\n",
    "url-int": "http:\n  routers:\n    m: {rule: Host(`manager.test`), service: s}\n  services:\n    s: {loadBalancer: {servers: [{url: 5}]}}\n",
    "ep-str": "http:\n  routers:\n    m: {rule: Host(`manager.test`), entryPoints: web}\n",
    "ep-int": "http:\n  routers:\n    m: {rule: Host(`manager.test`), entryPoints: [5]}\n",
    "ep-dict": "http:\n  routers:\n    m: {rule: Host(`manager.test`), entryPoints: {a: 1}}\n",
    "router-str-first": "http:\n  routers:\n    bad: text\n    m: {rule: Host(`manager.test`)}\n",
    "router-str-after": "http:\n  routers:\n    m: {rule: Host(`manager.test`)}\n    bad: text\n",
    "rule-list": "http:\n  routers:\n    m: {rule: ['Host(`manager.test`)']}\n",
    "rule-int": "http:\n  routers:\n    n: {rule: 5}\n    m: {rule: Host(`manager.test`)}\n",
    "service-int": "http:\n  routers:\n    m: {rule: Host(`manager.test`), service: 5}\n",
    "routers-list": "http:\n  routers: [1]\n",
    "http-list": "http: [1]\n",
    "list-root": "- a\n",
    "broken": "http: [\n",
    "dup": "http:\n  routers:\n    m: {rule: Host(`manager.test`)}\n    m: {rule: Host(`x`)}\n",
    "templated-url": "http:\n  routers:\n    m: {rule: Host(`manager.test`), service: s}\n  services:\n    s: {loadBalancer: {servers: [{url: 'http://{{ env \"TM\" }}:5000'}]}}\n",
    "templated-other": "http:\n  routers:\n    t: {rule: 'Host(`{{ env \"H\" }}`)', service: s}\n    m: {rule: Host(`manager.test`), service: s}\n  services:\n    s: {loadBalancer: {servers: [{url: 'http://s:1'}]}}\n",
    "unicode-host": "http:\n  routers:\n    m: {rule: Host(`m\u00e4nager.test`)}\n",
    "spaced": "http:\n  routers:\n    m: {rule: \"!\u00a0Host(`manager.test`)\"}\n    n: {rule: \"!\\tHost(`manager.test`)\", service: z}\n",
    "two-urls": "http:\n  routers:\n    m: {rule: Host(`manager.test`), service: s}\n  services:\n    s: {loadBalancer: {servers: [{url: 'http://one'}, {url: 'http://two'}]}}\n",
    "empty": "",
    "null-http": "http:\n",
    "int-key": "http:\n  routers:\n    5: {rule: Host(`manager.test`)}\n",
}
OTHER_B = "http:\n  routers:\n    second:\n      rule: Host(`manager.test`)\n      service: two\n  services:\n    two: {loadBalancer: {servers: [{url: 'http://two:5000'}]}}\n"


def self_tree(layout, text, other=None):
    if layout == "dir":
        out = [{"path": "tree/dynamic.yml", "file": text}]
        if other is not None:
            out.append({"path": "tree/z.yml", "file": other})
        return out
    out = [{"path": "dynamic.yml", "file": text}]
    if layout == "multi":
        out.append({"path": "b.yml", "file": other if other is not None else OTHER_B})
    return out


SR = "/api/settings/self-route"
sr_saved = "self_route: {domain: saved.test, service_url: 'http://tm:5000', router_name: tm, entry_point: web}\n"
for layout in ("single", "multi", "dir"):
    plain = setting("", layout)
    saved = setting(sr_saved, layout)
    for fname, text in SELF_FILES.items():
        tree = self_tree(layout, text)
        for hq in ("manager.test", "%20Manager.TEST%20"):
            run_case(f"get-{fname}-{hq}", tree, plain, "session", "GET", f"{SR}?hostname={hq}", script=EPS["std"])
        run_case(f"get-{fname}-saved", tree, saved, "session", "GET", f"{SR}?hostname=manager.test", script=EPS["std"])
    for fname in ("plain", "broken", "list-root", "nosvc"):
        run_case(f"get-second-{fname}", self_tree(layout, SELF_FILES[fname], OTHER_B), plain, "session", "GET",
                 f"{SR}?hostname=manager.test", script=EPS["std"])
plain = setting("")
tree = self_tree("single", ROUTES_A)
for ename, script in EPS.items():
    run_case(f"get-eps-{ename}", tree, plain, "session", "GET", SR, script=script)
    run_case(f"get-eps-{ename}-found", tree, plain, "session", "GET", f"{SR}?hostname=manager.test", script=script)
for caller in ("session", "key", "anon", "badkey", "german", "session-nocsrf"):
    run_case(f"get-caller-{caller}", tree, plain, caller, "GET", f"{SR}?hostname=manager.test", script=EPS["std"])
for qs in ("", "?hostname=", "?hostname=%20", "?hostname=nope.test", "?hostname=manager.test&hostname=x",
           "?hostname=%ff", "?hostname=m%C3%A4nager.test", "?hostname=a;b", "?hostname=MANAGER.TEST",
           "?hostname=manager.test%00", "?hostname=\u212a.test"):
    run_case(f"get-q-{qs}", tree, plain, "session", "GET", SR + qs, script=EPS["std"])
for sname, extra in (("odd", "self_route: [1]\n"), ("int-domain", "self_route: {domain: 5}\n"),
                     ("empty-domain", "self_route: {domain: '', service_url: 'http://x'}\n"),
                     ("router-only", "self_route: {router_name: x}\n"), ("unreadable", "x: [\n"),
                     ("null", "self_route:\n"), ("unicode", "self_route: {domain: 'caf\u00e9.test'}\n")):
    run_case(f"get-setting-{sname}", tree, setting(extra), "session", "GET", f"{SR}?hostname=manager.test", script=EPS["std"])
run_case("get-missing-file", [], plain, "session", "GET", f"{SR}?hostname=manager.test", script=EPS["std"])
run_case("get-dir-file", [{"path": "dynamic.yml", "dir": True}], plain, "session", "GET", f"{SR}?hostname=manager.test",
         script=EPS["std"])
run_case("get-locked-file", [{"path": "dynamic.yml", "file": ROUTES_A}, {"path": "dynamic.yml", "mode": 0o200}], plain,
         "session", "GET", f"{SR}?hostname=manager.test", script=EPS["std"])

J = harness.J
POST_FILES = {
    "plain": ROUTES_A,
    "has-self": "http:\n  routers:\n    a: {rule: Host(`a`), service: a}\n    traefik-manager:\n      rule: Host(`old.test`)\n"
                "      service: traefik-manager\n      middlewares: [x]\n    z: {rule: Host(`z`), service: a}\n"
                "  services:\n    a: {loadBalancer: {servers: [{url: 'http://a'}]}}\n"
                "    traefik-manager:\n      loadBalancer:\n        servers:\n        - url: http://old:5000\n",
    "only-self": "http:\n  routers:\n    traefik-manager: {rule: Host(`old.test`), service: traefik-manager}\n"
                 "  services:\n    traefik-manager: {loadBalancer: {servers: [{url: 'http://old:5000'}]}}\n",
    "tcp-only": "tcp:\n  routers:\n    t: {rule: HostSNI(`*`), service: t}\n  services:\n    t: {loadBalancer: {servers: [{address: '1:1'}]}}\n",
    "empty-sections": "http:\n  routers: {}\n  middlewares: {}\ntcp: {}\ntls:\n  options: {}\n",
    "null-http": "http:\n",
    "null-routers": "http:\n  routers:\n  services:\n",
    "comments": "# top\nhttp:\n  routers:\n    a: {rule: Host(`a`), service: a}  # keep\n  services:\n    a: {loadBalancer: {servers: [{url: 'http://a'}]}}\n",
    "comments-other": "tcp:\n  routers: {}  # tcp note\nhttp:\n  routers:\n    a: {rule: Host(`a`), service: a}\n",
    "flow": "{http: {routers: {a: {rule: Host(`a`), service: a}}}}\n",
    "templates": "http:\n  routers:\n    a: {rule: 'Host(`{{ env \"A\" }}`)', service: a}\n  services:\n    a: {loadBalancer: {servers: [{url: \"http://{{ .X }}\"}]}}\n",
    "quoted": "http:\n  routers:\n    'a': {rule: \"Host(`a`)\", service: 'a'}\n",
    "list-root": "- a\n",
    "scalar-root": "hello\n",
    "zero-root": "0\n",
    "empty-list-root": "[]\n",
    "broken": "http: [\n",
    "dup": "http:\n  routers: {}\n  routers: {}\n",
    "http-list": "http: [1]\n",
    "routers-list": "http:\n  routers: [1]\n",
    "http-str": "http: abc\n",
    "empty": "",
}
BODIES = {
    "domain": {"domain": "tm.example.com"},
    "full": {"domain": " tm.example.com ", "service_url": " http://tm:5000 ", "router_name": " mine ", "entry_point": " web "},
    "ep": {"domain": "tm.example.com", "entry_point": "websecure"},
    "router-blank": {"domain": "tm.example.com", "router_name": "  ", "service_url": ""},
    "router-null": {"domain": "tm.example.com", "router_name": None},
    "int": {"domain": 5, "service_url": 7, "entry_point": 0},
    "bool": {"domain": True, "service_url": False},
    "null-domain": {"domain": None},
    "float": {"domain": 1.5},
    "list": {"domain": ["a"]},
    "obj": {"domain": {"a": 1}},
    "unicode": {"domain": "caf\u00e9.test", "router_name": "r\u00e9"},
    "quotes": {"domain": "a`b'c\"d: e #f", "service_url": "http://x:1/#y", "router_name": "x: y", "entry_point": "- e"},
    "newline": {"domain": "a\nb"},
    "long": {"domain": "x" * 5000},
    "delete": {"domain": ""},
    "delete-spaces": {"domain": "   "},
    "delete-router": {"domain": "", "router_name": "mine"},
}
RAW_BODIES = {"empty-obj": ("{}", J), "none": (None, None), "text": ("domain=x", "text/plain"), "broken": ("{", J),
              "list-body": ("[1]", J), "empty-list": ("[]", J), "null": ("null", J), "zero": ("0", J), "string": ('"x"', J),
              "nan": ('{"domain": NaN}', J), "dup": ('{"domain": "a.test", "domain": "b.test"}', J),
              "big": ('{"domain": ' + "9" * 5000 + "}", J), "bigint": ('{"domain": 123456789012345678901234567890}', J)}


def post(name, tree, st, body, ctype=J, caller="session", script=EPS["std"]):
    text = json.dumps(body) if isinstance(body, dict) else body
    run_case(f"post-{name}", tree, st, caller, "POST", SR, text, ctype if text is not None else None, script)


cr_plain = setting("")
for layout in ("single", "multi"):
    st = setting("", layout)
    for fname, text in POST_FILES.items():
        tree = self_tree(layout, text) if fname != "empty" else []
        for bname in ("domain", "full", "delete", "delete-router"):
            post(f"{layout}-{fname}-{bname}", tree, st, BODIES[bname])
    post(f"{layout}-missing-domain", [], st, BODIES["domain"])
    post(f"{layout}-missing-delete", [], st, BODIES["delete"])
tree_s = self_tree("single", POST_FILES["has-self"])
for bname, body in BODIES.items():
    post(f"body-{bname}", tree_s, cr_plain, body)
for bname, (body, ctype) in RAW_BODIES.items():
    post(f"raw-{bname}", tree_s, cr_plain, body, ctype)
for ename in ("first", "name-empty", "noname", "down", "dict", "name-int", "name-null", "addr-int", "paged", "empty"):
    post(f"eps-{ename}", tree_s, cr_plain, BODIES["domain"], script=EPS[ename])
    post(f"eps-{ename}-delete", tree_s, cr_plain, BODIES["delete"], script=EPS[ename])
    post(f"eps-{ename}-given", tree_s, cr_plain, BODIES["ep"], script=EPS[ename])
for crname, extra in (("le", "cert_resolver: letsencrypt\n"), ("none", "cert_resolver: none\n"), ("None", "cert_resolver: None\n"),
                      ("blank", "cert_resolver: ''\n"), ("int", "cert_resolver: 5\n"), ("upper", "cert_resolver: NONE\n"),
                      ("saved", sr_saved), ("git", "git_backup_enabled: true\ngit_backup_auto_push: true\ngit_backup_repo: 'https://g.test/r'\n"),
                      ("unreadable", "x: [\n")):
    post(f"setting-{crname}", tree_s, setting(extra), BODIES["domain"])
    post(f"setting-{crname}-delete", tree_s, setting(extra), BODIES["delete"])
for caller in ("key", "anon", "badkey", "german", "session-nocsrf", "stale"):
    post(f"caller-{caller}", tree_s, cr_plain, BODIES["domain"], caller=caller)
st_dir = setting("", "dir")
SELF_F = "tree/traefik-manager-self.yml"
for dname, extra_tree in (("none", []), ("exists", [{"path": SELF_F, "file": "old: 1\n"}]),
                          ("exists-broken", [{"path": SELF_F, "file": "x: [\n"}]),
                          ("mode600", [{"path": SELF_F, "file": "old: 1\n"}, {"path": SELF_F, "mode": 0o600}]),
                          ("mode644", [{"path": SELF_F, "file": "old: 1\n"}, {"path": SELF_F, "mode": 0o644}]),
                          ("is-dir", [{"path": SELF_F, "dir": True}]),
                          ("link", [{"path": "outside.yml", "file": "o: 1\n"}, {"path": SELF_F, "link": "<CFG>/outside.yml"}]),
                          ("dangling", [{"path": SELF_F, "link": "<CFG>/gone.yml"}]),
                          ("no-tree", None)):
    tree = (self_tree("dir", ROUTES_A) + extra_tree) if extra_tree is not None else []
    for bname in ("domain", "full", "quotes", "unicode", "delete", "int"):
        post(f"dir-{dname}-{bname}", tree, st_dir, BODIES[bname])
post("dir-le", self_tree("dir", ROUTES_A), setting("cert_resolver: letsencrypt\n", "dir"), BODIES["domain"])
post("dir-none", self_tree("dir", ROUTES_A), setting("cert_resolver: none\n", "dir"), BODIES["domain"])
post("single-locked", self_tree("single", ROUTES_A) + [{"path": "dynamic.yml", "mode": 0o444}], cr_plain, BODIES["domain"])

GO_500 = {"post-raw-list-body", "post-raw-string"}
problems = [p for p in harness.mark(cases, HERE, "views-selfping", "--draft" in sys.argv)
            if not (p.endswith("500 not listed") and any(f"'{r}'" in p for r in GO_500))]
if problems:
    shutil.rmtree(TMP, ignore_errors=True)
    sys.exit("\n".join(problems[:20]))
OUTBOUND.clear()
socket.getaddrinfo = _real_gai

meta_settings = {}
for k, v in SETTINGS.items():
    meta_settings[k] = {"yaml": v["yaml"].replace(C, "<CFG>"), "env": {ek: ev.replace(C, "<CFG>") for ek, ev in v["env"].items()}}
meta = {"dns": DNS, "new_password": "", "env": {"BACKUP_DIR": "<CFG>/backups"}, "now": NOW,
        "secret_key": os.environ["SECRET_KEY"], "otp_key": OTP_KEY, "settings": meta_settings, "inactivity_minutes": 30,
        "trusted_proxies": os.environ["TRUSTED_PROXIES"]}
blob = json.dumps({"meta": meta, "cases": cases}, sort_keys=True, ensure_ascii=False, indent=0).encode() + b"\n"
blob = blob.replace(str(TMP).encode(), b"<TMP>")
target = HERE / "views-selfping.json.gz"
shutil.rmtree(TMP, ignore_errors=True)
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.name} is out of date")
    print(f"{target.name}: {len(cases)} cases, up to date")
else:
    target.write_bytes(gzip.compress(blob, mtime=0))
    print(f"wrote {len(cases)} cases to {target.name}, "
          f"{sum(1 for c in cases if c['status'] == 500)} v1 500s")
