import gzip
import io
import json
import mimetypes
import os
import shutil
import sys
from pathlib import Path
from urllib.parse import unquote_to_bytes

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
os.environ["TM_VIEWS_PREFIX"] = "tm-assets-"
os.environ["TM_VIEWS_SECRET_KEY"] = "assets-corpus-secret-key-0123456789abcdef"
sys.path.insert(0, str(HERE.parents[1] / "viewtest"))

import harness  # noqa: E402
from harness import BASE, CALLERS, CFG, CSRF, KEY, NOW, OTP_KEY, ROOT, SESSIONS, SETTINGS, TMP  # noqa: E402

from core import env as env_mod  # noqa: E402

tm = harness.tm
os.umask(0o022)
C = str(CFG)
TYPES = json.loads((HERE.parent / "types.json").read_text())["types"]
db = mimetypes.MimeTypes()
db.types_map = ({}, {ext: kind.split(";")[0] for ext, kind in TYPES.items()})
mimetypes.guess_type = db.guess_type
tm.app.static_folder = str(CFG / "static")

STAMP = 1766000000250000000
TEXT = "0123456789abcdefghij"
FILES = {
    "js/core.js": TEXT, "js/dir.js/inner.js": "inner", "css/app.css": "body{}", "icons/icon.png": "png", "world-map.svg": "<svg/>",
    "api.html": "<p>api", "openapi.yaml": "openapi: 3\n", "vendor/monaco-themes/GitHub Light.json": '{"base": "vs"}', "sw.js": "sw",
    "fonts/a.woff2": "font", "fonts/B.TTF": "ttf", "UPPER.CSS": "x", "noext": "plain", ".hidden": "dot", "..odd.png": "dots", "a.tar.xml": "<a/>",
    "empty.css": "", "big.txt": "line of text\n" * 20000, "a.b/c.d": "nested", "back\\slash.js": "x", "50%.js": "percent",
    "caf\u00e9.js": "name", "pack.svgz": "z", "x.js.gz": "gz", 'quo"te.js': "q", "nl\n.js": "n", "de/x.js": "language name",
}
TREE = [{"path": "outside.txt", "file": "outside static"}, {"path": "static/links", "dir": True},
        {"path": "static/links/inside.js", "link": "../js/core.js"}, {"path": "static/links/folder", "link": "../css"},
        {"path": "static/links/loop", "link": "loop"}, {"path": "static/links/gone.js", "link": "missing.js"}]
TREE += [{"path": "static/" + name, "file": text, "mtime": STAMP} for name, text in FILES.items()]
ESCAPES = [{"path": "static/links/file.txt", "link": "../../outside.txt"}, {"path": "static/links/up", "link": "../.."},
           {"path": "static/links/abs.txt", "link": "<CFG>/outside.txt"}]
_orig_reset = harness.reset
RAW = [""]
PEER = [""]
SEEN = {}


def _reset(spec, rates=None):
    for p in CFG.iterdir():
        if p.name not in (".secret_key", ".otp_key"):
            shutil.rmtree(p) if p.is_dir() and not p.is_symlink() else p.unlink()
    (CFG / "dynamic.yml").write_text("http:\n  routers: {}\n")
    _orig_reset(spec, rates)
    for e in TREE + ESCAPES:
        p = CFG / e["path"]
        p.parent.mkdir(parents=True, exist_ok=True)
        if e.get("dir"):
            p.mkdir(exist_ok=True)
        elif e.get("link"):
            os.symlink(e["link"].replace("<CFG>", C), p)
        else:
            p.write_text(e["file"])
            if e.get("mtime"):
                os.utime(p, ns=(e["mtime"], e["mtime"]))
    env_mod.BASE_PATH = env_mod.base_path()
    tm.app.config["APPLICATION_ROOT"] = env_mod.BASE_PATH or "/"
    tm.app.config["SESSION_COOKIE_SECURE"] = os.environ.get("COOKIE_SECURE", "false").lower() == "true"


harness.reset = _reset
inner = tm.app.wsgi_app
DROP = {"set-cookie", "vary", "date", "content-type"}


