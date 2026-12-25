import gzip
import io
import json
import os
import re
import shutil
import sys
import time
from pathlib import Path
from urllib.parse import quote

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
os.environ["TM_VIEWS_PREFIX"] = "tm-dashboardapi-"
os.environ["TM_VIEWS_SECRET_KEY"] = "dashboardapi-corpus-secret-key-0123456789"
sys.path.insert(0, str(HERE.parents[1] / "viewtest"))

import harness  # noqa: E402
from harness import BASE, CALLERS, CFG, NOW, OTP_KEY, OUTBOUND, SETTINGS, TMP, run  # noqa: E402

import http.client  # noqa: E402
import socket  # noqa: E402

import requests  # noqa: E402
from requests.structures import CaseInsensitiveDict  # noqa: E402
from urllib3 import HTTPSConnectionPool  # noqa: E402
from urllib3.exceptions import MaxRetryError, NewConnectionError, ProtocolError, ReadTimeoutError  # noqa: E402

import werkzeug.utils  # noqa: E402

from core import env as env_mod  # noqa: E402
from core import settings as settings_mod  # noqa: E402
from core import updates  # noqa: E402

tm = harness.tm
werkzeug.utils.time = lambda: NOW
C = str(CFG)
os.umask(0o022)
env_mod.BACKUP_DIR = str(CFG / "backups")
STAMP = 1766000000.25
TREE = []
_orig_reset = harness.reset


def _reset(spec, rates=None):
    for p in CFG.iterdir():
        if p.is_dir() and not p.is_symlink():
            shutil.rmtree(p)
    _orig_reset(spec, rates)
    (CFG / "cache").mkdir(exist_ok=True)
    for e in TREE:
        p = CFG / e["path"]
        p.parent.mkdir(parents=True, exist_ok=True)
        if e.get("dir"):
            p.mkdir(exist_ok=True)
        elif e.get("link") is not None:
            os.symlink(e["link"].replace("<CFG>", C), p)
        else:
            p.write_bytes(e["bytes"].encode("latin-1") if "bytes" in e else e["file"].encode())
            os.utime(p, (STAMP, STAMP))
    updates._release_cache.clear()
    os.environ.setdefault("TRAEFIK_API_URL", "http://traefik.invalid")
    settings_mod._refused_logged.clear()


harness.reset = _reset
_mono = time.monotonic
STEP = [0]


def _monotonic():
    if sys._getframe(1).f_code.co_name != "api_ping":
        return _mono()
    STEP[0] += 1
    return 1000 + 0.0376 * STEP[0]


time.monotonic = _monotonic

SENT_HEADERS = ("Content-Type", "Authorization", "X-Title", "X-Priority", "X-Tags", "X-Api-Key")
RAISE = {
    "refused": lambda u: requests.exceptions.ConnectionError(ConnectionRefusedError(111, "Connection refused")),
    "reset": lambda u: requests.exceptions.ConnectionError(ConnectionResetError(104, "Connection reset by peer")),
    "closed": lambda u: requests.exceptions.ConnectionError(ProtocolError(
        "Connection aborted.", http.client.RemoteDisconnected("Remote end closed connection without response"))),
    "timeout": lambda u: requests.exceptions.ConnectTimeout("timed out"),
    "read_timeout": lambda u: requests.exceptions.ReadTimeout("Read timed out."),
    "dns": lambda u: requests.exceptions.ConnectionError(socket.gaierror(-2, "Name or service not known")),
}


def _github_error(kind, url):
    pool = HTTPSConnectionPool("api.github.com", 443)
    path = url.removeprefix("https://api.github.com")
    if kind == "read_timeout":
        return requests.exceptions.ReadTimeout(ReadTimeoutError(pool, path, "Read timed out. (read timeout=10)"))
    if kind in ("refused", "dns", "timeout", "no_route", "network"):
        return requests.exceptions.ConnectionError(MaxRetryError(pool, path, NewConnectionError(None, kind)))
    return RAISE[kind](url)


