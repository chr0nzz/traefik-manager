import gzip
import http.client
import io
import json
import os
import shutil
import socket
import sys
import uuid
from pathlib import Path

import requests
from requests.structures import CaseInsensitiveDict
from urllib3.exceptions import ProtocolError

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
os.environ["TM_VIEWS_PREFIX"] = "tm-middlewaresapi-"
os.environ["TM_VIEWS_SECRET_KEY"] = "middlewaresapi-corpus-secret-key-0123456789"
sys.path.insert(0, str(HERE.parents[1] / "viewtest"))

import harness  # noqa: E402
from harness import BASE, CFG, NOW, OTP_KEY, OUTBOUND, SETTINGS, TMP, run  # noqa: E402

from core import settings as settings_mod  # noqa: E402

tm = harness.tm
C = str(CFG)
os.umask(0o022)
uuid.uuid4 = lambda: uuid.UUID("11111111-2222-4333-8444-555555555555")
TREE = []
_orig_reset = harness.reset


def _reset(spec, rates=None):
    for p in CFG.iterdir():
        if p.is_dir() and not p.is_symlink():
            shutil.rmtree(p)
    _orig_reset(spec, rates)
    for e in TREE:
        p = CFG / e["path"]
        p.parent.mkdir(parents=True, exist_ok=True)
        if e.get("dir"):
            p.mkdir(exist_ok=True)
        elif e.get("link") is not None:
            os.symlink(e["link"].replace("<CFG>", C), p)
        else:
            p.write_bytes(e["file"].encode())


harness.reset = _reset
SENT_HEADERS = ("Content-Type", "Authorization", "X-Title", "X-Priority", "X-Tags", "X-Api-Key")
RAISE = {
    "refused": lambda: requests.exceptions.ConnectionError(ConnectionRefusedError(111, "Connection refused")),
    "reset": lambda: requests.exceptions.ConnectionError(ConnectionResetError(104, "Connection reset by peer")),
    "closed": lambda: requests.exceptions.ConnectionError(ProtocolError("Connection aborted.", http.client.RemoteDisconnected("closed"))),
    "timeout": lambda: requests.exceptions.ConnectTimeout("timed out"),
    "read_timeout": lambda: requests.exceptions.ReadTimeout("Read timed out."),
    "dns": lambda: requests.exceptions.ConnectionError(socket.gaierror(-2, "Name or service not known")),
}


def _fake_send(self, request, **kw):
    OUTBOUND["sent"].append({"method": request.method, "url": request.url, "body": request.body,
                             "headers": {k: request.headers[k] for k in SENT_HEADERS if k in request.headers},
                             "verify": kw.get("verify", True) is not False, "timeout": kw.get("timeout")})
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
    r.raw = io.BytesIO(r._content)
    r.encoding = requests.utils.get_encoding_from_headers(r.headers)
    if self and kw.get("allow_redirects") and r.is_redirect:
        return _fake_send(self, requests.Request("GET", requests.compat.urljoin(request.url, r.headers["Location"])).prepare(), **kw)
    return r


requests.sessions.Session.send = _fake_send
for k in ("REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE", "HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy", "ALL_PROXY", "TRAEFIK_INSECURE_SKIP_VERIFY"):
    os.environ.pop(k, None)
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


def case(name, path, st=None, caller="session", script=None, tree=(), files=False, method="GET", body=None, ctype=None):
    TREE[:] = tree
    OUTBOUND["script"] = script or {}
    OUTBOUND["sent"] = []
    tm._PLUGIN_CATALOG.update({"ts": 0.0, "map": {}})
    settings_mod._refused_logged.clear()
    c = run(st or setting(), caller, (name, method, path, body, ctype))
    c["tree"] = [dict(e) for e in TREE]
    c["sent"] = sorted(c["sent"], key=lambda s: s["url"])
    c["sent_any_order"] = True
    c["cfg"] = True
    c["resp_body"] = c["resp_body"].replace(C, "<CFG>")
    c["logs"] = [[level, text.replace(C, "<CFG>")] for level, text in c["logs"]]
    if files:
        c["after_tree"] = snapshot()
    cases.append(c)


