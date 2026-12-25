import gzip
import json
import os
import re
import shutil
import sys
import time as _time
from pathlib import Path

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
os.environ["TM_VIEWS_PREFIX"] = "tm-certsapi-"
os.environ["TM_VIEWS_SECRET_KEY"] = "certsapi-corpus-secret-key-0123456789abcd"
sys.path[:0] = [str(HERE.parents[1] / "viewtest"), str(HERE.parents[1] / "acmestore" / "testdata")]

import harness  # noqa: E402
from harness import BASE, CFG, J, NOW, OTP_KEY, OUTBOUND, ROOT, SETTINGS, TMP, V1, run  # noqa: E402

import requests  # noqa: E402
from requests.structures import CaseInsensitiveDict  # noqa: E402

from certgen import account, b64, cert, entry, store  # noqa: E402

from core import acme_store, cert_usage, docker_api  # noqa: E402
from core import config as cfg_mod  # noqa: E402
from core import env as env_mod  # noqa: E402
from core import settings as settings_mod  # noqa: E402

C = str(CFG)
os.chdir(V1)
ENV_SRC = (V1 / "core" / "env.py").read_text()
ENV_BLOCK = ENV_SRC[ENV_SRC.index("_config_dir = os.environ.get('CONFIG_DIR', '').strip()"):
                    ENV_SRC.index("MULTI_CONFIG = len(CONFIG_PATHS) > 1") + len("MULTI_CONFIG = len(CONFIG_PATHS) > 1")]
env_mod.BACKUP_DIR = str(CFG / "backups")
acme_store._stamp = lambda: _time.strftime("%Y%m%d_%H%M%S", _time.gmtime(NOW))
cert_usage.datetime = harness._Frozen
os.umask(0o022)
TREE = []
VARS = ("RESTART_METHOD", "TRAEFIK_CONTAINER", "SIGNAL_FILE_PATH", "DOCKER_HOST", "STATIC_CONFIG_PATH", "ACME_JSON_PATH", "ACCESS_LOG_PATH", "PLUGINS_DIR",
        "RESTART_LIMIT", "RESTART_TOTAL_LIMIT", "CONFIG_DIR", "CONFIG_PATHS", "CONFIG_PATH")
_orig_reset = harness.reset


def _clear(path):
    for p in path.iterdir():
        if p.name in (".secret_key", ".otp_key"):
            continue
        if p.is_symlink() or not p.is_dir():
            p.unlink()
        else:
            os.chmod(p, 0o755)
            _clear(p)
            p.rmdir()


def _reset(spec, rates=None):
    _clear(CFG)
    for k in VARS:
        os.environ.pop(k, None)
    _orig_reset(spec, rates)
    for e in TREE:
        p = CFG / e["path"]
        p.parent.mkdir(parents=True, exist_ok=True)
        if e.get("dir"):
            p.mkdir(parents=True, exist_ok=True)
        elif e.get("link") is not None:
            os.symlink(e["link"].replace("<CFG>", C), p)
        elif "file" in e:
            p.write_text(e["file"].replace("<CFG>", C))
    for e in reversed(TREE):
        if e.get("mode"):
            os.chmod(CFG / e["path"], e["mode"])
    exec(ENV_BLOCK, env_mod.__dict__)
    harness.tm.ACTIVE_CONFIG_DIR = env_mod.ACTIVE_CONFIG_DIR
    env_mod._config_scan_at, env_mod._config_scan_mtime = 0.0, 0
    env_mod.RESTART_LIMIT = env_mod.failure_limit("RESTART_LIMIT", env_mod.DEFAULT_RESTART_LIMIT)
    env_mod.RESTART_TOTAL_LIMIT = env_mod.failure_limit("RESTART_TOTAL_LIMIT", env_mod.DEFAULT_RESTART_TOTAL_LIMIT)
    static = os.environ.get("STATIC_CONFIG_PATH", "").strip()
    env_mod.STATIC_CONFIG_DIRS = [static] if static else []
    env_mod._ENV_STATIC_DIRS = list(env_mod.STATIC_CONFIG_DIRS)
    env_mod._SETTINGS_PATHS.clear()
    env_mod.ALLOWED_FILES, env_mod.READ_PATHS = [], []
    env_mod.ALLOWED_FILE_PREFIXES = env_mod.allowed_file_prefixes()
    docker_api._open_proxy.update(at=0.0, host="", open=False)
    cfg_mod.forget_parse()
    settings_mod._get_static_config_path()
    settings_mod._refused.clear()
    settings_mod._refused_logged.clear()


harness.reset = _reset
RAISE = {"refused": lambda: requests.exceptions.ConnectionError("refused")}
SENT_HEADERS = ("Content-Type", "Authorization", "X-Api-Key")


def _fake_send(self, request, **kw):
    docker = "/containers/" in request.url or request.url.endswith("/version")
    body = request.body.decode() if isinstance(request.body, bytes) else request.body
    OUTBOUND["sent"].append({"method": request.method, "url": request.url, "body": body,
                             "headers": {k: request.headers[k] for k in SENT_HEADERS if k in request.headers},
                             "verify": True, "timeout": 0 if docker else kw.get("timeout")})
    spec = OUTBOUND["script"].get(f"{request.method} {request.url}", OUTBOUND["script"].get(request.url))
    if spec and spec.get("raise"):
        raise RAISE[spec["raise"]]()
    r = requests.Response()
    r.url, r.request = request.url, request
    if spec is None:
        r.status_code, r.reason, r._content, r.headers = 404, "Not Found", b"", CaseInsensitiveDict()
    else:
        r.status_code, r.reason = spec["status"], spec.get("reason", "OK")
        r.headers = CaseInsensitiveDict(spec.get("headers", {}))
        r._content = spec.get("body", "").encode()
    r.encoding = requests.utils.get_encoding_from_headers(r.headers)
    return r