def _fake_send(self, request, **kw):
    verify = kw.get("verify", True)
    OUTBOUND["sent"].append({"method": request.method, "url": request.url, "body": request.body,
                             "headers": {k: request.headers[k] for k in SENT_HEADERS if k in request.headers},
                             "verify": verify is not False, "timeout": kw.get("timeout")})
    spec = OUTBOUND["script"].get(request.url)
    if spec and spec.get("raise"):
        raise (_github_error if "api.github.com" in request.url else lambda k, u: RAISE[k](u))(spec["raise"], request.url)
    r = requests.Response()
    r.url, r.request = request.url, request
    if spec is None:
        r.status_code, r.reason, r._content, r.headers = 404, "Not Found", b"", CaseInsensitiveDict()
    else:
        r.status_code, r.reason = spec["status"], spec.get("reason", "OK")
        r.headers = CaseInsensitiveDict(spec.get("headers", {}))
        r._content = spec["bytes"].encode("latin-1") if "bytes" in spec else spec.get("body", "").encode()
    r.raw = io.BytesIO(r._content)
    r.encoding = requests.utils.get_encoding_from_headers(r.headers)
    return r


requests.sessions.Session.send = _fake_send
for k in ("REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE", "HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy", "ALL_PROXY",
          "TRAEFIK_INSECURE_SKIP_VERIFY", "STATIC_CONFIG_PATH"):
    os.environ.pop(k, None)

SEEN = {}
inner = tm.app.wsgi_app
DROP = {"set-cookie", "vary", "date", "content-type"}


def outer(environ, start_response):
    kept = {}

    def start(status, headers, exc_info=None):
        kept["args"] = (status, headers)
        return lambda b: None
    result = inner(environ, start)
    body = b"".join(result)
    if hasattr(result, "close"):
        result.close()
    status, headers = kept["args"]
    SEEN.clear()
    SEEN.update({k: v for k, v in headers if k.lower() not in DROP})
    if dict(headers).get("Content-Type") == "image/png":
        body = body.decode("latin-1").encode()
        headers = [(k, v) for k, v in headers if k != "Content-Length"] + [("Content-Length", str(len(body)))]
    start_response(status, headers)
    return [body]


tm.app.wsgi_app = outer
SETTINGS.clear()
cases = []


def setting(extra="", env=None, full=None):
    spec = {"yaml": full if full is not None else BASE + "traefik_api_url: http://traefik:8080\n" + extra,
            "env": {k: v.replace("<CFG>", C) for k, v in (env or {}).items()}}
    for name, v in SETTINGS.items():
        if v == spec:
            return name
    name = f"s{len(SETTINGS)}"
    SETTINGS[name] = spec
    return name


def snapshot():
    out = {}
    for p in sorted(CFG.rglob("*")):
        rel = str(p.relative_to(CFG))
        if rel.split("/")[0] == ".locks" or rel in (".secret_key", ".otp_key", "notifications.yml", ".rate_limits.json", "manager.yml", "dynamic.yml") or rel.endswith(".lock"):
            continue
        if p.is_symlink():
            out[rel] = "link:" + os.readlink(p).replace(C, "<CFG>")
        elif p.is_dir():
            out[rel + "/"] = "dir:%o" % (p.stat().st_mode & 0o777)
        else:
            out[rel] = "%o:" % (p.stat().st_mode & 0o777) + p.read_bytes().decode("utf-8", "replace")
    return out


def case(name, path, st=None, caller="session", script=None, tree=(), headers=False, files=False, method="GET", body=None, ctype=None):
    TREE[:] = [{"path": "cache", "dir": True}, *tree]
    OUTBOUND["script"] = script or {}
    OUTBOUND["sent"] = []
    STEP[0] = 0
    c = run(st or setting(), caller, (name, method, path, body, ctype))
    c["tree"] = [dict(e) for e in TREE]
    c["sent"] = sorted(c["sent"], key=lambda s: s["url"])
    c["sent_any_order"] = True
    c["cfg"] = True
    c["latin1"] = c["resp_ctype"] == "image/png"
    if files:
        c["after_tree"] = snapshot()
    if headers:
        out = {k: v for k, v in SEEN.items()}
        fetched = c["sent"] and "jsdelivr" in c["sent"][0]["url"]
        for k in out:
            if k == "ETag":
                out[k] = "*" if fetched else re.sub(r'-\d+"$', "-*", out[k])
            elif k == "Last-Modified" and fetched:
                out[k] = "*"
        c["resp_headers"] = out
    cases.append(c)


CTJ = {"Content-Type": "application/json"}


def ok(obj, headers=None, raw=False):
    return {"status": 200, "headers": {**CTJ, **(headers or {})}, "body": obj if raw else json.dumps(obj, ensure_ascii=False)}


