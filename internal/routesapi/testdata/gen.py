import gzip
import io
import json
import os
import shutil
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent
os.environ["TM_VIEWS_PREFIX"] = "tm-routesapi-"
os.environ["TM_VIEWS_SECRET_KEY"] = "routesapi-corpus-secret-key-0123456789abcd"
sys.path.insert(0, str(HERE.parents[1] / "viewtest"))

import harness  # noqa: E402
from harness import BASE, CFG, J, NOW, OTP_KEY, OUTBOUND, ROOT, SETTINGS, TMP, V1, run  # noqa: E402

import requests  # noqa: E402
from requests.structures import CaseInsensitiveDict  # noqa: E402

from core import config as cfg_mod  # noqa: E402
from core import env as env_mod  # noqa: E402

C = str(CFG)
DEFAULT_DYNAMIC = "http:\n  routers: {}\n"
ENV_SRC = (V1 / "core" / "env.py").read_text()
ENV_BLOCK = ENV_SRC[ENV_SRC.index("_config_dir = os.environ.get('CONFIG_DIR', '').strip()"):
                    ENV_SRC.index("MULTI_CONFIG = len(CONFIG_PATHS) > 1") + len("MULTI_CONFIG = len(CONFIG_PATHS) > 1")]
env_mod.BACKUP_DIR = str(CFG / "backups")
TREE = []
_orig_reset = harness.reset


def _clear(path):
    for p in path.iterdir():
        if p.name in (".secret_key", ".otp_key"):
            continue
        if p.is_symlink() or p.is_file():
            p.unlink()
        else:
            shutil.rmtree(p)


def _reset(spec, rates=None):
    _clear(CFG)
    (CFG / "dynamic.yml").write_text(DEFAULT_DYNAMIC)
    _orig_reset(spec, rates)
    for e in TREE:
        p = CFG / e["path"]
        p.parent.mkdir(parents=True, exist_ok=True)
        if "file" not in e and "link" not in e and not e.get("dir"):
            continue
        if e.get("dir"):
            p.mkdir(parents=True, exist_ok=True)
        elif e.get("link") is not None:
            os.symlink(e["link"].replace("<CFG>", C), p)
        else:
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


harness.reset = _reset


def _restore_modes():
    for e in TREE:
        if e.get("mode"):
            try:
                os.chmod(CFG / e["path"], 0o755)
            except OSError:
                pass


SENT_HEADERS = ("Content-Type", "Authorization", "X-Title", "X-Priority", "X-Tags")
RAISE = {"refused": lambda: requests.exceptions.ConnectionError("refused"),
         "timeout": lambda: requests.exceptions.ConnectTimeout("timed out"),
         "reset": lambda: requests.exceptions.ConnectionError("reset")}


def _fake_send(self, request, **kw):
    verify = kw.get("verify", True)
    OUTBOUND["sent"].append({"method": request.method, "url": request.url, "body": request.body,
                             "headers": {k: request.headers[k] for k in SENT_HEADERS if k in request.headers},
                             "verify": verify is not False, "timeout": kw.get("timeout")})
    spec = OUTBOUND["script"].get(request.url)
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
for k in ("REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE", "HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy", "ALL_PROXY",
          "CONFIG_DIR", "CONFIG_PATH"):
    os.environ.pop(k, None)

URL = "http://traefik:8080"
SETTINGS.clear()
TS = BASE + f"traefik_api_url: {URL}\n"
PATHS_ENV = ("CONFIG_DIR", "CONFIG_PATHS", "CONFIG_PATH")


def penv(**kw):
    return {k: v.replace("<CFG>", C) for k, v in kw.items()}