def outer(environ, start_response):
    path, _, query = RAW[0].partition("?")
    environ["PATH_INFO"], environ["QUERY_STRING"] = unquote_to_bytes(path).decode("latin-1"), query

    if PEER[0]:
        environ["REMOTE_ADDR"] = PEER[0]

    def start(status, headers, exc_info=None):
        SEEN.clear()
        SEEN.update({k: v for k, v in headers if k.lower() not in DROP})
        return start_response(status, headers, exc_info)
    app = tm._BasePathMiddleware(inner, env_mod.BASE_PATH) if env_mod.BASE_PATH else inner
    return app(environ, start)


tm.app.wsgi_app = outer
SETTINGS.clear()
CALLERS.clear()
SESSIONS.clear()
cases = []


def register(table, prefix, value):
    for name, known in table.items():
        if known == value:
            return name
    name = f"{prefix}{len(table)}"
    table[name] = value
    return name


AUTH = {"authenticated": True, "epoch": 2, "last_active": NOW - 60, "csrf_token": CSRF, "auth_method": "password"}


def case(target, method="GET", yaml=BASE, env=None, session=None, headers=None, differs=False, peer=""):
    setting = register(SETTINGS, "s", {"yaml": yaml, "env": dict(env or {})})
    caller = register(CALLERS, "c", (register(SESSIONS, "v", session), dict(headers or {})))
    RAW[0], PEER[0] = target, peer
    c = harness.run(setting, caller, ("", method, "/", None, None))
    c["request"] = f"{method} {target}"
    c["path"] = target
    h = dict(SEEN)
    if "ETag" in h:
        h["ETag"] = h["ETag"].rsplit("-", 1)[0] + "-*"
    if "Allow" in h:
        h["Allow"] = ", ".join(sorted(h["Allow"].split(", ")))
    c.update(resp_headers=h, cfg=True, peer=peer)
    c["resp_body"] = c["resp_body"].replace(C, "<CFG>")
    if differs:
        c.update(status=404, resp_ctype="text/html; charset=utf-8", resp_body=NOT_FOUND[0], resp_headers=NOT_FOUND[1])
    cases.append(c)
    return c


missing = case("/static/nothing.js")
NOT_FOUND = [missing["resp_body"], missing["resp_headers"]]
if missing["status"] != 404:
    sys.exit("a missing file is not a 404 any more")
for name in FILES:
    quoted = "".join(ch if ch.isalnum() and ch.isascii() or ch in "/._-" else "".join("%%%02X" % b for b in ch.encode()) for ch in name)
    case("/static/" + quoted)
    case("/static/" + quoted, method="HEAD")
PATHS = ["//static/nothing.js", "/static/", "/static", "/static/js", "/static/js/", "/static/js/core.js/", "/static/js/core.js/x", "/static/js//core.js",
         "/static//js/core.js", "/static///js//core.js", "//static/js/core.js", "/static/./js/core.js", "/static/js/./core.js",
         "/static/js/../css/app.css", "/static/js/%2e%2e/css/app.css", "/static/../static/js/core.js", "/static/..", "/static/.", "/static/../",
         "/static/../outside.txt", "/static/js/../../outside.txt", "/static/%2e%2e/outside.txt", "/static/%2E%2E%2Foutside.txt",
         "/static/..%2foutside.txt", "/static/js%2Fcore.js", "/static/%252e%252e/outside.txt", "/static/..%252foutside.txt",
         "/static/%2e%2e%2f%2e%2e%2fetc/passwd", "/static/%2Fetc/passwd", "/static//etc/passwd", "/static/%2F%2Fetc%2Fpasswd",
         "/static/..%5Coutside.txt", "/static/js%5Ccore.js", "/static/..%5c..%5coutside.txt", "/static/js/core.js%00", "/static/%00",
         "/static/js/core.js%00.png", "/static/..%00/outside.txt", "/static/js/core.js%0A", "/static/%0Ajs/core.js", "/static/js/core.js%20",
         "/static/" + "a" * 300, "/static/" + "a/" * 2100 + "x", "/static/JS/core.js", "/static/js/core.js?v=1.2", "/static/js/core.js?..",
         "/static/js/core.js;x", "/static/C:/x", "/static/~/x", "/static/links/inside.js", "/static/links/folder/app.css",
         "/static/links/loop", "/static/links/gone.js", "/static/links", "/static/js/dir.js", "/static/js/dir.js/inner.js",
         "/static/...", "/static/.../x", "/static/js/core.js/.", "/static/js/core.js/..", "/static/js/nothing/../core.js",
         "/de/static/js/core.js", "/static/de/x.js", "/de/static/de/x.js", "/STATIC/js/core.js", "/static/manifest.json/", "/static/x/../manifest.json"]