T = "http://traefik:8080"
EP = f"{T}/api/entrypoints?per_page=1000"
ALL = ("anon", "key", "badkey", "session", "session-nocsrf", "stale", "permanent", "german", "proxied")
ROUTES = {"overview": f"{T}/api/overview", "version": f"{T}/api/version", "entrypoints": EP, "ping": f"{T}/ping"}
OBJ = {"http": {"routers": {"total": 3, "warnings": 0}}, "features": {"tracing": "", "accessLog": True}, "providers": ["Docker", "File"]}
ANSWERS = {
    "object": ok(OBJ), "list": ok([{"name": "web", "address": ":80"}, {"name": "b", "x": None}]), "empty": ok({}), "empty-list": ok([]), "null": ok(None),
    "zero": ok(0), "false": ok(False), "true": ok(True), "string": ok("x"), "empty-string": ok(""), "number": ok(1.50), "big": ok("123456789012345678901234567890", raw=True),
    "unicode": ok({"n": "caf\u00e9 \u4f60 \U0001f600 <b>&'\""}), "nested": ok({"a": [{"b": [1, 2, {"c": None}]}]}), "dup": ok('{"a": 1, "a": 2}', raw=True),
    "broken": ok("{", raw=True), "html": {"status": 200, "headers": {"Content-Type": "text/html"}, "body": "<html>"}, "nobody": ok("", raw=True),
    "trailing": ok("{} x", raw=True), "text": {"status": 200, "headers": {"Content-Type": "text/plain"}, "body": "OK"},
    "noctype": {"status": 200, "body": '{"a": 1}'}, "s201": {"status": 201, "headers": CTJ, "body": "{}"}, "s204": {"status": 204, "reason": "No Content"},
    "s301": {"status": 301, "headers": {"Location": "https://traefik/x"}}, "s302": {"status": 302, "headers": {"Location": "/login"}},
    "s401": {"status": 401, "reason": "Unauthorized"}, "s404": {"status": 404, "reason": "Not Found"}, "s500": {"status": 500, "headers": CTJ, "body": '{"a": 1}'},
    "s503": {"status": 503}, "refused": {"raise": "refused"}, "timeout": {"raise": "timeout"}, "read-timeout": {"raise": "read_timeout"}, "reset": {"raise": "reset"},
    "dns": {"raise": "dns"},
}
ODD = {"nan": ok('{"a": NaN}', raw=True), "inf": ok("[Infinity]", raw=True), "surrogate": ok('{"a": "\\ud800"}', raw=True), "deep": ok("[" * 300 + "]" * 300, raw=True),
       "bom": ok("\ufeff{}", raw=True), "latin": {"status": 200, "headers": {"Content-Type": "text/plain"}, "body": '{"a": "\u00e9"}'}}
CONNS = {
    "auth": setting("traefik_api_user: admin\ntraefik_api_password: s3cret\n"), "user-only": setting("traefik_api_user: admin\n"),
    "pass-only": setting("traefik_api_password: s3cret\n"), "auth-latin": setting("traefik_api_user: \u00e9\ntraefik_api_password: p\u00e4\n"),
    "auth-wide": setting("traefik_api_user: \u4f60\ntraefik_api_password: x\n"), "skip": setting(env={"TRAEFIK_INSECURE_SKIP_VERIFY": "Yes"}),
    "skip-no": setting(env={"TRAEFIK_INSECURE_SKIP_VERIFY": "0"}),
    "slash": setting(full=BASE + "traefik_api_url: http://traefik:8080/\n"), "subpath": setting(full=BASE + "traefik_api_url: https://traefik/sub\n"),
    "v6": setting(full=BASE + "traefik_api_url: 'http://[::1]:8080'\n"),
}
ENV_BAD = setting(full=BASE, env={"TRAEFIK_API_URL": "ftp://traefik"})
for route in ("overview", "version", "entrypoints"):
    case(f"{route}-env-url", f"/api/traefik/{route}", ENV_BAD)