SETTINGS.update({
    "single": {"yaml": TS, "env": penv(CONFIG_PATHS="<CFG>/dynamic.yml")},
    "multi": {"yaml": TS, "env": penv(CONFIG_PATHS=" <CFG>/a.yml , <CFG>/tree/b.yml,, ,rel/c.yml,<CFG>/a.yml ")},
    "path-env": {"yaml": TS, "env": penv(CONFIG_PATH="<CFG>/tree/b.yml")},
    "path-empty": {"yaml": TS, "env": penv(CONFIG_PATH="")},
    "path-space": {"yaml": TS, "env": penv(CONFIG_PATH=" <CFG>/a.yml")},
    "default": {"yaml": TS, "env": {}},
    "paths-blank": {"yaml": TS, "env": penv(CONFIG_PATHS="  ", CONFIG_PATH="<CFG>/a.yml")},
    "dir": {"yaml": TS, "env": penv(CONFIG_DIR="<CFG>/tree")},
    "dir-slash": {"yaml": TS, "env": penv(CONFIG_DIR=" <CFG>/tree/ ", CONFIG_PATHS="<CFG>/a.yml")},
    "dir-missing": {"yaml": TS, "env": penv(CONFIG_DIR="<CFG>/nope")},
    "dir-own": {"yaml": TS, "env": penv(CONFIG_DIR="<CFG>")},
    "dir-rel": {"yaml": TS, "env": penv(CONFIG_DIR="rel/dir")},
    "dir-glob": {"yaml": TS, "env": penv(CONFIG_DIR="<CFG>/tr*e")},
    "dir-dots": {"yaml": TS, "env": penv(CONFIG_DIR="<CFG>/tree/../tree")},
    "dir-file": {"yaml": TS, "env": penv(CONFIG_DIR="<CFG>/a.yml")},
    "creds": {"yaml": TS + "traefik_api_user: admin\ntraefik_api_password: s3cret\n", "env": penv(CONFIG_PATHS="<CFG>/dynamic.yml")},
    "creds-user": {"yaml": TS + "traefik_api_user: admin\n", "env": penv(CONFIG_PATHS="<CFG>/dynamic.yml")},
    "creds-int": {"yaml": TS + "traefik_api_user: 5\ntraefik_api_password: 0\n", "env": penv(CONFIG_PATHS="<CFG>/dynamic.yml")},
    "creds-latin": {"yaml": TS + "traefik_api_user: \u00fcser\ntraefik_api_password: p\u0101ss\n",
                    "env": penv(CONFIG_PATHS="<CFG>/dynamic.yml")},
    "creds-env": {"yaml": TS, "env": penv(CONFIG_PATHS="<CFG>/dynamic.yml", TRAEFIK_API_USER="envuser", TRAEFIK_API_PASSWORD="envpass")},
    "insecure": {"yaml": TS, "env": penv(CONFIG_PATHS="<CFG>/dynamic.yml", TRAEFIK_INSECURE_SKIP_VERIFY="Yes")},
    "insecure-space": {"yaml": TS, "env": penv(CONFIG_PATHS="<CFG>/dynamic.yml", TRAEFIK_INSECURE_SKIP_VERIFY=" 1")},
    "api-ftp": {"yaml": BASE + "traefik_api_url: ftp://x\n", "env": penv(CONFIG_PATHS="<CFG>/dynamic.yml")},
    "api-env-bad": {"yaml": BASE, "env": penv(CONFIG_PATHS="<CFG>/dynamic.yml", TRAEFIK_API_URL="traefik:8080")},
    "api-env-space": {"yaml": BASE, "env": penv(CONFIG_PATHS="<CFG>/dynamic.yml", TRAEFIK_API_URL=" http://traefik:8080 ")},
    "api-env": {"yaml": BASE, "env": penv(CONFIG_PATHS="<CFG>/dynamic.yml", TRAEFIK_API_URL="http://traefik:8080")},
    "api-upper": {"yaml": BASE + "traefik_api_url: http://Traefik:8080\n", "env": penv(CONFIG_PATHS="<CFG>/dynamic.yml")},
    "api-sub": {"yaml": BASE + "traefik_api_url: http://traefik:8080/sub/\n", "env": penv(CONFIG_PATHS="<CFG>/dynamic.yml")},
    "api-userinfo": {"yaml": BASE + "traefik_api_url: http://u:p@traefik:8080\n", "env": penv(CONFIG_PATHS="<CFG>/dynamic.yml")},
    "api-https": {"yaml": BASE + "traefik_api_url: https://traefik.test\n", "env": penv(CONFIG_PATHS="<CFG>/dynamic.yml")},
    "health-off": {"yaml": TS + "route_check_enabled: false\nroute_check_interval: 900\n", "env": penv(CONFIG_PATHS="<CFG>/dynamic.yml")},
    "health-text": {"yaml": TS + "route_check_enabled: 'no'\nroute_check_interval: '1800'\n", "env": penv(CONFIG_PATHS="<CFG>/dynamic.yml")},
    "health-odd": {"yaml": TS + "route_check_enabled: 0\nroute_check_interval: 61\n", "env": penv(CONFIG_PATHS="<CFG>/dynamic.yml")},
    "health-word": {"yaml": TS + "route_check_enabled: []\nroute_check_interval: fast\n", "env": penv(CONFIG_PATHS="<CFG>/dynamic.yml")},
    "health-float": {"yaml": TS + "route_check_interval: 60.9\n", "env": penv(CONFIG_PATHS="<CFG>/dynamic.yml")},
    "health-inf": {"yaml": TS + "route_check_interval: .inf\n", "env": penv(CONFIG_PATHS="<CFG>/dynamic.yml")},
    "health-null": {"yaml": TS + "route_check_enabled: null\nroute_check_interval: null\n", "env": penv(CONFIG_PATHS="<CFG>/dynamic.yml")},
    "legacy-agents": {"yaml": TS + "agents:\n- {id: a1, name: A, url: 'http://a'}\n", "env": penv(CONFIG_PATHS="<CFG>/dynamic.yml")},
    "legacy-empty": {"yaml": TS + "agents: []\n", "env": penv(CONFIG_PATHS="<CFG>/dynamic.yml")},
    "unreadable-open": {"yaml": TS + "x: [\n", "env": penv(CONFIG_PATHS="<CFG>/dynamic.yml", AUTH_ENABLED="false")},
    "authoff": {"yaml": TS.replace("auth_enabled: true", "auth_enabled: false"), "env": penv(CONFIG_PATHS="<CFG>/dynamic.yml")},
    "fallback-authenv-off": {"yaml": TS + "route_check_interval: .inf\n",
                             "env": penv(CONFIG_PATHS="<CFG>/dynamic.yml", AUTH_ENABLED="false")},
    "fallback-bigint": {"yaml": TS.replace("auth_enabled: true", "auth_enabled: false") + "cert_resolver: 0x" + "f" * 3600 + "\n",
                        "env": penv(CONFIG_PATHS="<CFG>/dynamic.yml")},
})
FALLBACK_SETTINGS = ("health-inf", "fallback-authenv-off", "fallback-bigint")
for spec in SETTINGS.values():
    for k in PATHS_ENV + ("TRAEFIK_API_URL", "TRAEFIK_API_USER", "TRAEFIK_API_PASSWORD", "TRAEFIK_INSECURE_SKIP_VERIFY"):
        spec["env"].setdefault(k, None)