for p in PATHS:
    case(p)
for p in ("/static/links/file.txt", "/static/links/up/outside.txt", "/static/links/abs.txt"):
    if case(p, differs=True)["status"] != 404:
        sys.exit("a link out of the folder")
for h in ({"If-None-Match": "*"}, {"If-None-Match": '"x"'}, {"If-Modified-Since": "Wed, 17 Dec 2025 19:33:20 GMT"},
          {"If-Modified-Since": "Wed, 17 Dec 2025 19:33:19 GMT"}, {"Range": "bytes=0-3"}, {"Range": "bytes=5-"}, {"Range": "bytes=-5"},
          {"Range": "bytes=20-"}, {"Range": "bytes=0-1,3-4"}, {"Range": "bytes=0-3", "If-Range": '"x"'}, {"If-Match": '"x"'},
          {"Range": "bytes=2-4", "If-None-Match": "*"}):
    for method in ("GET", "HEAD"):
        case("/static/js/core.js", method=method, headers=h)
        case("/static/vendor/monaco-themes/GitHub%20Light.json", method=method, headers=h)
case("/static/big.txt", headers={"Range": "bytes=100000-250000"})
case("/static/js/core.js", headers={"Range": "lines"})
case("/static/js/core.js", headers={"If-Modified-Since": "yesterday"})

FORCED = BASE + "must_change_password: true\n"
FORCED_NEW = FORCED.replace("setup_complete: true", "setup_complete: false") + "otp_enabled: false\n"
WHO = {
    "nobody": {}, "key": {"headers": {"X-Api-Key": KEY}}, "badkey": {"headers": {"X-Api-Key": "tm_wrong"}}, "session": {"session": AUTH},
    "remembered": {"session": dict(AUTH, _permanent=True)}, "stale": {"session": dict(AUTH, epoch=1)},
    "forced": {"session": AUTH, "yaml": FORCED}, "forced-new": {"session": AUTH, "yaml": FORCED_NEW},
    "forced-remembered": {"session": dict(AUTH, _permanent=True), "yaml": FORCED},
    "forced-key": {"session": AUTH, "yaml": FORCED, "headers": {"X-Api-Key": KEY}},
    "forced-oidc": {"session": dict(AUTH, auth_method="oidc"), "yaml": FORCED},
    "forced-german": {"session": AUTH, "yaml": FORCED, "headers": {"Accept-Language": "de"}},
    "forced-admin": {"session": AUTH, "yaml": FORCED, "env": {"ADMIN_PASSWORD": "env-Pass-1"}},
    "authoff": {"yaml": BASE.replace("auth_enabled: true", "auth_enabled: false")},
    "secure": {"session": AUTH, "env": {"COOKIE_SECURE": "true"}},
    "away": {"headers": {"X-Forwarded-For": "198.51.100.4"}},
    "used-defaults": {"yaml": BASE + "route_check_interval: .inf\n"},
}
PLAIN = [("GET", "/nope"), ("POST", "/nope"), ("GET", "/api/nope"), ("DELETE", "/save"), ("GET", "/save"), ("HEAD", "/save"),
         ("POST", "/static/js/core.js"), ("OPTIONS", "/static/js/core.js"), ("OPTIONS", "/static/nothing"), ("POST", "/static/manifest.json"),
         ("OPTIONS", "/api/settings"), ("PATCH", "/api/settings"), ("OPTIONS", "/"), ("OPTIONS", "/login"), ("OPTIONS", "/nope"),
         ("GET", "/api//settings"), ("OPTIONS", "/api//settings"), ("POST", "/api//settings"), ("GET", "/static//js/core.js")]
for who, args in WHO.items():
    for method, target in PLAIN:
        case(target, method=method, **args)
    case("/static/js/core.js", **args)
MORE = ["/api/", "/api/routes/", "/login/", "/login//otp", "/login//otp/", "/setup//test-git", "/Login", "/%6cogin/x", "/api/routes/a//b/raw", "/xx/login",
        "/de/nope", "/de//api//settings", "//de/login", "/de", "/de/", "/fr/de/login", "/favicon.ico", "/robots.txt",
        "/nope?<script>", "/%3Cscript%3E", "/a%0Ab", "/a%00", "/.env", "/..", "/../etc/passwd", "/api/../login", "/caf%C3%A9",
        "/api/agents/proxy//b", "/api/agents/x%0Ay", "/api/crowdsec/decisions/abc", "/auth/oidc/", "/openapi.yaml/", "/static%2Fjs"]