for route, url in ROUTES.items():
    p = f"/api/traefik/{route}"
    for caller in ALL:
        case(f"{route}-{caller}", p, caller=caller, script={url: ANSWERS["object"]})
        case(f"{route}-down-{caller}", p, caller=caller, script={url: ANSWERS["refused"]})
    for name, answer in ANSWERS.items():
        case(f"{route}-{name}", p, script={url: answer})
    for name, answer in ODD.items():
        case(f"{route}-{name}", p, script={url: answer})
    for name, st in CONNS.items():
        base = {"slash": f"{T}/", "subpath": "https://traefik/sub", "v6": "http://[::1]:8080"}.get(name, T)
        case(f"{route}-conn-{name}", p, st, script={url.replace(T, base): ANSWERS["object"]})
    case(f"{route}-head", p, script={url: ANSWERS["object"]}, method="HEAD")
    case(f"{route}-unreadable", p, setting(full="x: [\n"), script={url: ANSWERS["object"]})
    for bad in ("http://Traefik:8080", "http://u:p@traefik:8080", "http://traefik:8080/?x=1", "http://traefik:99999"):
        case(f"{route}-url-{bad}", p, setting(full=BASE + f"traefik_api_url: '{bad}'\n"))
    for bad in ("ftp://traefik", "traefik:8080", ""):
        case(f"{route}-url-{bad}", p, setting(full=BASE + f"traefik_api_url: '{bad}'\n"))
E1, E2 = [{"name": "a", "address": ":1"}], [{"name": "b", "address": ":2"}]
PAGES = {
    "two": {EP: ok(E1, {"X-Next-Page": "2"}), EP + "&page=2": ok(E2, {"X-Next-Page": "1"})},
    "second-down": {EP: ok(E1, {"X-Next-Page": "2"}), EP + "&page=2": {"raise": "refused"}},
    "second-500": {EP: ok(E1, {"X-Next-Page": "2"}), EP + "&page=2": {"status": 500}},
    "second-broken": {EP: ok(E1, {"X-Next-Page": "2"}), EP + "&page=2": ok("{", raw=True)},
    "second-object": {EP: ok(E1, {"X-Next-Page": "2"}), EP + "&page=2": ok({"a": 1})},
    "second-null": {EP: ok(E1, {"X-Next-Page": "2"}), EP + "&page=2": ok(None)},
    "second-empty": {EP: ok(E1, {"X-Next-Page": "2"}), EP + "&page=2": ok([], {"X-Next-Page": "3"})},
    "same": {EP: ok(E1, {"X-Next-Page": "1"})}, "text": {EP: ok(E1, {"X-Next-Page": "x"})},
}
for name, script in PAGES.items():
    case(f"entrypoints-pages-{name}", "/api/traefik/entrypoints", script=script)

GH = "https://api.github.com/repos/{}/releases/latest"
MGR, TFK, VER = GH.format("chr0nzz/traefik-manager"), GH.format("traefik/traefik"), f"{T}/api/version"
REL = {"tag_name": "v1.18.0", "html_url": "https://github.com/chr0nzz/traefik-manager/releases/tag/v1.18.0", "body": "## New\n<script>x</script> caf\u00e9", "assets": [1]}
TREL = {"tag_name": "v3.9.1", "html_url": "https://github.com/traefik/traefik/releases/tag/v3.9.1", "body": "t"}
GOOD = {MGR: ok(REL), TFK: ok(TREL), VER: ok({"Version": "3.9.0", "Codename": "x"})}
MV = "/api/manager/version"
for caller in ALL:
    case(f"mv-{caller}", MV, caller=caller, script=GOOD)
    case(f"mv-limited-{caller}", MV, caller=caller, script={**GOOD, MGR: {"status": 403}})
    case(f"mv-500-{caller}", MV, caller=caller, script={**GOOD, MGR: {"status": 500}})
RELEASES = {"object": ok(REL), "upper-v": ok({**REL, "tag_name": " V2.0 "}), "no-v": ok({**REL, "tag_name": "2.0"}), "vv": ok({**REL, "tag_name": "vv1"}),
            "tag-int": ok({**REL, "tag_name": 5}), "tag-null": ok({**REL, "tag_name": None}), "no-tag": ok({"html_url": REL["html_url"]}), "body-null": ok({**REL, "body": None}),
            "body-int": ok({**REL, "body": 7}), "empty": ok({}), "null": ok(None), "empty-list": ok([]), "url-null": ok({**REL, "html_url": None})}
for code in (201, 204, 301, 304, 400, 403, 404, 429, 500, 502, 503):
    RELEASES[f"s{code}"] = {"status": code}