for spec in SETTINGS.values():
    spec["env"] = {k: v for k, v in spec["env"].items() if v is not None}
for k in PATHS_ENV + ("TRAEFIK_API_URL", "TRAEFIK_API_USER", "TRAEFIK_API_PASSWORD", "TRAEFIK_INSECURE_SKIP_VERIFY"):
    SETTINGS.setdefault("_pop", {"yaml": TS, "env": {}})["env"][k] = ""


def f(path, text):
    return {"path": path, "file": text}


def d(path):
    return {"path": path, "dir": True}


def ln(path, target):
    return {"path": path, "link": target}


R = "http:\n  routers:\n"
FILES = [
    f("a.yml", "http:\n  routers:\n    web: {rule: Host(`a`)}\n    shared: {}\ntcp:\n  routers:\n    db: {}\n    shared: {}\n"),
    f("tree/b.yml", "udp:\n  routers:\n    dns: {}\n"), f("tree/sub/c.yaml", "{}\n"), f("tree/sub/deeper/z.yml", ""),
    f("tree/.hidden.yml", ""), f("tree/.hid/d.yml", ""), f("tree/x.txt", ""), f("tree/UP.YML", ""),
    d("tree/dir.yml"), f("tree/dir.yml/e.yml", ""), f("tree/manager.yml", ""), f("tree/caf\u00e9.yml", ""),
    f("tree/sp ace.yaml", ""), ln("tree/link.yml", "<CFG>/a.yml"), ln("tree/broken.yml", "<CFG>/nope.yml"),
    f("backups/old.yml", ""), f("cache/x.yml", ""), f("geoip/g.yml", ""), f("agents.yml", "agents: []\n"),
    f("notifications.yml", "[]\n"), f("templates.yml", ""), f("dashboard.yml", ""), f("own.yml", ""),
]
TREES = {
    "none": [],
    "files": FILES,
    "symdir": FILES + [d("other"), f("other/o.yml", ""), ln("tree/sd", "<CFG>/other")],
    "locked": FILES + [d("tree/locked"), f("tree/locked/l.yml", ""), {"path": "tree/locked", "mode": 0o200}],
    "empty-dir": [d("tree")],
    "dir-link": [d("real"), f("real/r.yml", ""), ln("tree", "<CFG>/real")],
}
NAME_FILES = {
    "plain": R + "    web: {}\n    api@file: {}\n    '2fauth': {}\n    2fa-app: {}\n    \"quoted\": {}\ntcp:\n  routers:\n    web: {}\n"
             "    db: {}\nudp:\n  routers:\n    dns: {}\n",
    "templates": R + "    \"{{ env `NAME` }}-web\": {}\n    app-{{ .Name }}: {}\n",
    "unicode": R + "    caf\u00e9: {}\n    \"a b\": {}\n    emoji-\U0001f600: {}\n",
    "empty": "", "comment": "# nothing\n", "list-root": "- a\n", "scalar-root": "x\n",
    "http-null": "http:\ntcp:\n  routers:\n    t: {}\n", "routers-null": R.rstrip("\n") + "\nudp: {routers: null}\n",
    "no-routers": "http:\n  services: {}\n",
    "int-key": R + "    123: {}\n", "bool-key": R + "    true: {}\n", "null-key": R + "    ~: {}\n",
    "float-key": R + "    1e3: {}\n", "date-key": R + "    2025-01-02: {}\n", "yes-key": R + "    yes: {}\n",
    "merge": "base: &b {x: {}}\nhttp:\n  routers:\n    <<: *b\n    y: {}\n",
    "alias-routers": "r: &r {x: {}}\nhttp:\n  routers: *r\n",
    "merge-http": "base: &b {routers: {x: {}}}\nhttp:\n  <<: *b\n",
    "merge-root": "base: &b {http: {routers: {x: {}}}}\n<<: *b\n",
    "routers-list": R + "    - a\n", "routers-str": "http:\n  routers: x\n", "http-str": "http: x\n",
    "http-empty-str": "http: ''\n", "broken": "http: [\n", "tabs": "http:\n\trouters: {}\n",
    "dup": R + "    a: {}\n    a: {}\n", "bom": "\ufeff" + R + "    a: {}\n", "crlf": "http:\r\n  routers:\r\n    a: {}\r\n",
    "anchor-key": R + "    &k web: {}\n", "complex-key": R + "    ? [a]\n    : {}\n",
    "dotted": R + "    .hidden: {}\n    v1.2.3: {}\n    -dash: {}\n    _u: {}\n",
}
DYN = {"single": "dynamic.yml"}
CTJ = {"Content-Type": "application/json"}