requests.sessions.Session.send = _fake_send


class _Finished(harness.tm.ThreadPoolExecutor):
    def shutdown(self, wait=True, *, cancel_futures=False):
        super().shutdown(wait=True)


harness.tm.ThreadPoolExecutor = _Finished
for k in ("REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE", "HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy", "ALL_PROXY"):
    os.environ.pop(k, None)
RETRY = {}


@harness.tm.app.after_request
def _keep_retry(resp):
    RETRY["after"] = resp.headers.get("Retry-After") or ""
    return resp


URL = "http://traefik:8080"
D = "http://docker-proxy:2375"
AG = "http://edge:8090"
SETTINGS.clear()
ENVS = {}


def setting(yaml="", **env):
    env = {"DOCKER_HOST": "tcp://docker-proxy:2375", "CONFIG_PATHS": "<CFG>/dynamic.yml", "ACME_JSON_PATH": "<CFG>/le/acme.json",
           "STATIC_CONFIG_PATH": "<CFG>/traefik.yml", **env}
    env = {k: v for k, v in env.items() if v is not None}
    key = json.dumps([yaml, sorted(env.items())])
    if key not in ENVS:
        ENVS[key] = f"s{len(ENVS)}"
        SETTINGS[ENVS[key]] = {"yaml": BASE + f"traefik_api_url: {URL}\n" + yaml.replace("<CFG>", C),
                               "env": {k: v.replace("<CFG>", C) for k, v in env.items()}}
    return ENVS[key]


def ok(body="", status=200, **kw):
    return {"status": status, "body": body if isinstance(body, str) else json.dumps(body), "headers": {"Content-Type": "application/json"}, **kw}


def docker(restart):
    return {f"GET {D}/version": ok({"ApiVersion": "1.44"}), f"POST {D}/v1.44/containers/traefik/restart?t=10": restart}


DONE, REFUSED, MISSING = docker(ok("", 204)), docker(ok({"message": "no"}, 403)), docker(ok("", 404))
AGENTS = [{"path": "agents.yml", "file": f"agents:\n- {{id: a1, name: edge, url: '{AG}', api_key: k1}}\n"}]
cases = []


def f(path, text, mode=0o600):
    out = [{"path": path, "file": text if isinstance(text, str) else json.dumps(text)}]
    return out + ([{"path": path, "mode": mode}] if mode else [])


def snapshot():
    out = {}
    skip = {".secret_key", ".otp_key", "notifications.yml", ".rate_limits.json", "manager.yml"}
    for root, dirs, names in os.walk(C):
        rel = os.path.relpath(root, C)
        rel = "" if rel == "." else rel + "/"
        if rel == "":
            dirs[:] = [d for d in dirs if d != ".locks"]
        for d in dirs:
            p = os.path.join(root, d)
            if not os.path.islink(p):
                out[rel + d + "/"] = "dir:%o" % (os.lstat(p).st_mode & 0o777)
        for n in names:
            p = os.path.join(root, n)
            if (rel == "" and n in skip) or n.endswith(".lock"):
                continue
            if os.path.islink(p):
                out[rel + n] = "link:" + os.readlink(p).replace(C, "<CFG>")
                continue
            try:
                text = open(p, "rb").read().decode("utf-8", "replace")
            except OSError:
                text = "<unreadable>"
            out[rel + n] = "%o:" % (os.lstat(p).st_mode & 0o777) + text.replace(C, "<CFG>")
    return out


def add(name, path, st=None, method="GET", caller="session", script=None, tree=(), rates=None, body=None, ctype=J):
    TREE[:] = [dict(e) for e in tree]
    if not any(e["path"] == "dynamic.yml" for e in TREE):
        TREE.insert(0, {"path": "dynamic.yml", "file": "http:\n  routers: {}\n"})
    OUTBOUND["script"], OUTBOUND["sent"] = script or {}, []
    RETRY.clear()
    text = body if isinstance(body, str) or body is None else json.dumps(body)
    got = run(st or setting(), caller, (name, method, path, text, ctype if body is not None else None), rates)
    got.update(tree=[dict(e) for e in TREE], cfg=True, retry_after=RETRY.get("after", ""))
    if path.startswith("/api/certs/usage"):
        got["sent"], got["sent_any_order"] = sorted(got["sent"], key=lambda s: s["url"]), True
        if AG in json.dumps(got["sent"]):
            got["sent"] = [s for i, s in enumerate(got["sent"]) if s not in got["sent"][:i]]
    got["resp_body"] = got["resp_body"].replace(C, "<CFG>")
    got["logs"] = [[lv, re.sub(r"(?s)^(Docker restart failed|Signal file write failed): .*", r"\1", m).replace(C, "<CFG>")] for lv, m in got["logs"]]
    got["after_tree"] = snapshot() if method == "POST" else None
    for e in TREE:
        if e.get("mode"):
            os.chmod(CFG / e["path"], 0o755)
    cases.append(got)
    return got