for name, answer in RELEASES.items():
    case(f"mv-mgr-{name}", MV, script={**GOOD, MGR: answer})
    case(f"mv-tfk-{name}", MV, script={**GOOD, TFK: answer})
for name in ("refused", "dns", "timeout", "read-timeout", "reset", "broken", "list"):
    case(f"mv-tfk-{name}", MV, script={**GOOD, TFK: ANSWERS[name]})
for kind in ("refused", "dns", "timeout", "read_timeout", "no_route", "network"):
    case(f"mv-mgr-{kind}", MV, script={**GOOD, MGR: {"raise": kind}})
for name in ("reset", "broken", "list", "string", "nobody"):
    case(f"mv-mgr-{name}", MV, script={**GOOD, MGR: ANSWERS[name]})
for name, answer in ANSWERS.items():
    case(f"mv-ver-{name}", MV, script={**GOOD, VER: answer})
for name, v in {"v": "v3.1", "int": 3, "null": None, "spaces": " 3.2 ", "list": [1]}.items():
    case(f"mv-running-{name}", MV, script={**GOOD, VER: ok({"Version": v})})
case("mv-ver-nan", MV, script={**GOOD, VER: ODD["nan"]})
STATIC = [{"path": "trf/traefik.yml", "file": "a: 1\n"}]
for name, (extra, env, _) in {
    "saved": ("static_config_path: <CFG>/trf/traefik.yml\n", {}, False), "env": ("", {"STATIC_CONFIG_PATH": "/x/traefik.yml"}, False),
    "env-blank": ("", {"STATIC_CONFIG_PATH": " "}, False), "env-empty": ("", {"STATIC_CONFIG_PATH": ""}, False), "saved-blank": ("static_config_path: '  '\n", {}, False),
    "saved-is-env": ("static_config_path: /x/traefik.yml\n", {"STATIC_CONFIG_PATH": "/x/traefik.yml"}, False),
    "refused-missing": ("static_config_path: <CFG>/trf/gone.yml\n", {}, True), "refused-own": ("static_config_path: <CFG>/manager.yml\n", {}, True),
    "refused-ext": ("static_config_path: <CFG>/trf/traefik.txt\n", {"STATIC_CONFIG_PATH": "/x"}, True), "unreadable": (None, {}, True),
}.items():
    st = setting(full="x: [\n") if extra is None else setting(extra.replace("<CFG>", C), env)
    case(f"mv-static-{name}", MV, st, script=GOOD, tree=STATIC)

PNG = "\x89PNG\r\n\x1a\nicon-bytes-0123456789"
CDN = "https://cdn.jsdelivr.net/gh/selfhst/icons@main/png/{}.png"
ICON = {"status": 200, "headers": {"Content-Type": "image/png"}, "bytes": PNG}
IC = "/api/dashboard/icon/"
HIT = [{"path": "cache/plex.png", "bytes": PNG}]
MISS = [{"path": "cache/plex.404", "file": ""}]
for caller in ALL:
    case(f"icon-hit-{caller}", IC + "plex", caller=caller, tree=HIT, headers=True, files=True)
    case(f"icon-fetch-{caller}", IC + "plex", caller=caller, script={CDN.format("plex"): ICON}, headers=True, files=True)
    case(f"icon-404-{caller}", IC + "plex", caller=caller, headers=True, files=True)
    case(f"icon-miss-{caller}", IC + "plex", caller=caller, tree=MISS, headers=True, files=True)
for slug in ("Plex", "PLEX", "p.l.e.x", "pl ex", "plex\u00e9", "\u212aplex", "\u0130plex", "p\u017flex", "plex.png", "..plex", "-", "--", "0", "a" * 100, "pl\\ex", "pl\x00ex", "plex\n",
             "\uff50lex", "%2e", "~plex"):
    raw = quote(slug, safe="")
    case(f"icon-slug-{slug[:12]!r}", IC + raw, tree=HIT, script={CDN.format("kplex"): ICON, CDN.format("iplex"): ICON}, headers=True, files=True)
for slug in ("..", ".", "\u4f60", "_", "%", "\u00c9", "@", "ABC"[:0] + "!"):
    case(f"icon-empty-{slug!r}", IC + quote(slug, safe="").replace(".", "%2E"), tree=HIT, files=True)
for path in (IC + "..%2F..%2Fmanager", IC + "a%2Fb", IC + "a/b", IC, IC + "/plex"):
    case(f"icon-path-{path}", path, tree=HIT)