ALL = ("anon", "key", "badkey", "session", "session-nocsrf", "stale", "permanent", "german", "proxied")
TP = "/api/mw/templates"
TWO = "templates:\n- id: a\n  name: one\n  yaml: |\n    rateLimit:\n      average: 1\n- {id: b, name: 'tw\u00f6 \U0001f389', yaml: 'headers: {}'}\n"
TFILES = {
    "none": None, "empty": "", "comment": "# x\n", "null": "null\n", "empty-map": "{}\n", "empty-list": "templates: []\n", "null-list": "templates:\n", "two": TWO,
    "json": json.dumps({"templates": [{"id": "a", "name": "one", "yaml": "x: 1"}]}, indent=2) + "\n", "json-line": '{"templates": [{"id": "a", "name": "one", "yaml": "x: 1"}]}',
    "same-id": "templates:\n- {id: a, name: one, yaml: '1'}\n- {id: a, name: again, yaml: '2'}\n- {id: b, name: other, yaml: '3'}\n",
    "partial": "templates:\n- {id: a, name: one, yaml: x, more: 1}\n- {id: c}\n- {name: c}\n- text\n- {id: 0, name: zero}\nnote: 1\n",
    "types": "templates:\n- {id: 5, name: 1.50, yaml: null}\n- {id: true, name: [a, 'b''c', {d: 1}], yaml: {a: [1, null]}}\n- {id: 2026-01-02, name: 0x10, yaml: 1e3}\n",
    "long": "templates:\n- {id: a, name: '" + "\u00e9" * 120 + "', yaml: ''}\n", "tagged": "templates:\n- {id: !!str 5, name: \"a\\u2028b\", yaml: \"\\t x \\n\"}\n",
}


def tfile(text):
    return [] if text is None else [{"path": "templates.yml", "file": text}]


def tpl(name, method, sub, body=None, text=None, caller="session", ctype="application/json"):
    raw = json.dumps(body, ensure_ascii=False) if isinstance(body, (dict, list)) else body
    case(f"tpl-{name}", TP + sub, caller=caller, tree=tfile(text), files=True, method=method, body=raw, ctype=ctype if body is not None else None)


for name, text in TFILES.items():
    tpl(f"list-{name}", "GET", "", text=text)
    if name == "comment":
        continue
    tpl(f"new-{name}", "POST", "", {"name": " New ", "yaml": "\n a: 1\n"}, text)
    for tid in ("a", "5", "True", "gone", "2026-01-02"):
        tpl(f"set-{name}-{tid}", "PUT", f"/{tid}", {"name": "Set", "yaml": " b: 2\n"}, text)
        tpl(f"del-{name}-{tid}", "DELETE", f"/{tid}", text=text)
tpl("list-broken", "GET", "", text="templates: [\n")
tpl("list-text", "GET", "", text="text\n")
VALUES = {"null": None, "zero": 0, "int": 5, "float": 1.5, "true": True, "false": False, "empty": "", "blank": " \t\n", "list": ["a", 1, None, "it's"], "map": {"a": [1.0, "\u00e9\u2028"]}, "big": 10**25, "long": "x" * 99 + " y",
          "wide": "\u4f60" * 101, "space-cut": "x" * 99 + "  z", "control": "a\x00b\x1f\x7f\u0085", "nbsp": "\u00a0a\u3000", "hostile": "<img src=x onerror=alert(1)>", "yaml": ": x", "emoji": "\U0001f389" * 100 + "b", "crlf": "a\r\nb"}
for name, v in VALUES.items():
    tpl(f"new-name-{name}", "POST", "", {"name": v}, TWO)
    tpl(f"new-yaml-{name}", "POST", "", {"name": "n", "yaml": v}, TWO)
    if str(v).strip():
        tpl(f"set-name-{name}", "PUT", "/a", {"name": v}, TWO)
    tpl(f"set-yaml-{name}", "PUT", "/a", {"yaml": v}, TWO)
RAW = {"null": "null", "zero": "0", "empty-list": "[]", "false": "false", "empty-text": '""', "blank": "", "broken": "{", "dup": '{"name": "a", "name": "b"}', "no-name": "{}", "extra": '{"name": "x", "id": "mine", "other": 1}'}
for name, raw in RAW.items():
    tpl(f"new-raw-{name}", "POST", "", raw, TWO)
    tpl(f"set-raw-{name}", "PUT", "/a", raw, TWO)
for name, raw in {"nan": '{"name": NaN}', "surrogate": '{"name": "\\ud800"}'}.items():
    tpl(f"new-raw-{name}", "POST", "", raw, TWO)