def ok(body, headers=None, status=200):
    h = dict(CTJ)
    h.update(headers or {})
    return {"status": status, "headers": h, "body": body}


def page_url(proto, page=1, base=URL, kind="routers"):
    return f"{base}/api/{proto}/{kind}?per_page=1000" + (f"&page={page}" if page > 1 else "")


def routers_script(http=None, tcp=None, udp=None, base=URL):
    out = {}
    for proto, spec in (("http", http), ("tcp", tcp), ("udp", udp)):
        if spec is None:
            spec = ok("[]")
        if isinstance(spec, dict) and "pages" in spec:
            for i, p in enumerate(spec["pages"], 1):
                if p is not None:
                    out[page_url(proto, i, base)] = p
        else:
            out[page_url(proto, 1, base)] = spec
    return out


H1 = '[{"name": "web@file", "rule": "Host(`a`)", "status": "enabled"}, {"name": "b@docker", "x": 1.5}]'
SCRIPTS = {
    "ok": routers_script(ok(H1), ok('[{"name": "db@file"}]'), ok("[]")),
    "pages": routers_script({"pages": [ok('[{"n": 1}]', {"X-Next-Page": "2"}), ok('[{"n": 2}]', {"X-Next-Page": "3"}),
                                       ok('[{"n": 3}]')]}, ok('[{"t": 1}]', {"X-Next-Page": "1"})),
    "pages-skip": routers_script({"pages": [ok('[{"n": 1}]', {"x-next-page": "03"}), None, ok('[{"n": 3}]', {"X-Next-Page": "0"})]}),
    "pages-empty": routers_script({"pages": [ok('[{"n": 1}]', {"X-Next-Page": "2"}), ok('[]', {"X-Next-Page": "3"})]}),
    "pages-space": routers_script({"pages": [ok('[{"n": 1}]', {"X-Next-Page": " 2"}), ok('[{"n": 2}]')]}),
    "pages-text": routers_script({"pages": [ok('[{"n": 1}]', {"X-Next-Page": "two"}), ok('[{"n": 2}]')]}),
    "pages-big": routers_script({"pages": [ok('[{"n": 1}]', {"X-Next-Page": "99999999999999999999999"})]}),
    "pages-partial": routers_script({"pages": [ok('[{"n": 1}]', {"X-Next-Page": "2"}), {"status": 500, "reason": "Internal Server Error"}]}),
    "pages-partial-raise": routers_script({"pages": [ok('[{"n": 1}]', {"X-Next-Page": "2"}), {"raise": "timeout"}]}),
    "pages-dict": routers_script({"pages": [ok('[{"n": 1}]', {"X-Next-Page": "2"}), ok('{"late": true}')]}),
    "pages-bad-json": routers_script({"pages": [ok('[{"n": 1}]', {"X-Next-Page": "2"}), ok("<html>")]}),
    "pages-many": routers_script({"pages": [ok(f'[{{"n": {i}}}]', {"X-Next-Page": str(i + 1)}) for i in range(1, 56)]}),
    "down": routers_script({"raise": "refused"}, {"raise": "refused"}, {"raise": "timeout"}),
    "tcp-down": routers_script(ok(H1), {"raise": "timeout"}, ok("[]")),
    "e500": routers_script({"status": 500, "reason": "Internal Server Error", "body": "oops"}, ok("[]"), ok("[]")),
    "e404": {},
    "redirect": routers_script({"status": 302, "headers": {"Location": "http://elsewhere/"}}, {"status": 301}, ok("[]")),
    "non-list": routers_script(ok('{"a": 1, "b": [true, null]}'), ok("0"), ok('""')),
    "scalars": routers_script(ok('"x"'), ok("5"), ok("true")),
    "falsy": routers_script(ok("{}"), ok("false"), ok("null")),
    "html": routers_script(ok("<html>", {"Content-Type": "text/html"}), ok("", {}), ok(" \n ")),
    "truncated": routers_script(ok('[{"a": '), ok("[1,]"), ok("{'a': 1}")),
    "nan": routers_script(ok('[{"x": NaN}]')),
    "nan-bad": routers_script(ok('[{"x": NaN')),
    "inf-number": routers_script(ok('[{"x": 1e400}]')),
    "big-int": routers_script(ok('[{"x": 123456789012345678901234567890, "y": -0, "z": 1E2, "w": 0.1e-6}]')),
    "dup-keys": routers_script(ok('[{"b": 1, "a": 2, "b": 3}]')),
    "unicode": routers_script(ok('[{"n": "caf\u00e9 \\u00e9 \U0001f600 \\u2028 \\ud83d\\ude00", "c": "\\u0000"}]')),
    "surrogate": routers_script(ok('[{"n": "\\ud800"}]')),
    "deep": routers_script(ok("[" * 300 + "]" * 300)),
    "text-ascii": routers_script(ok('[{"t": 1}]', {"Content-Type": "text/plain"})),
    "text-utf8": routers_script(ok('[{"t": "\u00e9"}]', {"Content-Type": "text/plain"})),
    "charset-utf16": routers_script(ok('[{"t": 1}]', {"Content-Type": "application/json; charset=utf-16"})),
    "charset-latin": routers_script(ok('[{"t": "\u00e9"}]', {"Content-Type": "application/json; charset=\"ISO-8859-1\""})),
    "charset-utf8": routers_script(ok('[{"t": "\u00e9"}]', {"Content-Type": "application/json;charset=UTF-8"})),
    "no-ctype": routers_script(ok('[{"t": "\u00e9"}]', {"Content-Type": ""}), ok("[]", {"Content-Type": ""}), ok("[1]", {"Content-Type": ""})),
    "bom": routers_script(ok("\ufeff[]")),
    "ws": routers_script(ok(' \n\t[1] \r\n'), ok("[1] x")),
}
DETAIL_OK = {f"{URL}/api/http/routers/app@file": ok('{"name": "app@file", "rule": "Host(`a`)"}'),
             f"{URL}/api/tcp/routers/db@file": ok('{"name": "db@file"}'),
             f"{URL}/api/udp/routers/dns@file": ok('{"name": "dns@file"}'),
             f"{URL}/api/http/routers/list": ok("[1, 2]"), f"{URL}/api/http/routers/str": ok('"x"'),
             f"{URL}/api/http/routers/zero": ok("0"), f"{URL}/api/http/routers/null": ok("null"),
             f"{URL}/api/http/routers/empty": ok("[]"), f"{URL}/api/http/routers/html": ok("<html>"),
             f"{URL}/api/http/routers/down": {"raise": "refused"},
             f"{URL}/api/http/routers/moved": {"status": 302, "headers": {"Location": "http://x/"}},
             f"{URL}/api/http/routers/nan": ok('{"x": NaN}'),
             f"{URL}/api/http/routers/a%20b%2Fc%3Fd%23e%25f%3A%2B%21%24%26%27%28%29%2A%2C%3B%3D": ok('{"odd": 1}'),
             f"{URL}/api/http/routers/..%2F..%2Foverview": ok('{"hit": "traversal"}'),
             f"{URL}/api/http/routers/caf%C3%A9": ok('{"name": "caf\u00e9"}')}