LIST, MANAGE, USAGE, DELETE = "/api/traefik/certs", "/api/certs/manage", "/api/certs/usage", "/api/certs/delete"
P = "le/acme.json"
A, B, W = entry("a.test", ["www.a.test"]), entry("b.test"), entry("*.w.test", [])
OLD = entry("old.test", pem=cert(("old.test",), end="2020-01-01T00:00:00"))
TWO = store(le=[A, B, OLD], dns=[W, entry("a.test")])
GARBLED = b64("-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n")
SHAPES = {
    "two": TWO, "indent": json.dumps(TWO, indent=2), "crlf": json.dumps(TWO, indent=2).replace("\n", "\r\n"), "lower": {"le": {"Account": account(), "certificates": [A, B]}},
    "null": {"le": {"Certificates": None}, "x": None, "y": 5}, "empty": "", "spaces": "  \n", "braces": "{}", "list": "[1]", "empty-list": "[]", "text": '"x"', "zero": "0", "num": "1.5", "true": "true",
    "json-null": "null", "broken": '{"le": {"Certificates": [', "broken-line": '{"le":\n  x}', "bom": "\ufeff{}", "certs-text": {"le": {"Certificates": "abc"}}, "certs-map": {"le": {"Certificates": {"a": 1}}},
    "certs-num": {"le": {"Certificates": 5}}, "certs-true": {"le": {"Certificates": True}}, "certs-float": {"le": {"Certificates": 1.5}}, "entry-null": {"le": {"Certificates": [A, None, B]}},
    "entry-text": {"le": {"Certificates": [A, "x"]}, "dns": {"Certificates": [B]}}, "no-domain": {"le": {"Certificates": [{"certificate": "C"}]}}, "domain-null": {"le": {"Certificates": [{**A, "domain": None}]}},
    "domain-list": {"le": {"Certificates": [{**A, "domain": ["a"]}]}}, "main-num": {"le": {"Certificates": [{**A, "domain": {"main": 5, "sans": None}}]}},
    "main-odd": {"le": {"Certificates": [{**A, "domain": {"main": None}}, {**A, "domain": {"main": ["a"], "sans": "abc"}}, {**A, "domain": {"main": {"b": 1.0}, "sans": {"x": True}}}]}},
    "no-cert": {"le": {"Certificates": [{"domain": {"main": "a.test"}}, {"domain": {"main": "b.test"}, "certificate": None}, {"domain": {"main": "c.test"}, "certificate": "???"}]}},
    "unicode": json.dumps({"l\u00e9 <b>": {"Certificates": [entry("\u00e9.test", ["\u4f8b.test"], cert())]}}, ensure_ascii=False), "resolver-empty": {"": {"Certificates": [A]}},
}
for sname, text in SHAPES.items():
    for path in (LIST, USAGE, MANAGE):
        add(f"shape-{sname}", path, tree=f(P, text), script={})
add("shape-garbled", LIST, tree=f(P, store(le=[{**A, "certificate": GARBLED}])))
add("shape-nan", LIST, tree=f(P, '{"le": {"Certificates": [{"domain": {"main": NaN}}]}}'))
add("shape-surrogate", LIST, tree=f(P, '{"le": {"Certificates": [{"domain": {"main": "\\ud800"}}]}}'))

DIRS = {
    "dir": (setting(ACME_JSON_PATH="<CFG>/st"), f("st/b.json", store(le=[B])) + f("st/a.json", store(dns=[A])) + f("st/x.txt", "") + [{"path": "st/d.json", "dir": True}]),
    "dir-slash": (setting(ACME_JSON_PATH="<CFG>/st/"), f("st/b.json", store(le=[B]))),
    "dir-empty": (setting(ACME_JSON_PATH="<CFG>/st"), [{"path": "st", "dir": True}]),
    "dir-locked": (setting(ACME_JSON_PATH="<CFG>/st"), f("st/a.json", store(le=[A])) + [{"path": "st", "mode": 0o300}]),
    "dir-link-out": (setting(ACME_JSON_PATH="<CFG>/st"), f("st/a.json", store(le=[A])) + [{"path": "st/l.json", "link": "/etc/passwd"}]),
    "two-files": (setting(ACME_JSON_PATH=" <CFG>/x/acme.json , <CFG>/y/acme.json,, <CFG>/x/acme.json"), f("x/acme.json", store(le=[A])) + f("y/acme.json", store(dns=[B]))),
    "one-missing": (setting(ACME_JSON_PATH="<CFG>/x/acme.json,<CFG>/gone.json"), f("x/acme.json", store(le=[A]))),
    "one-broken": (setting(ACME_JSON_PATH="<CFG>/x/acme.json,<CFG>/b.json"), f("x/acme.json", store(le=[A])) + f("b.json", "{")),
    "all-bad": (setting(ACME_JSON_PATH="<CFG>/gone.json,<CFG>/b.json"), f("b.json", "{")),
    "missing": (setting(), []),
    "unset": (setting(ACME_JSON_PATH=None), []),
    "blank": (setting(ACME_JSON_PATH=""), []),
    "locked": (setting(), f(P, TWO, 0o200)),
    "read-only": (setting(), f(P, TWO, 0o400)),
    "loose": (setting(), f(P, TWO, 0o644)),
    "link": (setting(), f("real.json", TWO) + [{"path": P, "link": "<CFG>/real.json"}]),
    "dangling": (setting(), [{"path": P, "link": "<CFG>/none.json"}]),
    "is-dir-json": (setting(ACME_JSON_PATH="<CFG>/le"), f(P, TWO)),
    "saved": (setting("acme_json_path: <CFG>/s.json\n"), f("s.json", store(le=[A])) + f(P, TWO)),
    "saved-dir": (setting("acme_json_path: ' <CFG>/st '\n"), f("st/s.json", store(le=[A]))),
    "saved-own": (setting("acme_json_path: <CFG>/notifications.yml\n"), f(P, TWO)),
    "saved-ext": (setting("acme_json_path: <CFG>/le/acme.txt\n"), f("le/acme.txt", "{}")),
    "saved-kernel": (setting("acme_json_path: '<CFG>/a.json, /proc/x.json'\n"), []),
    "saved-is-env": (setting("acme_json_path: <CFG>/le/acme.txt\n", ACME_JSON_PATH="<CFG>/le/acme.txt"), f("le/acme.txt", store(le=[A]))),
}
SELECT = {"certs": [{"resolver": "le", "main": "a.test"}]}
for dname, (st, tree) in DIRS.items():
    for path in (LIST, USAGE, MANAGE):
        for caller in ("session", "german"):
            add(f"path-{dname}", path, st, tree=tree, caller=caller)
    add(f"path-{dname}", DELETE, st, "POST", tree=tree, body=SELECT, script=DONE)