for raise_ in ("refused", "timeout", "read_timeout", "dns", "reset"):
    case(f"icon-{raise_}", IC + "plex", script={CDN.format("plex"): {"raise": raise_}}, headers=True, files=True)
for ctype in ("image/svg+xml", "application/image"):
    case(f"icon-type-{ctype}", IC + "plex", script={CDN.format("plex"): {**ICON, "headers": {"Content-Type": ctype}}}, headers=True, files=True)
for name, answer in {"html": {**ICON, "headers": {"Content-Type": "text/html"}}, "notype": {"status": 200, "bytes": PNG}, "s403": {"status": 403}, "s500": {"status": 500}}.items():
    case(f"icon-{name}", IC + "plex", script={CDN.format("plex"): answer}, headers=True)
case("icon-hit-over-miss", IC + "plex", tree=HIT + MISS, headers=True, files=True)
case("icon-head", IC + "plex", tree=HIT, headers=True, method="HEAD")
LASTMOD = "Wed, 17 Dec 2025 19:33:20 GMT"
for i, extra in enumerate(({"If-None-Match": "*"}, {"If-None-Match": '"x"'}, {"If-Modified-Since": LASTMOD}, {"If-Match": '"x"'}, {"Range": "bytes=1-3"}, {"Range": "bytes=999-"},
                           {"Range": "bytes=0-1,2-3"}, {"Range": "bytes=0-3", "If-Range": LASTMOD})):
    CALLERS[f"cond{i}"] = ("auth", extra)
    case(f"icon-cond-{i}", IC + "plex", caller=f"cond{i}", tree=HIT, headers=True)
for i, extra in enumerate(({"Range": "x"}, {"If-Modified-Since": "yesterday"}, {"If-None-Match": '"a,b"'})):
    CALLERS[f"oddc{i}"] = ("auth", extra)
    case(f"icon-odd-{i}", IC + "plex", caller=f"oddc{i}", tree=HIT)
    case(f"icon-odd-404-{i}", IC + "plex", caller=f"oddc{i}", tree=MISS, headers=True)

DC = "/api/dashboard/config"
AGENTS = {"path": "agents.yml", "file": "agents:\n- {id: a1, name: One, url: 'http://a1:8090', api_key: x}\n- {id: a2, name: Two, url: 'http://a2:8090', api_key: x}\n"}
G = "custom_groups:\n- {name: Media, routes: [plex, sonarr]}\n"
O = "route_overrides:\n  file::plex: {display_name: Plex, icon_type: slug, icon_slug: plex, url: ' HTTPS://plex.test/x '}\n  bad: {url: 'javascript:alert(1)', group: x}\n  skip: text\n"
SV = "servers:\n  a1:\n    custom_groups: [{name: A, routes: []}]\n    route_overrides: {r: {url: ' http://a.test'}}\n  gone: {custom_groups: [x]}\n"
FILES = {
    "none": None, "empty": "", "comment": "# x\n", "null": "null\n", "zero": "0\n", "empty-list": "[]\n", "empty-map": "{}\n", "full": G + O + SV, "groups": G, "overrides": O,
    "servers": SV, "order": SV + O + "extra: 1\n" + G, "json": json.dumps({"custom_groups": [{"name": "J", "routes": []}], "route_overrides": {"a": {"url": "http://x"}}}, indent=2) + "\n",
    "json-line": '{"custom_groups": [], "servers": {"a1": {"custom_groups": ["x"]}}}', "null-groups": "custom_groups:\nroute_overrides:\nservers:\n",
    "text-groups": "custom_groups: ab\u00e9\n", "map-groups": "custom_groups: {b: 1, a: 2}\n", "unicode": "custom_groups: [{name: 'caf\u00e9 \u4f60 \U0001f600'}]\n",
    "types": "custom_groups: [1, 1.5, true, null, [a, {b: c}], -3, 0x10, 1e3, 12345678901234567890]\n", "url-types": "route_overrides: {a: {url: 5}, b: {url: null}, c: {url: [http]}, d: {url: true}, e: {url: ''}, f: {}}\n",
    "url-place": "route_overrides: {a: {z: 1, url: ' http://x ', b: 2}}\n", "url-forms": "route_overrides: {a: {url: 'HTTP://X'}, b: {url: 'http:/x'}, c: {url: 'https://'}, d: {url: \"\\u00a0http://y\\u2003\"}, e: {url: 'ftp://x'}, f: {url: '//x'}}\n",
    "colon": '{custom_groups: [{name: :x, routes: []}], route_overrides: {}}\n', "surrogate": 'custom_groups: [{name: "a\\ud83d\\ude00b"}]\n', "anchors": "custom_groups: &g [a]\nroute_overrides: {x: &o {url: 'http://o'}, y: *o}\nservers: {a1: {custom_groups: *g}}\n",
    "int-keys": "route_overrides: {5: {a: 1}}\n", "long": "custom_groups: ['" + "x" * 3000 + "']\n", "separators": 'custom_groups: ["a\\Lb\\Pc\\Nd"]\n',
}
ODD_GET = {"int-groups": "custom_groups: 5\n", "list-overrides": "route_overrides: [1]\n", "text-overrides": "route_overrides: x\n"}
ODD_SERVERS = {"list-servers": "servers: [1]\n", "text-scope": "servers: {a1: x}\n"}
BAD = {"broken": "custom_groups: [{name: one}\n", "text": "just text\n", "list": "- name: one\n", "number": "5\n"}