REQ = []


def add(name, path, tree="none", script=None, method="GET", headers=None, callers=("session",), settings=("single",)):
    REQ.append({"name": name, "path": path, "tree": tree, "script": script or {}, "method": method,
                "headers": headers or {}, "callers": callers, "settings": settings})


PATH_SETTINGS = ("single", "multi", "path-env", "path-empty", "path-space", "default", "paths-blank", "dir", "dir-slash",
                 "dir-missing", "dir-own", "dir-rel", "dir-glob", "dir-dots", "dir-file")
for tree in TREES:
    add(f"configs-{tree}", "/api/configs", tree, settings=PATH_SETTINGS)
    add(f"names-{tree}", "/api/manager/router-names", tree, settings=PATH_SETTINGS)
add("configs-callers", "/api/configs", "files", callers=("key", "anon", "badkey", "german"), settings=("single", "dir"))
add("configs-head", "/api/configs", "files", method="HEAD", settings=("dir",))
add("configs-de", "/de/api/configs", "files", settings=("dir",))
for name, text in NAME_FILES.items():
    add(f"names-file-{name}", "/api/manager/router-names", [f("dynamic.yml", text)], settings=("single",))
    add(f"names-dir-{name}", "/api/manager/router-names", [d("tree"), f("tree/a.yml", text), f("tree/b.yml", R + "    late: {}\n")],
        settings=("dir",))
add("names-missing-file", "/api/manager/router-names", [], settings=("path-env", "default"))
add("names-dir-as-file", "/api/manager/router-names", [d("tree/b.yml")], settings=("path-env",))
add("names-locked-file", "/api/manager/router-names", [d("tree"), f("tree/b.yml", R + "    a: {}\n"), {"path": "tree/b.yml", "mode": 0o200}],
    settings=("path-env",))
add("names-locked-dir", "/api/manager/router-names", [d("tree"), f("tree/b.yml", R + "    a: {}\n"), {"path": "tree", "mode": 0o200}],
    settings=("path-env",))
add("names-link", "/api/manager/router-names", [f("a.yml", R + "    viaLink: {}\n"), d("tree"), ln("tree/b.yml", "<CFG>/a.yml")],
    settings=("path-env",))