tpl("new-text", "POST", "", '{"name": "x"}', TWO, ctype="text/plain")
tpl("new-form", "POST", "", "name=x", TWO, ctype="application/x-www-form-urlencoded")
tpl("new-json-type", "POST", "", '{"name": "x"}', TWO, ctype="application/vnd.x+json; charset=utf-8")
for caller in ALL:
    tpl(f"list-as-{caller}", "GET", "", text=TWO, caller=caller)
    tpl(f"new-as-{caller}", "POST", "", {"name": "x"}, TWO, caller)
    tpl(f"new-empty-as-{caller}", "POST", "", {"name": ""}, TWO, caller)
    tpl(f"set-as-{caller}", "PUT", "/a", {"name": "x"}, TWO, caller)
    tpl(f"set-gone-as-{caller}", "PUT", "/gone", {"name": "x"}, TWO, caller)
    tpl(f"del-as-{caller}", "DELETE", "/a", None, TWO, caller)
for path in ("/..%2F..%2Fmanager", "/a/b", "/", "/a/", "/%20a", "/a%00", "/%C3%A9"):
    for method in ("PUT", "DELETE"):
        c = "%2F" in path or path.count("/") > 1 or path == "/"
        tpl(f"path-{path}", method, path, {"name": "x"} if method == "PUT" else None, TWO)
tpl("head", "HEAD", "", text=TWO)

CTJ = {"Content-Type": "application/json"}


def ok(obj, headers=None, raw=False):
    return {"status": 200, "headers": {**CTJ, **(headers or {})}, "body": obj if raw else json.dumps(obj, ensure_ascii=False)}


T = "http://traefik:8080"
MW = "/api/traefik/middlewares"
H, P = f"{T}/api/http/middlewares?per_page=1000", f"{T}/api/tcp/middlewares?per_page=1000"
HM = [{"name": "auth@file", "type": "basicauth", "provider": "file", "status": "enabled", "usedBy": ["a@file"], "basicAuth": {"users": ["admin:x"]}}, {"name": "caf\u00e9 \U0001f389@docker", "error": ["<b>"]}]
TM = [{"name": "allow@file", "ipAllowList": {"sourceRange": ["10.0.0.0/8"]}}]
UP = {H: ok(HM), P: ok(TM)}
for caller in ALL:
    case(f"mw-{caller}", MW, caller=caller, script=UP)
    case(f"mw-down-{caller}", MW, caller=caller, script={H: {"raise": "refused"}, P: {"raise": "refused"}})
ANSWERS = {
    "empty": ok([]), "object": ok({"a": 1}), "empty-object": ok({}), "null": ok(None), "zero": ok(0), "false": ok(False), "true": ok(True), "string": ok("x"), "broken": ok("{", raw=True), "nobody": ok("", raw=True),
    "html": {"status": 200, "headers": {"Content-Type": "text/html"}, "body": "<html>"}, "s204": {"status": 204}, "s302": {"status": 302, "headers": {"Location": "/login"}}, "s401": {"status": 401}, "s404": {"status": 404}, "s500": {"status": 500},
    **{r: {"raise": r} for r in RAISE},
}
ODD = {"nan": ok("[NaN]", raw=True), "surrogate": ok('["\\ud800"]', raw=True), "deep": ok("[" * 300 + "]" * 300, raw=True)}
for name, a in ANSWERS.items():
    case(f"mw-http-{name}", MW, script={H: a, P: ok(TM)})
    case(f"mw-tcp-{name}", MW, script={H: ok(HM), P: a})
    case(f"mw-both-{name}", MW, script={H: a, P: a})
for name, a in ODD.items():
    case(f"mw-http-{name}", MW, script={H: a, P: ok(TM)})
    case(f"mw-tcp-{name}", MW, script={H: ok(HM), P: a})
for name, second in {"two": ok(TM, {"X-Next-Page": "1"}), "down": {"raise": "refused"}, "s500": {"status": 500}, "broken": ok("{", raw=True), "null": ok(None), "empty": ok([], {"X-Next-Page": "3"})}.items():
    case(f"mw-pages-{name}", MW, script={H: ok(HM, {"X-Next-Page": "2"}), H + "&page=2": second, P: ok(TM, {"X-Next-Page": "2"}), P + "&page=2": second})