for target in MORE:
    for method in ("GET", "POST", "OPTIONS", "HEAD"):
        case(target, method=method)
for method in ("TRACE", "PROPFIND", "PUT", "PATCH", "DELETE", "LONGMETHODNAME"):
    for target in ("/", "/nope", "/api/settings", "/static/js/core.js", "/api//settings"):
        case(target, method=method)
TWICE = "/api//settings"
for target in (TWICE, "/de" + TWICE, "/tm" + TWICE, "/tm/de" + TWICE, "//api//settings", "/tm//api//settings", "/tm", "/tm/nope", "/other", "/tmx/nope",
               "/tm/static/js/core.js", "/static/js/core.js", "/tm/static//js/core.js", "/tm/de/static/js/core.js", "/tm/static/nothing"):
    case(target, env={"BASE_PATH": "/tm"})
    case(target, method="OPTIONS", env={"BASE_PATH": "/tm"})
case("/a/b/de" + TWICE, env={"BASE_PATH": "/a/b/"})
case("/t%20m" + TWICE, env={"BASE_PATH": "/t m"})
for query in ("a=1&b=2", "a='x'", "", "next=/x?y=1", "q=%22%3C", "a=1;b=2", "u=http://x/"):
    case(TWICE + "?" + query)
for query in ('a="x"', "a=<b>", "a=[1]", "a=b|c", "a=^"):
    case(TWICE + "?" + query)
for target in ("/api//agents/a%20b", "/api//agents/%C3%A9", "/api//agents/a%22%3Cb%3E", "/api//agents/a%25b", "/api//agents/a%3Fb%23c", "/api//agents/a'b&c=d;e",
               "/api//agents/a[b]", "/api//agents/a:b@c+d,e!f$g(h)*~i", "/static//caf%C3%A9.js", "/static//..", "/static//../x", "/static//%2e%2e//x", "/static//a%5Cb"):
    case(target, method="PUT")
    case(target)
HOSTS = {"tm.test": False, "TM.Test": False, "tm.test:80": False, "tm.test:443": False, "tm.test:8443": False, "[::1]": False, "[::1]:5000": False,
         "[2001:db8::1]:443": False, "192.0.2.4:81": False, "tm.test.": False, "a-b.test": False, "a_b.test": True, "a b": True, "tm.test:": True,
         "tm.test:0": True, "tm.test:0080": True, "": True, "x/y": True, "a..b": True, "l" * 64 + ".test": True, "tm.test:65535": False, "tm.test:65536": True}
for host, proxy_only in HOSTS.items():
    case(TWICE, headers={"X-Forwarded-Host": host, "X-Forwarded-Proto": "https"} if host else {"X-Forwarded-Host": "a/b"})
    if host and not proxy_only:
        case(TWICE, headers={"Host": host})
for proto in ("https", "http", "", "https, http", "http,https", "HTTPS", "ftp", "javascript", '"https"'):
    case(TWICE, headers={"X-Forwarded-Proto": proto, "Host": "tm.test:443"})
case(TWICE, peer="203.0.113.9", headers={"X-Forwarded-Proto": "https", "X-Forwarded-Host": "evil.test", "Host": "tm.test"})
for headers in ({"Connection": "Upgrade", "Upgrade": "websocket"}, {"Connection": "keep-alive, upgrade", "Upgrade": "WebSocket"}, {"Upgrade": "websocket"}, {"Connection": "Upgrade", "Upgrade": "h2c"}):
    case(TWICE, headers=headers)
    case("/nope", headers=headers)
case("/nope%FF")

meta = {"dns": {}, "new_password": "", "env": {}, "now": NOW, "secret_key": os.environ["SECRET_KEY"], "otp_key": OTP_KEY, "settings": SETTINGS,
        "inactivity_minutes": 30, "trusted_proxies": os.environ["TRUSTED_PROXIES"]}
if problems := harness.mark(cases, HERE, "views", draft=True):
    sys.exit("\n".join(problems[:20]))
blob = json.dumps({"meta": meta, "tree": TREE + ESCAPES, "cases": cases}, sort_keys=True, ensure_ascii=False, indent=0).encode() + b"\n"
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
print(len(cases), "cases,", len(buf.getvalue()) >> 10, "KB")