add("path-relative", LIST, setting(ACME_JSON_PATH="acme.json"))
add("path-relative", MANAGE, setting(ACME_JSON_PATH="acme.json"))
add("settings-broken", LIST, setting("x: [\n"), tree=f(P, TWO))
for method in ("proxy", "socket", "Poison-Pill", "magic", ""):
    st = setting(RESTART_METHOD=method, SIGNAL_FILE_PATH="<CFG>/signals/r.sig")
    for caller in ("session", "german"):
        add(f"method-{method}", MANAGE, st, tree=f(P, TWO), caller=caller)
        add(f"method-{method}", DELETE, st, "POST", tree=f(P, TWO), body=SELECT, script=DONE, caller=caller)
    add(f"method-{method}-ro", MANAGE, st, tree=f(P, TWO, 0o400))
add("host-left", MANAGE, setting(DOCKER_HOST="tcp://h"), tree=f(P, TWO))
add("host-left", DELETE, setting(DOCKER_HOST="tcp://h"), "POST", tree=f(P, TWO), body=SELECT)
for hname, host, base in (("https", "https://h:2376", "https://h:2376"), ("no-scheme", "docker-proxy:2375", D)):
    add(f"host-{hname}", MANAGE, setting(DOCKER_HOST=host), tree=f(P, TWO))
    for aname, answer in (("done", DONE), ("refused", REFUSED), ("missing", MISSING)):
        add(f"host-{hname}-{aname}", DELETE, setting(DOCKER_HOST=host), "POST", tree=f(P, TWO), body=SELECT,
            script={k.replace(D, base): v for k, v in answer.items()})

PEMS = f("c/one.pem", cert(("one.test",), ["san1.test", "san2.test"]), None) + f("c/cn.pem", cert(("cn1.test", "cn2.test")), None) + f("c/none.pem", cert(()), None) + f("c/ip.pem", cert(("ip.test",), [], ip=True), None) \
    + f("c/chain.pem", cert(("leaf.test",)) + cert(("ca.test",)), None) + f("c/key.pem", "-----BEGIN PRIVATE KEY-----\nAA==\n-----END PRIVATE KEY-----\n", None) + f("c/text.pem", "hello", None) + f("c/locked.pem", cert(), 0o200) \
    + f("c/old.pem", cert(("gone.test",), end="2020-01-01T00:00:00"), None) + [{"path": "c/dir.pem", "dir": True}]
NAMES = ["one", "cn", "none", "ip", "chain", "key", "text", "locked", "old", "dir", "missing"]
TLS = "tls:\n  certificates:\n" + "".join(f"    - certFile: <CFG>/c/{n}.pem\n      keyFile: /k.pem\n" for n in NAMES)
R1 = "http:\n  routers:\n    a: {rule: Host(`a.test`), service: a, tls: {}}\n"
CONFIGS = {
    "tls": TLS, "tls-routes": R1 + TLS, "tls-null": "tls:\n", "tls-empty": "tls:\n  certificates: []\n", "tls-certs-null": "tls:\n  certificates:\n", "no-file": "tls:\n  certificates:\n    - keyFile: /k\n    - certFile: ''\n",
    "file-null": "tls:\n  certificates:\n    - certFile:\n", "tmpl": "tls:\n  certificates:\n    - certFile: '{{ env `X` }}'\n",
    "dup": "http: {}\nhttp: {}\n", "broken": "http: [\n", "http-list": "http: [1]\n",
}
BAD = {"tls-list": "tls: [1]\n", "certs-text": "tls:\n  certificates: abc\n", "entry-text": "tls:\n  certificates: [abc]\n"}
for cname, text in CONFIGS.items():
    for path in (LIST, USAGE):
        add(f"tls-{cname}", path, tree=f(P, TWO) + PEMS + f("dynamic.yml", text, None))
        add(f"tls-{cname}-only", path, tree=PEMS + f("dynamic.yml", text, None))
add("tls-relative", LIST, tree=f("dynamic.yml", "tls:\n  certificates:\n    - certFile: app.py\n", None))
add("tls-garbled", LIST, tree=f("c/g.pem", "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n", None) + f("dynamic.yml", "tls:\n  certificates:\n    - certFile: <CFG>/c/g.pem\n", None))
for layout, env in (("multi", {"CONFIG_PATHS": "<CFG>/dynamic.yml,<CFG>/d/two.yml"}), ("dir", {"CONFIG_PATHS": None, "CONFIG_DIR": "<CFG>/d"})):
    for path in (LIST, USAGE):
        add(f"tls-{layout}", path, setting(**env), tree=f(P, TWO) + PEMS + f("dynamic.yml", R1, None) + f("d/two.yml", TLS, None) + f("d/a.yml", R1, None))