for q in ("server=", "server=%20%20", "server=nope", "server=%zz", "server=a;b", "x=1&server=", "server=%C3%A9", "server=+"):
    add(f"names-q-{q}", f"/api/manager/router-names?{q}", [f("dynamic.yml", NAME_FILES["plain"])], settings=("single",))
add("names-callers", "/api/manager/router-names", [f("dynamic.yml", NAME_FILES["plain"])], callers=("key", "anon", "badkey"),
    settings=("single",))

TRAEFIK_SETTINGS = ("single", "creds", "creds-user", "creds-int", "creds-latin", "creds-env", "insecure", "insecure-space",
                    "api-ftp", "api-env-bad", "api-env-space", "api-env", "api-upper", "api-sub", "api-userinfo", "api-https")
for name, script in SCRIPTS.items():
    settings = TRAEFIK_SETTINGS if name in ("ok", "pages", "down") else ("single",)
    add(f"routers-{name}", "/api/traefik/routers", script=script, settings=settings)
add("routers-sub", "/api/traefik/routers", script=routers_script(ok(H1), base=URL + "/sub/"), settings=("api-sub",))
add("routers-https", "/api/traefik/routers", script=routers_script(ok(H1), base="https://traefik.test"), settings=("api-https",))
add("routers-callers", "/api/traefik/routers", script=SCRIPTS["ok"], callers=("key", "anon", "badkey"), settings=("single", "authoff"))
add("routers-unreadable", "/api/traefik/routers", script=SCRIPTS["ok"], callers=("anon",), settings=("unreadable-open",))
add("detail-unreadable", "/api/traefik/router/http/app@file", script=DETAIL_OK, callers=("anon",), settings=("unreadable-open",))
add("routers-head", "/api/traefik/routers", script=SCRIPTS["ok"], method="HEAD")
add("routers-query", "/api/traefik/routers?x=1&y", script=SCRIPTS["ok"])
DETAILS = ["http/app@file", "HTTP/app@file", "Http/app@file", "ftp/app@file", "tcp/db@file", "TCP/db@file", "udp/dns@file",
           "UdP/dns@file", "http/list", "http/str", "http/zero", "http/null", "http/empty", "http/html", "http/down",
           "http/moved", "http/nan", "http/missing", "http/.", "http/..", "http/%2e", "http/%2E%2e", "tcp/..", "x/.",
           "http/a%20b%2Fc%3Fd%23e%25f:+!$&'()*,;=", "http/..%2F..%2Foverview", "http/%2e%2e%2f%2e%2e%2foverview",
           "http/x%2F..%2F..%2F..%2Fversion", "http/a%3Fb", "http/a%23b", "http/a%25252e", "http/caf%C3%A9", "http/caf\u00e9",
           "http/a/b", "http/a//b", "http/a/", "http/./x", "http/x/..", "http/~u", "http/a@b@c"]
for p in DETAILS:
    add(f"detail-{p}", f"/api/traefik/router/{p}", script=DETAIL_OK, settings=("single", "creds"))
add("detail-callers", "/api/traefik/router/http/app@file", script=DETAIL_OK, callers=("key", "anon", "badkey", "german"))
add("detail-dot-anon", "/api/traefik/router/http/..", script=DETAIL_OK, callers=("anon",))
add("detail-head", "/api/traefik/router/http/app@file", script=DETAIL_OK, method="HEAD")
add("detail-api-ftp", "/api/traefik/router/http/app@file", script=DETAIL_OK, settings=("api-ftp", "api-env-bad", "api-sub", "api-upper"))


def spec(i, **kw):
    out = {"id": i}
    out.update(kw)
    return out


ENTRY_LAST = {"source": "ping", "latency_ms": 12.5, "status_code": 200, "via_target": True, "unverified": False,
              "servers": ["http://a:80"], "down_servers": [], "self": None, "at": 1766100000}