case("mw-conn-auth", MW, setting("traefik_api_user: admin\ntraefik_api_password: s3cret\n"), script=UP)
case("mw-conn-skip", MW, setting(env={"TRAEFIK_INSECURE_SKIP_VERIFY": "yes"}), script=UP)
for bad in ("ftp://traefik", "", "traefik:8080"):
    case(f"mw-url-{bad}", MW, setting(full=BASE + f"traefik_api_url: '{bad}'\n"), script=UP)
case("mw-url-odd", MW, setting(full=BASE + "traefik_api_url: 'http://u:p@Traefik:8080'\n"), script=UP)
case("mw-unreadable", MW, setting(full="x: [\n"), script=UP)
case("mw-head", MW, script=UP, method="HEAD")

PL = "/api/traefik/plugins"


def static(text):
    return [] if text is None else [{"path": "traefik.yml", "file": text}]


E = "experimental:\n  plugins:\n"
STATICS = {
    "none": None, "empty": "", "comment": "# x\n", "null": "null\n", "empty-map": "{}\n", "no-experimental": "entryPoints: {web: {address: ':80'}}\n", "null-experimental": "experimental:\n", "no-plugins": "experimental: {http3: true}\n",
    "null-plugins": "experimental: {plugins: null}\n", "empty-plugins": "experimental: {plugins: {}}\n", "zero": "experimental: 0\n", "empty-list": "experimental: {plugins: []}\n",
    "two": E + "    zed: {moduleName: github.com/a/zed, version: v1.0.0}  # keep\n    alpha:\n      moduleName: github.com/B/Alpha\n      version: \"v2.1\"\n      settings:\n        envs: [A, B]\n        mounts: []\n",
    "local": "experimental:\n  localPlugins:\n    mine: {moduleName: github.com/x/y}\n  plugins:\n    p: {moduleName: m}\n", "not-maps": E + "    a: text\n    b: [1]\n    c:\n    d: {}\n    e: 5\n",
    "types": E + "    a: {moduleName: 5, version: 1.50, settings: [1, 0x10, 1e3, true, null, 0o17, -3, 1_000, 'x']}\n    b: {moduleName: null, version: [v1], settings: {k: {n: 'caf\u00e9'}}}\n", "extra": E + "    a: {moduleName: m, version: v1, hash: abc, other: 1}\n",
    "unicode": E + "    'caf\u00e9': {moduleName: '\U0001f389', version: \"\\u2028\"}\n", "quoted-key": E + "    '5': {moduleName: m}\n", "templates": E + "    a: {moduleName: '{{ env \"X\" }}', version: \"{{v}}\"}\n",
    "block": E + "    a:\n      moduleName: >-\n        one\n        two\n      version: |\n        v1\n", "json": json.dumps({"experimental": {"plugins": {"a": {"moduleName": "m", "version": "v1"}}}}), "crlf": E.replace("\n", "\r\n") + "    a: {moduleName: m}\r\n",
    "anchor-scalars": E + "    a: {version: &v 1.50, moduleName: &n 5, settings: [&s 'x', *v, *n, *s]}\n",
    "anchors": "x: &m {moduleName: m, version: v1}\n" + E + "    a: *m\n    b: &s {settings: &l [1]}\n    c: {settings: *l}\n",
}
ODD_STATICS = {
    "broken": E + "    a: [\n", "list": "- a\n", "text": "just text\n", "experimental-list": "experimental: [a]\n", "plugins-list": "experimental: {plugins: [a]}\n", "plugins-text": "experimental: {plugins: abc}\n", "dup": E + "    a: {moduleName: m}\n    a: {moduleName: n}\n",
    "date": E + "    a: {version: 2026-01-02}\n", "int-key": E + "    5: {moduleName: m}\n", "tag": E + "    a: {version: !!str 5}\n", "merge": "x: &m {moduleName: m}\n" + E + "    a: {<<: *m, version: v1}\n", "two-docs": "a: 1\n---\nb: 2\n", "tab": E + "\ta: 1\n",
}
for name, text in STATICS.items():
    case(f"pl-{name}", PL, tree=static(text))
for name, text in ODD_STATICS.items():
    case(f"pl-{name}", PL, tree=static(text))
for caller in ALL:
    case(f"pl-{caller}", PL, caller=caller, tree=static(STATICS["two"]))
    case(f"pl-missing-{caller}", PL, caller=caller)