def rt(name, rule, provider="docker", **kw):
    return {"name": f"{name}@{provider}", "provider": provider, "rule": rule, "service": name, "status": "enabled", "entryPoints": ["websecure"], **kw}


def traefik(http=(), tcp=(), bad=None):
    out = {}
    for proto, routers in (("http", list(http)), ("tcp", list(tcp)), ("udp", [])):
        out[f"{URL}/api/{proto}/routers?per_page=1000"] = ok(routers)
        out[f"{URL}/api/{proto}/services?per_page=1000"] = ok([])
    out.update(bad or {})
    return out


LIVE = {
    "up": traefik([rt("app", "Host(`b.test`)", tls={"certResolver": "le"})]), "none": traefik(), "down": {k: {"raise": "refused"} for k in traefik()},
    "tcp-down": traefik([rt("app", "Host(`b.test`)", tls={})], bad={f"{URL}/api/tcp/routers?per_page=1000": {"raise": "refused"}}), "e500": traefik(bad={f"{URL}/api/udp/routers?per_page=1000": ok("", 500)}),
    "null": traefik(bad={f"{URL}/api/udp/routers?per_page=1000": ok("null")}), "services-down": traefik(bad={f"{URL}/api/http/services?per_page=1000": {"raise": "refused"}}),
    "paged": traefik(bad={f"{URL}/api/http/routers?per_page=1000": {**ok([rt("app", "Host(`b.test`)", tls={})]), "headers": {"Content-Type": "application/json", "X-Next-Page": "2"}},
                          f"{URL}/api/http/routers?per_page=1000&page=2": ok([rt("z", "Host(`x.w.test`)", tls={})])}),
    "paged-cut": traefik(bad={f"{URL}/api/http/routers?per_page=1000": {**ok([rt("app", "Host(`b.test`)", tls={})]), "headers": {"Content-Type": "application/json", "X-Next-Page": "2"}}}),
    "regexp": traefik([rt("app", "HostRegexp(`^.+$`)", tls={})]), "regexp-plain": traefik([rt("app", "HostRegexp(`^.+$`)")]), "catch": traefik(tcp=[rt("t", "HostSNI(`*`)", tls={})]),
    "pass": traefik(tcp=[rt("t", "HostSNI(`*`)", tls={"passthrough": True})]), "domains": traefik([rt("app", "Path(`/`)", tls={"domains": [{"main": "*.w.test", "sans": ["old.test"]}]})]),
    "html": traefik(bad={f"{URL}/api/udp/routers?per_page=1000": ok("<html>")}),
}
STATIC = {
    "both": "certificatesResolvers:\n  le: {acme: {}}\n  dns: {}\n", "one": "certificatesResolvers:\n  ' le ': {}\n", "none": "api: {}\n", "null": "certificatesResolvers:\n", "list": "certificatesResolvers: [le]\n", "empty": "",
    "dup": "api: {}\napi: {}\n", "scalar": "0\n",
}
ROUTES = {"r1": R1, "wild": "http:\n  routers:\n    w: {rule: Host(`x.w.test`), service: a, tls: {certResolver: dns}}\n    n: {rule: Host(`old.test`), service: a}\n",
          "domains": "http:\n  routers:\n    w: {rule: Path(`/`), service: a, tls: {domains: [{main: a.test, sans: ['*.w.test']}]}}\n",
          "generated": "tls:\n  stores:\n    default:\n      defaultGeneratedCert: {resolver: le, domain: {main: old.test, sans: [b.test]}}\n", "tcp": "tcp:\n  routers:\n    t: {rule: HostSNI(`b.test`), service: a, tls: {passthrough: true}}\n"}
for lname, script in LIVE.items():
    for rname, text in ROUTES.items():
        add(f"use-{lname}-{rname}", USAGE, script=script, tree=f(P, TWO) + f("dynamic.yml", text, None) + f("traefik.yml", STATIC["both"], None))
for sname, text in STATIC.items():
    for caller in ("session", "german"):
        add(f"static-{sname}", USAGE, script=LIVE["up"], caller=caller, tree=f(P, TWO) + f("dynamic.yml", R1, None) + f("traefik.yml", text, None))
for cname, text in (("dropped", R1 + "tcp: [1]\n"), ("dropped-section", "http:\n  routers: [1]\n"), ("list-root", "- a\n")):
    for caller in ("session", "german"):
        add(f"config-{cname}", USAGE, script=LIVE["up"], caller=caller, tree=f(P, TWO) + f("dynamic.yml", text, None) + f("traefik.yml", STATIC["both"], None))