STATE = {
    "routes": {
        "host|web": {"state": "up", "fails": 0, "name": "web", "last": ENTRY_LAST},
        "host|pend": {"state": "up", "fails": 1, "last": {"source": "ping", "error": spec("Connection refused")}},
        "host|down": {"state": "down", "fails": 2, "last": {"source": "servers",
                      "error": spec("%(url)s is not an allowed address", params={"url": "http://x"})}},
        "host|plural": {"state": "degraded", "fails": "3", "last": {"note": spec("%(num)d server is down", plural="%(num)d servers are down", n=2)}},
        "host|plural1": {"state": "degraded", "fails": 0, "last": {"note": spec("%(num)d server is down", plural="%(num)d servers are down", n=1)}},
        "host|ctx": {"state": None, "last": {"error": spec("Internal", ctx="provider"), "note": "plain note"}},
        "host|nested": {"state": 5, "fails": 2.7, "last": {"error": spec("Route check failed: %(reason)s",
                        params={"reason": spec("Connection timed out")}), "source": ""}},
        "host|badfmt": {"fails": True, "last": {"error": spec("%(missing)s here", params={"other": 1}),
                        "note": spec("%(n)d items", params={"n": "x"})}},
        "host|nospec": {"last": {"error": {"no": "id"}, "note": {"id": 5}}},
        "host|x|y": {"state": "up", "last": "notadict"},
        "host|": {"state": "up"},
        "legacy": {"state": "up", "fails": None},
        "a1|agentroute": {"state": "down", "fails": 4, "last": {"source": "ping"}},
        "a2|other": {"state": "up"},
        "host|notdict": [1, 2],
        "host|str": "x",
        "host|falsy": {"state": "", "fails": 0, "last": {"source": False, "error": ""}},
        "host|zero": {"state": 0, "last": {"source": 0}},
        "web": {"state": "pending"},
    },
    "routes_meta": {"checked_at": 1766099990, "last_run": 1766099990.5, "enabled": True},
    "certs": {"x": 1},
}
STATES = {
    "missing": None, "empty": "", "truncated": '{"routes": {"host|a": {"state": "up"', "list": "[1, 2]",
    "not-json": "routes: {}", "bom": "\ufeff" + json.dumps(STATE), "valid": json.dumps(STATE),
    "routes-list": json.dumps({"routes": [1], "routes_meta": [2]}), "meta-float": json.dumps({"routes": {}, "routes_meta": {"checked_at": 1.5}}),
    "meta-str": json.dumps({"routes": {}, "routes_meta": {"checked_at": "soon"}}),
    "dup": '{"routes": {"host|a": {"state": "up"}, "host|a": {"state": "down"}}, "routes": {"host|b": {"state": "up"}}}',
    "nan": '{"routes": {"host|a": {"state": "up", "last": {"latency_ms": NaN}}}}', "nan-bad": '{"routes": NaN',
    "surrogate": '{"routes": {"host|\\ud800": {"state": "up"}}}', "deep": '{"routes": ' + "[" * 300 + "]" * 300 + "}",
    "fails-text": json.dumps({"routes": {"host|a": {"state": "up", "fails": "x"}}}),
    "fails-list": json.dumps({"routes": {"host|a": {"state": "up", "fails": [1]}}}),
    "fails-big": '{"routes": {"host|a": {"state": "up", "fails": 1e400}}}',
    "fails-bigint": '{"routes": {"host|a": {"state": "up", "fails": 123456789012345678901234567890}}}',
    "fails-space": json.dumps({"routes": {"host|a": {"state": "up", "fails": " 2 "}}}),
    "spec-params-list": json.dumps({"routes": {"host|a": {"last": {"error": spec("x %(a)s", params=[1])}}}}),
    "spec-params-dict": json.dumps({"routes": {"host|a": {"last": {"error": spec("x %(a)s", params={"a": [1]})}}}}),
    "spec-n-float": json.dumps({"routes": {"host|a": {"last": {"note": spec("%(num)d x", plural="%(num)d xs", n=2.0)}}}}),
    "spec-n-true": json.dumps({"routes": {"host|a": {"last": {"note": spec("%(num)d x", plural="%(num)d xs", n=True)}}}}),
    "spec-plural-int": json.dumps({"routes": {"host|a": {"last": {"note": spec("x", plural=5, n=2)}}}}),
    "spec-ctx-int": json.dumps({"routes": {"host|a": {"last": {"note": spec("x", ctx=5)}}}}),
    "spec-params-empty": json.dumps({"routes": {"host|a": {"last": {"note": spec("100%", params={})}}}}),
    "spec-float-param": json.dumps({"routes": {"host|a": {"last": {"note": spec("%(v)s and %(w).1f", params={"v": 0.1, "w": 2})}}}}),
    "big-values": '{"routes": {"host|a": {"state": "up", "last": {"at": 123456789012345678901234567890, "latency_ms": 1e-7}}}}',
    "inf-value": '{"routes": {"host|a": {"state": "up", "last": {"latency_ms": 1e400}}}}',
}
AGENTS = {
    "ok": "agents:\n- {id: a1, name: A, url: 'http://a'}\n- {id: '5', name: Five, url: 'http://f'}\n- {id: '', name: x, url: yy}\n"
          "- {name: noid, url: u}\n- {id: a2, name: '', url: z}\n- just-a-string\n- {id: a3, name: Nn, url: ''}\n",
    "int-id": "agents:\n- {id: 5, name: A, url: 'http://a'}\n",
    "bool-url": "agents:\n- {id: a1, name: A, url: y}\n",
    "date-id": "agents:\n- {id: 2025-01-01, name: A, url: 'http://a'}\n",
    "broken": "agents: [\n", "empty": "", "null": "agents:\n", "not-list": "agents: {a1: 1}\n", "scalar-root": "x\n",
    "tabs-int": "agents:\n- {id: a1, name: A, url: 'http://a', provider_tabs_seen: 5}\n",
    "tabs-list": "agents:\n- {id: a1, name: A, url: 'http://a', provider_tabs_seen: [docker]}\n",
    "name-int": "agents:\n- {id: a1, name: 7, url: 'http://a'}\n",
    "alias": "agents:\n- &x {id: a1, name: A, url: 'http://a'}\n- *x\n",
}