case("pl-folder", PL, tree=[{"path": "traefik.yml", "dir": True}])
case("pl-link", PL, tree=[{"path": "real/t.yml", "file": STATICS["two"]}, {"path": "traefik.yml", "link": "real/t.yml"}])
case("pl-dead-link", PL, tree=[{"path": "traefik.yml", "link": "real/gone.yml"}])
SAVED = [{"path": "trf/t.yml", "file": STATICS["two"]}, {"path": "traefik.yml", "file": STATICS["local"]}]
for name, (extra, env, _) in {
    "saved": ("static_config_path: <CFG>/trf/t.yml\n", {}, False), "saved-gone": ("static_config_path: <CFG>/trf/gone.yml\n", {}, False), "saved-own": ("static_config_path: <CFG>/manager.yml\n", {}, False), "saved-ext": ("static_config_path: <CFG>/trf/t.txt\n", {}, False),
    "env-empty": ("", {"STATIC_CONFIG_PATH": ""}, False), "env-relative": ("", {"STATIC_CONFIG_PATH": "traefik-none.yml"}, True), "saved-number": ("static_config_path: 5\n", {}, False),
}.items():
    case(f"pl-path-{name}", PL, setting(extra.replace("<CFG>", C), env), tree=SAVED)
case("pl-unreadable", PL, setting(full="x: [\n"), tree=static(STATICS["two"]))
case("pl-head", PL, tree=static(STATICS["two"]), method="HEAD")

CT = "/api/plugins/catalog"
CU = "https://plugins.traefik.io/api/services/plugins"
GOOD = [{"import": "github.com/Max/Bouncer ", "latestVersion": " v1.4.2", "displayName": "<b>x</b>", "readme": "long"}, {"import": "github.com/a/b", "latestVersion": "v0.1.0"}]
for caller in ALL:
    case(f"cat-{caller}", CT, caller=caller, script={CU: ok(GOOD)})
for name, a in ANSWERS.items():
    if name != "s302":
        case(f"cat-{name}", CT, script={CU: a})
for name, items in {
    "no-import": [{"latestVersion": "v1"}, GOOD[1]], "no-version": [{"import": "x"}, GOOD[1]], "blank": [{"import": " ", "latestVersion": "v1"}, {"import": "x", "latestVersion": "  "}], "null": [{"import": None, "latestVersion": None}, GOOD[0]],
    "numbers": [{"import": 5, "latestVersion": 1.5}, {"import": True, "latestVersion": 0}], "text-item": [GOOD[0], "x"], "null-item": [None], "list-item": [[1]], "twice": [GOOD[1], {**GOOD[1], "latestVersion": "v9"}], "lists": [{"import": ["A"], "latestVersion": {"B": "c"}}],
    "unicode": [{"import": "\u00c9\u0130\U0001f389", "latestVersion": "v1\u2028"}],
}.items():
    case(f"cat-items-{name}", CT, script={CU: ok(items)})
case("cat-s201", CT, script={CU: {**ok(GOOD), "status": 201}})
case("cat-same-host", CT, script={CU: {"status": 302, "headers": {"Location": "/api/v2/plugins"}}, "https://plugins.traefik.io/api/v2/plugins": ok(GOOD)})
case("cat-unreadable-settings", CT, setting(full="x: [\n"), script={CU: ok(GOOD)})

OUTBOUND.clear()
for name, spec in SETTINGS.items():
    spec["yaml"] = spec["yaml"].replace(C, "<TMP>/config")
    spec["env"] = {k: v.replace(C, "<CFG>") for k, v in spec["env"].items()}
meta = {"new_password": "", "env": {"BACKUP_DIR": "<CFG>/backups", "STATIC_CONFIG_PATH": "<CFG>/traefik.yml", "TRAEFIK_API_URL": "http://traefik.invalid"}, "now": NOW, "secret_key": os.environ["SECRET_KEY"], "otp_key": OTP_KEY,
        "settings": SETTINGS, "inactivity_minutes": 30, "trusted_proxies": "127.0.0.1"}
if problems := harness.mark(cases, HERE, "views", draft=True):
    sys.exit("\n".join(problems[:20]))
blob = json.dumps({"meta": meta, "cases": cases}, sort_keys=True, ensure_ascii=False, indent=0).encode() + b"\n"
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