add("static-broken", USAGE, script=LIVE["up"], tree=f(P, TWO) + f("traefik.yml", "a: [\n", None))
add("static-root-list", USAGE, script=LIVE["up"], tree=f(P, TWO) + f("traefik.yml", "- a\n", None))
add("static-none", USAGE, setting(STATIC_CONFIG_PATH=None), script=LIVE["up"], tree=f(P, TWO))
add("rule-unicode", USAGE, script=LIVE["up"], tree=f(P, TWO) + f("dynamic.yml", "http:\n  routers:\n    u: {rule: 'Host(`b\u00fccher.test`)', service: a}\n", None))
MANY = "http:\n  routers:\n    a: {rule: Host(`a.test`), service: a, tls: {}}\n    b: {rule: Host(`b.test`), service: a, tls: {}}\n"
for q in ("exclude=a", "exclude=a&exclude=b", "exclude=%20b%20&exclude=", "exclude=nope", "exclude=app@docker", "x=1", "server=%20", "exclude=dynamic.yml::a"):
    add(f"exclude-{q}", f"{USAGE}?{q}", script=LIVE["up"], tree=f(P, TWO) + f("dynamic.yml", MANY, None))
    add(f"exclude-multi-{q}", f"{USAGE}?{q}", setting(CONFIG_PATHS="<CFG>/dynamic.yml,<CFG>/z.yml"), script=LIVE["up"], tree=f(P, TWO) + f("dynamic.yml", MANY, None) + f("z.yml", R1, None))
for n in (499, 500):
    add(f"exclude-many-{n}", USAGE + "?" + "&".join([f"exclude=x{i}" for i in range(n)] + ["exclude=a"]), script=LIVE["up"], tree=f(P, TWO) + f("dynamic.yml", MANY, None))
DISABLED = "disabled_routes:\n  a: {protocol: http, router: {rule: Host(`a.test`), service: a, tls: {}}, configFile: ''}\n"
add("disabled", USAGE, setting(DISABLED), script=LIVE["none"], tree=f(P, TWO))
for server in ("a1", "nope", "%20nope%20", "%C3%A9"):
    add(f"server-{server}", f"{USAGE}?server={server}", tree=AGENTS + f(P, TWO))
for q in ("server=%zz", "exclude=a;b"):
    add(f"query-{q}", f"{USAGE}?{q}", tree=f(P, TWO))

STATUS = f"GET {AG}/api/traefik/certs/status"
GOOD = {"available": True, "writable": True, "restart_method": "proxy", "reason": "", "paths": ["/acme.json"], "extra": {"b": 1, "a": [1.5, None]}}
ANSWERS = {
    "good": ok(GOOD), "read-only": ok({**GOOD, "available": False, "reason": "acme.json is mounted read only on this agent", "reason_code": "acme_read_only"}), "available-odd": ok({"available": "yes"}), "available-0": ok({"available": 0}),
    "none": ok({"x": 1}), "empty": ok("{}"), "json-null": ok("null"), "list": ok("[1]"), "text": ok('"x"'), "html": ok("<html>"), "blank": ok(""), "401": ok({"error": "unauthorized", "code": "unauthorized"}, 401), "404": ok("", 404),
    "500": ok({"error": "why", "code": "internal_error"}, 500), "500-plain": ok("boom", 500), "500-no-error": ok({"code": "x"}, 500), "500-error-num": ok({"error": 5}, 500), "500-list": ok("[1]", 500), "429": ok({"error": "slow", "code": "rate_limited"}, 429),
    "403-params": ok({"error": "write failed: x", "code": "write_failed", "params": {"detail": "disk"}}, 403), "302": ok("", 302, headers={"Location": "http://x/"}), "201": ok(GOOD, 201), "reason-num": ok({**GOOD, "reason": 5, "reason_code": "acme_read_only"}),
}
for aname, answer in ANSWERS.items():
    for caller in ("session", "german", "key"):
        add(f"agent-{aname}", f"{MANAGE}?server=a1", tree=AGENTS, script={STATUS: answer}, caller=caller)
add("agent-down", f"{MANAGE}?server=a1", tree=AGENTS, script={STATUS: {"raise": "refused"}})
add("agent-nan", f"{MANAGE}?server=a1", tree=AGENTS, script={STATUS: ok('{"available": NaN}')})
for server in ("nope", "%20a1%20", ""):
    add(f"manage-server-{server}", f"{MANAGE}?server={server}", tree=AGENTS + f(P, TWO), script={STATUS: ok(GOOD)})
add("manage-agents-broken", f"{MANAGE}?server=a1", tree=[{"path": "agents.yml", "file": "agents: [\n"}])

AGENT_CERTS = [{"resolver": r, "main": m, "sans": s, "not_after": "2030-01-01T00:00:00Z", "source": "acme.json"} for r, m, s in
               (("le", "a.test", ["www.a.test"]), ("le", "b.test", []), ("dns", "*.w.test", []), ("gone", "old.test", None))]
FAR = {"certs": ok({"certs": AGENT_CERTS, "error": None}), "configs": ok({"files": [{"name": "dynamic.yml", "content": MANY}, {"name": "w.yml", "content": ROUTES["wild"]}]}),
       "routers": ok({"http": [rt("app", "Host(`b.test`)", tls={"certResolver": "le"})], "tcp": [], "udp": [], "complete": True}), "services": ok({"http": [], "tcp": [], "udp": []}),
       "static": ok({"content": STATIC["both"]})}
FAR_PATHS = {"certs": "/api/traefik/certs", "configs": "/api/configs", "routers": "/api/traefik/routers", "services": "/api/traefik/services", "static": "/api/static"}
FAR_ODD = {"down": {"raise": "refused"}, "401": ok({"error": "unauthorized", "code": "unauthorized"}, 401), "500": ok({"error": "why", "code": "internal_error"}, 500), "html": ok("<html>"), "null": ok("null"), "list": ok("[1]"), "empty": ok("{}"),
           "nan": ok('{"certs": NaN, "files": NaN, "http": NaN, "content": NaN}'), "blank": ok(""), "204": ok("", 204)}