def state_tree(name):
    v = STATES[name]
    return [] if v is None else [f("monitor.json", v)]


for name in STATES:
    add(f"health-{name}", "/api/routes/health", state_tree(name), settings=("single",))
    add(f"health-de-{name}", "/api/routes/health", state_tree(name), callers=("german",), settings=("single",))
for setting in ("health-off", "health-text", "health-odd", "health-word", "health-float", "health-inf", "health-null"):
    add(f"health-s-{setting}", "/api/routes/health", state_tree("valid"), settings=(setting,))
for fname, fpath, ftree, fscript in (("configs", "/api/configs", "files", None),
                                     ("names", "/api/manager/router-names", [f("dynamic.yml", NAME_FILES["plain"])], None),
                                     ("routers", "/api/traefik/routers", "none", SCRIPTS["ok"]),
                                     ("health", "/api/routes/health", state_tree("valid"), None)):
    add(f"fallback-{fname}", fpath, ftree, script=fscript, callers=("session", "key", "anon", "badkey"),
        settings=FALLBACK_SETTINGS)
add("health-dir", "/api/routes/health", [d("monitor.json")], settings=("single",))
add("health-locked", "/api/routes/health", [f("monitor.json", json.dumps(STATE)), {"path": "monitor.json", "mode": 0o200}],
    settings=("single",))
for aname, text in AGENTS.items():
    for q in ("a1", "5", "nope"):
        add(f"health-agent-{aname}-{q}", f"/api/routes/health?agent_id={q}", state_tree("valid") + [f("agents.yml", text)],
            settings=("single",))
for q in ("a1", "nope", "%20", "", "host", "%20a1%20", "a;b", "%zz", "a1&agent_id=nope", "%C3%A9"):
    add(f"health-q-{q}", f"/api/routes/health?agent_id={q}", state_tree("valid") + [f("agents.yml", AGENTS["ok"])],
        settings=("single",))
for q in ("a1", "nope"):
    add(f"health-legacy-{q}", f"/api/routes/health?agent_id={q}", state_tree("valid"), settings=("legacy-agents", "legacy-empty", "single"))
add("health-callers", "/api/routes/health", state_tree("valid"), callers=("key", "anon", "badkey"), settings=("single",))
add("health-unreadable", "/api/routes/health", state_tree("valid"), callers=("anon",), settings=("unreadable-open",))
add("health-head", "/api/routes/health", state_tree("valid"), method="HEAD")


cases = []
for req in REQ:
    for setting in req["settings"]:
        for caller in req["callers"]:
            TREE[:] = [] if isinstance(req["tree"], str) and req["tree"] == "none" else (
                TREES[req["tree"]] if isinstance(req["tree"], str) else req["tree"])
            OUTBOUND["script"] = req["script"]
            OUTBOUND["sent"] = []
            try:
                c = run(setting, caller, (req["name"], req["method"], req["path"], None, None))
            finally:
                _restore_modes()
            c["tree"] = [{"path": "dynamic.yml", "file": DEFAULT_DYNAMIC}] + list(TREE)
            c["cfg"] = True
            c["unordered"] = req["path"].startswith("/api/manager/router-names")
            c["resp_body"] = c["resp_body"].replace(C, "<CFG>")
            if c["unordered"] and c["status"] == 200 and c["resp_body"].startswith("["):
                c["resp_body"] = json.dumps(sorted(json.loads(c["resp_body"])), separators=(",", ":")) + "\n"
            c["logs"] = [[lvl, msg.replace(C, "<CFG>")] for lvl, msg in c["logs"]]
            cases.append(c)
OUTBOUND.clear()
problems = harness.mark(cases, HERE, "views", "--draft" in sys.argv)
if problems:
    sys.exit("\n".join(problems))

meta_settings = {}
for k, v in SETTINGS.items():
    if k == "_pop":
        continue
    meta_settings[k] = {"yaml": v["yaml"], "env": {ek: ev.replace(C, "<CFG>") for ek, ev in v["env"].items()}}
for c in cases:
    if c["setting"] == "_pop":
        raise SystemExit("internal")
meta = {"dns": {}, "new_password": "", "env": {"BACKUP_DIR": "<CFG>/backups"}, "now": NOW,
        "secret_key": os.environ["SECRET_KEY"], "otp_key": OTP_KEY, "settings": meta_settings, "inactivity_minutes": 30,
        "trusted_proxies": os.environ["TRUSTED_PROXIES"]}
blob = json.dumps({"meta": meta, "cases": cases}, sort_keys=True, ensure_ascii=False, indent=0).encode() + b"\n"
blob = blob.replace(str(TMP).encode(), b"<TMP>")
target = HERE / "views.json.gz"
shutil.rmtree(TMP, ignore_errors=True)
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}")
    sys.exit(0)
buf = io.BytesIO()
with gzip.GzipFile(fileobj=buf, mode="wb", mtime=0, filename="") as gz:
    gz.write(blob)
target.write_bytes(buf.getvalue())
print(len(cases), "cases,")