def tree(text):
    return [AGENTS] + ([] if text is None else [{"path": "dashboard.yml", "file": text}])


for name, text in FILES.items():
    for q in ("", "?server=", "?server=host", "?server=%20host%20", "?server=a1", "?server=%20a1", "?server=a2", "?server=Host", "?server=gone", "?server=a1&server=host"):
        case(f"cfg-get-{name}-{q}", DC + q, tree=tree(text), files=q in ("", "?server=a1"))
for name, text in ODD_GET.items():
    case(f"cfg-get-{name}", DC, tree=tree(text))
    case(f"cfg-get-{name}-a1", DC + "?server=a1", tree=tree(text))
for name, text in ODD_SERVERS.items():
    case(f"cfg-get-{name}", DC, tree=tree(text))
    case(f"cfg-get-{name}-a1", DC + "?server=a1", tree=tree(text))
for name, text in BAD.items():
    case(f"cfg-get-{name}", DC, tree=tree(text), files=True)
for caller in ALL:
    case(f"cfg-get-{caller}", DC, caller=caller, tree=tree(FILES["full"]))
case("cfg-get-bad-query", DC + "?server=%ff", tree=tree(FILES["full"]))
for name, extra in {"set": "self_route: {router_name: mine}\n", "empty": "self_route: {router_name: ''}\n", "none": "self_route: {}\n", "int": "self_route: {router_name: 5}\n", "null": "self_route:\n"}.items():
    case(f"cfg-own-{name}", DC, setting(extra), tree=tree(FILES["groups"]))
case("cfg-get-unreadable", DC, setting(full="x: [\n"))

NEW = {"custom_groups": [{"name": "New", "routes": ["c"]}], "route_overrides": {"r": {"url": " http://new ", "icon_slug": "x"}, "z": {"url": "javascript:x", "link_disabled": True}, "t": "text"}}


def post(name, body, q="", text=None, caller="session", ctype="application/json", st=None):
    raw = json.dumps(body, ensure_ascii=False) if isinstance(body, (dict, list)) else body
    case(f"cfg-post-{name}", DC + q, st, caller, tree=tree(text), files=True, method="POST", body=raw, ctype=ctype)


for name, text in FILES.items():
    if name == "comment":
        continue
    for where, (q, extra) in {"host": ("", {}), "a1": ("?server=a1", {}), "a2": ("", {"server": "a2"})}.items():
        post(f"{name}-{where}", {**NEW, **extra}, q, text)
    post(f"{name}-clear", {}, "", text)
for name, text in {**ODD_GET, "text-scope": ODD_SERVERS["text-scope"]}.items():
    post(name, NEW, "", text)
    post(name + "-a1", NEW, "?server=a1", text)