def far(**odd):
    return {f"GET {AG}{FAR_PATHS[k]}": odd.get(k, v) for k, v in FAR.items()}


for q in ("", "&exclude=a", "&exclude=a&exclude=b", "&exclude=nope", "&exclude=app@docker"):
    for caller in ("session", "german", "key", "anon"):
        add(f"far-good-{q}", f"{USAGE}?server=a1{q}", tree=AGENTS + f(P, TWO), script=far(), caller=caller)
add("far-disabled", f"{USAGE}?server=a1", setting("disabled_routes:\n  'agent_a1::z': {protocol: http, router: {rule: Host(`old.test`), service: a, tls: {}}, configFile: dynamic.yml}\n"), tree=AGENTS, script=far())
for part in FAR:
    for oname, answer in FAR_ODD.items():
        add(f"far-{part}-{oname}", f"{USAGE}?server=a1", tree=AGENTS, script=far(**{part: answer}))
add("far-generated", f"{USAGE}?server=a1", tree=AGENTS, script=far(configs=ok({"files": [{"name": "dynamic.yml", "content": ROUTES["generated"]}]})))
add("far-all-down", f"{USAGE}?server=a1", tree=AGENTS, script=far(**{k: FAR_ODD["down"] for k in FAR}))
for sname, text in STATIC.items():
    add(f"far-static-{sname}", f"{USAGE}?server=a1", tree=AGENTS, script=far(static=ok({"content": text})))
for cname, certs in (("null", None), ("map", {"a": 1}), ("items", [None, 5, "x", {}, {"main": 5}, {"main": "a.test", "sans": "x"}]), ("text", "x")):
    add(f"far-list-{cname}", f"{USAGE}?server=a1", tree=AGENTS, script=far(certs=ok({"certs": certs})))

BODIES = {
    "a": SELECT, "both": {"certs": [{"resolver": "le", "main": "a.test"}, {"resolver": "dns", "main": "a.test"}, {"resolver": "le", "main": "a.test"}]}, "all": {"certs": [{"resolver": r, "main": m} for r in ("le", "dns") for m in ("a.test", "b.test", "old.test", "*.w.test")]},
    "nomatch": {"certs": [{"resolver": "le", "main": "x"}]}, "wrong": {"certs": [{"resolver": "dns", "main": "b.test"}]}, "no-resolver": {"certs": [{"main": "a.test"}]}, "resolver-null": {"certs": [{"resolver": None, "main": "a.test"}]},
    "main-num": {"certs": [{"resolver": "le", "main": 5}]}, "empty": {"certs": []}, "no-certs": {}, "certs-null": {"certs": None}, "certs-text": {"certs": "abc"}, "certs-map": {"certs": {"resolver": "le"}}, "odd-items": {"certs": [None, 5, "x", {"main": ""}, {"resolver": "le"}]},
    "mixed": {"certs": [None, {"resolver": "le", "main": "b.test"}]}, "server-unknown": {"server": "nope", **SELECT}, "server-blank": {"server": "  ", **SELECT}, "server-null": {"server": None, **SELECT}, "server-num": {"server": 5, **SELECT},
}
for bname, body in BODIES.items():
    for caller in ("session", "german"):
        add(f"del-{bname}", DELETE, method="POST", tree=AGENTS + f(P, TWO), body=body, script=DONE, caller=caller)
for bname, body, ctype in (("raw-broken", "{", J), ("raw-empty", "", J), ("raw-null", "null", J), ("raw-zero", "0", J), ("raw-text", "x=1", "text/plain")):
    add(f"del-{bname}", DELETE, method="POST", tree=f(P, TWO), body=body, ctype=ctype, script=DONE)
for bname, body in (("list", "[1]"), ("certs-num", {"certs": 5}), ("resolver-list", {"certs": [{"resolver": ["le"], "main": "a"}]}), ("server-list", {"server": ["a"], **SELECT})):
    add(f"del-odd-{bname}", DELETE, method="POST", tree=f(P, TWO), body=body, script=DONE)
for sname in ("two", "indent", "crlf", "lower", "null", "empty", "list", "broken", "broken-line", "bom", "certs-text", "entry-null", "entry-text", "main-num", "main-odd", "no-cert", "unicode", "zero", "json-null"):
    add(f"del-shape-{sname}", DELETE, method="POST", tree=f(P, SHAPES[sname]), body={"certs": [{"resolver": "le", "main": "a.test"}, {"resolver": "le", "main": "5"}, {"resolver": "l\u00e9 <b>", "main": "\u00e9.test"}]}, script=DONE)
for rname, script in (("refused", REFUSED), ("missing", MISSING), ("down", {f"GET {D}/version": {"raise": "refused"}})):
    for caller in ("session", "german", "key"):
        add(f"del-restart-{rname}", DELETE, method="POST", tree=f(P, TWO), body=SELECT, script=script, caller=caller)
XY = setting(ACME_JSON_PATH="<CFG>/x/acme.json,<CFG>/y/acme.json")
for tname, tree in (("both", f("x/acme.json", store(le=[A])) + f("y/acme.json", store(le=[A, B]))), ("second", f("x/acme.json", store(le=[B])) + f("y/acme.json", store(le=[A]))),
                    ("broken", f("x/acme.json", store(le=[A])) + f("y/acme.json", "{")), ("ro", f("x/acme.json", store(le=[A])) + f("y/acme.json", store(le=[A]), 0o400)), ("gone", f("x/acme.json", store(le=[A])))):
    for caller in ("session", "german"):
        add(f"del-two-{tname}", DELETE, XY, "POST", tree=tree, body=SELECT, script=DONE, caller=caller)
add("del-backup-blocked", DELETE, method="POST", tree=f(P, TWO) + [{"path": "backups", "dir": True}, {"path": "backups", "mode": 0o500}], body=SELECT, script=DONE)
add("del-backup-kept", DELETE, method="POST", tree=f(P, TWO) + f("backups/acme.json.20200101_000000.bak", "old"), body=SELECT, script=DONE)


def key(who, scope, n, m="minute"):
    return f"LIMITER/traefik-restart/{who}/{scope}/{n}/1/{m}"


RATES = {"left": {key("127.0.0.1", "host", 3): [2, NOW + 30]}, "full": {key("127.0.0.1", "host", 3): [3, NOW + 30.5]}, "total": {key("all", "host", 10): [10, NOW + 9]},
         "agent-full": {key("127.0.0.1", "agent/a1", 3): [3, NOW + 30]}, "agent-total": {key("all", "agent/a1", 10): [10, NOW + 40]}}
POST = f"POST {AG}/api/traefik/certs/delete"
YES = {"ok": True, "removed": 1, "backup": "acme.json.x.bak", "restarted": True}
for rname, rates in RATES.items():
    text = json.dumps(rates)
    for caller in ("session", "german"):
        add(f"del-rate-{rname}", DELETE, method="POST", tree=f(P, TWO), body=SELECT, script=DONE, rates=text, caller=caller)
        add(f"del-agent-rate-{rname}", DELETE, method="POST", tree=AGENTS, body={"server": "a1", **SELECT}, script={POST: ok(YES)}, rates=text, caller=caller)
    add(f"del-rate-{rname}-nomatch", DELETE, method="POST", tree=f(P, TWO), body=BODIES["nomatch"], script=DONE, rates=text)
    add(f"del-rate-{rname}-failed", DELETE, method="POST", tree=f(P, TWO), body=SELECT, script=MISSING, rates=text)
REPLIES = {
    "yes": ok(YES), "no-restart": ok({**YES, "restarted": False}), "restart-text": ok({**YES, "restarted": "true"}), "404": ok({"error": "no matching certificate was found", "code": "no_matching_cert"}, 404), "401": ok({"error": "unauthorized", "code": "unauthorized"}, 401),
    "partial": ok({"error": "Removed 1 certificate, then stopped", "code": "certs_partial", "params": {"removed": 2, "file": "acme.json", "detail": "disk"}, "partial": True, "restarted": True}, 500), "empty": ok("{}"), "json-null": ok("null"), "list": ok("[1, 2]"),
    "html": ok("<html>"), "blank": ok("", 200), "blank-500": ok("", 500), "302": ok("", 302), "429": ok({"error": "x", "code": "restart_rate_limited", "params": {"seconds": 9}}, 429), "201": ok(YES, 201),
}
for aname, answer in REPLIES.items():
    for caller in ("session", "german", "key"):
        add(f"del-agent-{aname}", DELETE, method="POST", tree=AGENTS, body={"server": " a1 ", "certs": [{"resolver": "l\u00e9", "main": "a.test"}, {"main": 'q"\\'}]}, script={POST: answer}, caller=caller)
for caller in ("anon", "key", "badkey", "session", "session-nocsrf", "stale", "proxied", "permanent"):
    for path in (LIST, MANAGE, USAGE, f"{MANAGE}?server=a1"):
        add("caller", path, caller=caller, tree=AGENTS + f(P, TWO), script={**LIVE["up"], STATUS: ok(GOOD)})
    add("caller", DELETE, method="POST", caller=caller, tree=f(P, TWO), body=SELECT, script=DONE)
    add("caller-agent", DELETE, method="POST", caller=caller, tree=AGENTS, body={"server": "a1", **SELECT}, script={POST: ok(YES)})

WRONG = []
for bname, text in BAD.items():
    got = add(f"bad-{bname}", LIST, tree=f(P, TWO) + f("dynamic.yml", text, None))
    cases.pop()
    WRONG.append(got["status"])
if set(WRONG) != {500}:
    shutil.rmtree(TMP, ignore_errors=True)
    sys.exit(f"v1 answered a 500 page: {WRONG}")
OUTBOUND.clear()
meta = {"dns": {}, "new_password": "", "env": {"BACKUP_DIR": "<CFG>/backups"}, "now": NOW, "secret_key": os.environ["SECRET_KEY"],
        "otp_key": OTP_KEY, "inactivity_minutes": 30, "trusted_proxies": os.environ["TRUSTED_PROXIES"],
        "settings": {k: {"yaml": v["yaml"].replace(C, "<CFG>"), "env": {a: b.replace(C, "<CFG>") for a, b in v["env"].items()}} for k, v in SETTINGS.items()}}
if problems := harness.mark(cases, HERE, "views", draft=True):
    sys.exit("\n".join(problems[:20]))
blob = json.dumps({"meta": meta, "cases": cases}, sort_keys=True, ensure_ascii=False, indent=0).encode() + b"\n"
blob = blob.replace(C.encode(), b"<TMP>/config").replace(str(TMP).encode(), b"<TMP>")
target = HERE / "views.json.gz"
shutil.rmtree(TMP, ignore_errors=True)
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.name} is out of date")
    print(f"{target.name}: {len(cases)} cases, up to date")
else:
    target.write_bytes(gzip.compress(blob, mtime=0))
    print(f"wrote {len(cases)} cases to {target.name}")