post("list-servers-a1", NEW, "?server=a1", ODD_SERVERS["list-servers"])
post("list-servers", NEW, "", ODD_SERVERS["list-servers"])
BODIES = {
    "empty": {}, "null-parts": {"custom_groups": None, "route_overrides": None}, "falsy": {"custom_groups": 0, "route_overrides": False}, "text-groups": {"custom_groups": "ab\u00e9"},
    "map-groups": {"custom_groups": {"b": 1, "a": 2}}, "groups-only": {"custom_groups": ["x"]}, "unicode": {"custom_groups": ["caf\u00e9 \u4f60 \U0001f600 \u2028 \u0085 \x7f"], "route_overrides": {"\u00e9": {"n": "\u00e9"}}},
    "colon": {"custom_groups": [{"name": ": x"}, {"name": "? y"}, {"name": "- z"}, {"name": "#"}]}, "control": {"custom_groups": ["a\x00b\x1f\t\n\r\\\""]},
    "numbers": {"custom_groups": [1, -1, 1.5, 1e22, 1e-7, 0.1, 10**30, True, None]}, "nested": {"custom_groups": [[[[{"a": [{}, [], ""]}]]]]}, "extra": {**NEW, "other": 1, "servers": {"x": 1}},
    "server-host": {**NEW, "server": " host "}, "server-null": {**NEW, "server": None}, "server-zero": {**NEW, "server": 0}, "server-blank": {**NEW, "server": "  "},
    "url-types": {"route_overrides": {"a": {"url": 5}, "b": {"url": None}, "c": {"url": ["http://x"]}, "d": {"url": " HTTP://D "}, "e": {"url": "//x"}, "f": []}},
}
for name, body in BODIES.items():
    for f in ("none", "full"):
        post(f"body-{name}-{f}", body, "", FILES[f])
    post(f"body-{name}-query", body, "?server=a1", FILES["full"])
for name, raw in {"null": "null", "zero": "0", "empty-list": "[]", "blank": "", "broken": "{", "dup": '{"custom_groups": ["a"], "custom_groups": ["b"]}', "false": "false"}.items():
    post(f"raw-{name}", raw, "", FILES["full"])
post("raw-text", "x", "", FILES["full"], ctype="text/plain")
for name, raw in {"list": "[1]", "string": '"x"', "true": "true", "nan": '{"custom_groups": [NaN]}', "surrogate": '{"custom_groups": ["\\ud800"]}'}.items():
    post(f"raw-{name}", raw, "", FILES["full"])
for name, body in {"int-groups": {"custom_groups": 5}, "list-overrides": {"route_overrides": [1]}, "text-overrides": {"route_overrides": "x"}, "server-int": {"server": 5}, "server-list": {"server": ["a1"]},
                   "server-unknown": {**NEW, "server": "nope"}, "server-case": {**NEW, "server": "Host"}, "deep": {"custom_groups": json.loads("[" * 400 + "]" * 400)}}.items():
    post(f"odd-{name}", body, "", FILES["full"])
post("unknown-query", NEW, "?server=gone", FILES["full"])
for caller in ALL:
    post(f"caller-{caller}", NEW, "", FILES["full"], caller=caller)
post("unreadable-settings", NEW, "", FILES["full"], st=setting(full="x: [\n"))

OUTBOUND.clear()
kept = {}
for cp in range(128, 0x110000):
    s = re.sub(r"[^a-z0-9-]", "", chr(cp).lower())
    if s:
        kept["%x" % cp] = s
for name, spec in SETTINGS.items():
    spec["yaml"] = spec["yaml"].replace(C, "<TMP>/config")
    spec["env"] = {k: v.replace(C, "<CFG>") for k, v in spec["env"].items()}
meta = {"new_password": "", "env": {"BACKUP_DIR": "<CFG>/backups", "TRAEFIK_API_URL": "http://traefik.invalid"}, "now": NOW, "secret_key": os.environ["SECRET_KEY"], "otp_key": OTP_KEY,
        "settings": SETTINGS, "inactivity_minutes": 30, "trusted_proxies": "127.0.0.1"}
if problems := harness.mark(cases, HERE, "views", draft=True):
    sys.exit("\n".join(problems[:20]))
blob = json.dumps({"meta": meta, "cases": cases, "slug_runes": kept}, sort_keys=True, ensure_ascii=False, indent=0).encode() + b"\n"
blob = blob.replace(str(TMP).encode(), b"<TMP>")
target = HERE / "views.json.gz"
shutil.rmtree(TMP, ignore_errors=True)
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.name} is out of date")
    print(f"{target.name}: {len(cases)} cases, up to date")
else:
    target.write_bytes(gzip.compress(blob, mtime=0))
    print(f"wrote {len(cases)} cases to {target.name}")
