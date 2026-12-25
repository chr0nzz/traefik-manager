import gzip
import io
import json
import os
import shutil
import sys
from pathlib import Path

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
os.environ["TM_VIEWS_PREFIX"] = "tm-routeslist-"
os.environ["TM_VIEWS_SECRET_KEY"] = "routeslist-corpus-secret-key-0123456789ab"
sys.path.insert(0, str(HERE.parents[1] / "viewtest"))
sys.path.insert(0, str(HERE.parents[1] / "routes" / "testdata"))

import harness  # noqa: E402
from harness import BASE, CFG, NOW, OTP_KEY, OUTBOUND, ROOT, SETTINGS, TMP, V1, run  # noqa: E402

import requests  # noqa: E402
from requests.structures import CaseInsensitiveDict  # noqa: E402
from ruamel.yaml import YAML  # noqa: E402

import shapes  # noqa: E402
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
        if e.get("dir"):
            if p.is_file() and not p.is_symlink():
                p.unlink()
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
         "read-timeout": lambda: requests.exceptions.ReadTimeout("read timed out")}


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
TS = BASE + f"traefik_api_url: {URL}\n"
ENV_KEYS = ("CONFIG_DIR", "CONFIG_PATHS", "CONFIG_PATH", "STATIC_CONFIG_PATH", "TRAEFIK_API_URL")
SETTINGS.clear()
LAYOUT_ENV = {
    "single": {"CONFIG_PATHS": "<CFG>/dynamic.yml"},
    "multi": {"CONFIG_PATHS": "<CFG>/dynamic.yml,<CFG>/b.yml"},
    "dir": {"CONFIG_DIR": "<CFG>/tree"},
}
rt = YAML()
rt.preserve_quotes = True
rt.width = 4096


def extra_yaml(manager_text):
    data = rt.load(manager_text) or {}
    keep = {k: data[k] for k in ("disabled_routes", "managed_middlewares", "self_route") if k in data}
    if not keep:
        return ""
    buf = io.StringIO()
    rt.dump(keep, buf)
    return buf.getvalue()


def as_yaml(obj):
    buf = io.StringIO()
    YAML().dump(obj, buf)
    return buf.getvalue()


def add_setting(name, yaml_extra="", static=True, env=None):
    for lname, lenv in LAYOUT_ENV.items():
        e = {k: v.replace("<CFG>", C) for k, v in lenv.items()}
        e["STATIC_CONFIG_PATH"] = f"{C}/traefik.yml" if static else ""
        e.update({k: v.replace("<CFG>", C) for k, v in (env or {}).items()})
        SETTINGS[f"{name}@{lname}"] = {"yaml": TS + yaml_extra, "env": e}


add_setting("plain")
add_setting("nostatic", static=False)
add_setting("ledger", as_yaml({"managed_middlewares": shapes.LEDGERS["owned"], "disabled_routes": shapes.DISABLED["mix"],
                               "self_route": {"router_name": "web"}}))
add_setting("self-odd", "self_route: [1]\n")
add_setting("self-int", "self_route: {router_name: 5}\n")
add_setting("self-empty", "self_route: {router_name: ''}\n")
add_setting("dis-list", "disabled_routes: [1]\n")
add_setting("dis-null", "disabled_routes:\n")
add_setting("mm-list", "managed_middlewares: [web-headers]\n")
add_setting("mm-null", "managed_middlewares:\n")
add_setting("static-saved", f"static_config_path: {C}/traefik.yml\n", static=False)
add_setting("static-refused", "static_config_path: /proc/self/environ\n", static=False)
add_setting("static-backup", f"static_config_path: {C}/backups/traefik.yml\n", static=False)
add_setting("no-manager")
add_setting("no-manager-authoff", env={"AUTH_ENABLED": "false"})
add_setting("used-defaults", "route_check_interval: .inf\n")
add_setting("used-defaults-authoff", "route_check_interval: .inf\n", env={"AUTH_ENABLED": "false"})
add_setting("static-rel", static=False, env={"STATIC_CONFIG_PATH": "traefik.yml"})
add_setting("unreadable", "x: [\n")
add_setting("authoff", static=True)
SETTINGS["authoff@single"]["yaml"] = TS.replace("auth_enabled: true", "auth_enabled: false")
FIXTURES = sorted(p.name for p in (ROOT / "contract" / "upgrade" / "fixtures").iterdir())
for v in FIXTURES:
    add_setting(f"fx-{v}", extra_yaml((ROOT / "contract" / "upgrade" / "fixtures" / v / "config" / "manager.yml").read_text()))
for spec in SETTINGS.values():
    for k in ENV_KEYS:
        spec["env"].setdefault(k, None)
    spec["env"] = {k: v for k, v in spec["env"].items() if v is not None}
SETTINGS["_pop"] = {"yaml": TS, "env": {k: "" for k in ENV_KEYS}}

CTJ = {"Content-Type": "application/json"}


def ok(obj, headers=None, status=200, raw=False):
    h = dict(CTJ)
    h.update(headers or {})
    return {"status": status, "headers": h, "body": obj if raw else json.dumps(obj)}


def url(proto, kind, page=1):
    return f"{URL}/api/{proto}/{kind}?per_page=1000" + (f"&page={page}" if page > 1 else "")


def script(routers, services, each=None):
    out = {}
    for proto in ("http", "tcp", "udp"):
        for kind, src in (("routers", routers), ("services", services)):
            if each is not None:
                out[url(proto, kind)] = each
            elif src is not None:
                out[url(proto, kind)] = ok(src.get(proto, []))
    return out


LIVE = shapes.LIVE["file-mirror"]
SVCS = shapes.SERVICES["some"]
SCRIPTS = {
    "up": script(LIVE, SVCS),
    "empty": script({}, {}),
    "down": script(None, None, {"raise": "refused"}),
    "timeout": script(None, None, {"raise": "timeout"}),
    "e500": script(None, None, {"status": 500, "reason": "Internal Server Error", "body": "x"}),
    "odd": script(shapes.LIVE["odd"], {"http": {"a": 1}, "tcp": "x", "udp": [1]}),
}
partial = script(LIVE, SVCS)
partial[url("http", "routers")] = ok(LIVE["http"][:3], {"X-Next-Page": "2"})
partial[url("http", "routers", 2)] = {"status": 500, "reason": "Internal Server Error"}
SCRIPTS["partial"] = partial
paged = script(LIVE, SVCS)
paged[url("http", "routers")] = ok(LIVE["http"][:2], {"X-Next-Page": "2"})
paged[url("http", "routers", 2)] = ok(LIVE["http"][2:], {})
paged[url("tcp", "services")] = ok(SVCS["tcp"][:1], {"X-Next-Page": "2"})
paged[url("tcp", "services", 2)] = {"raise": "read-timeout"}
SCRIPTS["paged"] = paged
slow = script(LIVE, SVCS)
slow[url("tcp", "routers")] = {"raise": "read-timeout"}
slow[url("udp", "services")] = {"raise": "timeout"}
SCRIPTS["slow"] = slow
SCRIPTS["not-json"] = dict(script(LIVE, SVCS), **{url("tcp", "routers"): ok("text", raw=True)})
SCRIPTS["nan"] = dict(script(LIVE, SVCS), **{url("http", "routers"): ok('[{"name": "x@docker", "provider": "docker", "p": NaN}]', raw=True)})

STATIC = dict(shapes.STATIC)
_UNUSED = {
    "eps": "entryPoints:\n  web:\n    address: ':80'\n    http:\n      middlewares:\n        - redirect@file\n        - geo\n"
           "  websecure:\n    address: ':443'\n    http:\n      middlewares: [sec@file]\n  pg:\n    http:\n      middlewares: abc\n"
           "  dns: {}\n  none:\n",
    "bad-ep": "entryPoints:\n  web: text\n",
    "broken": "entryPoints: [\n",
    "toml": "[entryPoints]\n  [entryPoints.web]\n    address = \":80\"\n",
    "dup": "entryPoints:\n  web: {}\n  web: {}\n",
    "list": "- a\n",
    "mws-int": "entryPoints:\n  web:\n    http:\n      middlewares: 5\n",
}
del _UNUSED

REQ = []


def add(name, tree, script_name="up", settings=("plain",), layouts=("single",), paths=("/api/routes", "/api/routes/all"),
        callers=("session",), method="GET", static=None):
    REQ.append({"name": name, "tree": tree, "script": SCRIPTS[script_name], "settings": settings, "layouts": layouts,
                "paths": paths, "callers": callers, "method": method, "static": static})


def files_for(layout, text, other=None):
    if layout == "dir":
        out = [{"path": "tree/dynamic.yml", "file": text}]
        if other is not None:
            out.append({"path": "tree/b.yml", "file": other})
        return out
    out = [{"path": "dynamic.yml", "file": text}]
    if layout == "multi":
        out.append({"path": "b.yml", "file": other if other is not None else shapes.OTHER["b.yml"]})
    return out


for v in FIXTURES:
    text = (ROOT / "contract" / "upgrade" / "fixtures" / v / "config" / "dynamic.yml").read_text()
    for sname in ("up", "down", "partial", "slow", "timeout", "empty"):
        add(f"fx-{v}-{sname}", lambda lay, t=text: files_for(lay, t), sname, settings=(f"fx-{v}",),
            layouts=("single", "multi", "dir"), static="eps")
SHAPES = ["mw-alias", "big-ints", "basic", "multi-backend", "tls-forms", "lists", "service-refs", "composites", "transports", "bare-servers",
          "templates", "template-key", "template-mw", "tcp", "tcp-proxy", "udp", "mixed", "headers-variants", "mw-shapes",
          "mw-comments", "c-list-items", "c-key-eol", "flow-mws", "routers-odd", "lb-odd", "empty", "comment-only",
          "null-sections", "list-root", "routers-str", "dup-router", "dup-mw", "broken", "tabs", "bom", "crlf", "merge",
          "numbers", "keys", "unicode", "self-route", "multi-doc"]
for name in SHAPES:
    text = shapes.CONFIGS[name]
    for sname in ("up", "down", "odd"):
        add(f"shape-{name}-{sname}", lambda lay, t=text: files_for(lay, t), sname, settings=("plain", "ledger"),
            layouts=("single", "multi", "dir"), static="eps")
for sname in SCRIPTS:
    add(f"script-{sname}", lambda lay: files_for(lay, shapes.CONFIGS["mixed"]), sname, settings=("ledger",), static="eps",
        layouts=("single", "multi"))
    add(f"script-tpl-{sname}", lambda lay: files_for(lay, shapes.CONFIGS["templates"] + shapes.CONFIGS["tcp"]), sname,
        settings=("ledger",), static="eps")
for st in STATIC:
    add(f"static-{st}", lambda lay: files_for(lay, shapes.CONFIGS["basic"]), "up", settings=("plain", "static-saved"), static=st)
add("static-missing", lambda lay: files_for(lay, shapes.CONFIGS["basic"]), "up", settings=("plain", "nostatic", "static-rel"))
add("static-refused", lambda lay: files_for(lay, shapes.CONFIGS["basic"]), "up", settings=("static-refused",), static="eps")
add("static-backup", lambda lay: files_for(lay, shapes.CONFIGS["basic"]) + [{"path": "backups/traefik.yml", "file": STATIC["eps"]}],
    "up", settings=("static-backup",))
add("no-manager", lambda lay: files_for(lay, shapes.CONFIGS["mixed"]), "up", settings=("no-manager", "no-manager-authoff"),
    static="eps", callers=("session", "key", "anon"))
add("used-defaults", lambda lay: files_for(lay, shapes.CONFIGS["mixed"]), "up",
    settings=("used-defaults", "used-defaults-authoff"), static="eps", callers=("session", "key", "anon"))
add("static-dir", lambda lay: files_for(lay, shapes.CONFIGS["basic"]) + [{"path": "traefik.yml", "dir": True}], "up")
add("self-empty", lambda lay: files_for(lay, shapes.CONFIGS["self-route"]), "up", settings=("self-empty", "plain"))
for sname in ("self-odd", "self-int", "dis-list", "dis-null", "mm-list", "mm-null", "unreadable"):
    add(f"setting-{sname}", lambda lay: files_for(lay, shapes.CONFIGS["mixed"]), "up", settings=(sname,), static="eps",
        callers=("session", "anon"))
add("missing-file", lambda lay: [], "up", layouts=("single", "multi", "dir"))
add("dir-as-file", lambda lay: [{"path": "dynamic.yml", "dir": True}] if lay != "dir" else [{"path": "tree/dynamic.yml", "dir": True}],
    "up", layouts=("single", "dir"))
add("locked-file", lambda lay: files_for(lay, shapes.CONFIGS["basic"]) + [{"path": "dynamic.yml" if lay != "dir" else "tree/dynamic.yml",
    "mode": 0o200}], "up", layouts=("single", "dir"))
add("symlink-in-dir", lambda lay: [{"path": "outside.yml", "file": shapes.CONFIGS["basic"]}, {"path": "tree", "dir": True},
    {"path": "tree/link.yml", "link": "<CFG>/outside.yml"}, {"path": "tree/own.yml", "file": shapes.CONFIGS["tcp"]}], "up",
    layouts=("dir",))
add("fifo", lambda lay: [], "up")
add("callers", lambda lay: files_for(lay, shapes.CONFIGS["mixed"]), "up", settings=("plain", "authoff"),
    callers=("session", "key", "anon", "badkey", "german"))
add("head", lambda lay: files_for(lay, shapes.CONFIGS["basic"]), "up", method="HEAD")
add("query", lambda lay: files_for(lay, shapes.CONFIGS["basic"]), "up",
    paths=("/api/routes?include_external=1&include_internal=1", "/api/routes/all?include_external=0&include_internal=0"))
add("german-errors", lambda lay: files_for(lay, "http: x\ntcp: [1]\n", "- a\n"), "up", layouts=("single", "multi"),
    callers=("session", "german"))

cases = []
for req in REQ:
    for sname in req["settings"]:
        for layout in req["layouts"]:
            setting = f"{sname}@{layout}"
            for path in req["paths"]:
                for caller in req["callers"]:
                    tree = list(req["tree"](layout))
                    if req["static"]:
                        tree.append({"path": "traefik.yml", "file": STATIC[req["static"]]})
                    TREE[:] = [e for e in tree if e.get("file") is not None or e.get("dir") or e.get("link") or e.get("mode")]
                    OUTBOUND["script"] = req["script"]
                    OUTBOUND["sent"] = []
                    raw_bytes = [e for e in tree if "bytes" in e]
                    if raw_bytes:
                        orig = harness.reset

                        def with_bytes(spec, rates=None, _o=orig, _b=raw_bytes):
                            _o(spec, rates)
                            for e in _b:
                                (CFG / e["path"]).write_bytes(e["bytes"].encode("latin-1"))
                        harness.reset = with_bytes
                    if req["name"] == "fifo":
                        orig = harness.reset

                        def with_fifo(spec, rates=None, _o=orig):
                            _o(spec, rates)
                            (CFG / "dynamic.yml").unlink()
                            os.mkfifo(CFG / "dynamic.yml")
                        harness.reset = with_fifo
                    if req["name"] == "no-manager":
                        orig = harness.reset

                        def without_manager(spec, rates=None, _o=orig):
                            _o(spec, rates)
                            (CFG / "manager.yml").unlink()
                        harness.reset = without_manager
                    try:
                        if req["name"] == "fifo":
                            c = None
                        else:
                            c = run(setting, caller, (req["name"], req["method"], path, None, None))
                    finally:
                        _restore_modes()
                        harness.reset = _reset
                    if c is None:
                        continue
                    base = [] if any(e["path"] == "dynamic.yml" and e.get("dir") for e in TREE) else [
                        {"path": "dynamic.yml", "file": DEFAULT_DYNAMIC}]
                    c["tree"] = base + [
                        {k: v for k, v in e.items() if k != "bytes"} for e in TREE]
                    for e in raw_bytes:
                        c["tree"].append({"path": e["path"], "file": e["bytes"]})
                    c["cfg"] = True
                    c["sent_any_order"] = True
                    c["sent"] = sorted(c["sent"], key=lambda s: s["url"])
                    c["resp_body"] = c["resp_body"].replace(C, "<CFG>")
                    c["logs"] = [[lvl, msg.replace(C, "<CFG>")] for lvl, msg in c["logs"]]
                    cases.append(c)
OUTBOUND.clear()

problems = harness.mark(cases, HERE, "views-list", "--draft" in sys.argv)
if problems:
    sys.exit("\n".join(problems[:20]))

meta_settings = {}
for k, v in SETTINGS.items():
    if k == "_pop":
        continue
    meta_settings[k] = {"yaml": v["yaml"].replace(C, "<CFG>"), "env": {ek: ev.replace(C, "<CFG>") for ek, ev in v["env"].items()}}
meta = {"dns": {}, "new_password": "", "env": {"BACKUP_DIR": "<CFG>/backups"}, "now": NOW,
        "secret_key": os.environ["SECRET_KEY"], "otp_key": OTP_KEY, "settings": meta_settings, "inactivity_minutes": 30,
        "trusted_proxies": os.environ["TRUSTED_PROXIES"]}
blob = json.dumps({"meta": meta, "cases": cases}, sort_keys=True, ensure_ascii=False, indent=0).encode() + b"\n"
blob = blob.replace(str(TMP).encode(), b"<TMP>")
target = HERE / "views-list.json.gz"
shutil.rmtree(TMP, ignore_errors=True)
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}")
    sys.exit(0)
buf = io.BytesIO()
with gzip.GzipFile(fileobj=buf, mode="wb", mtime=0, filename="") as gz:
    gz.write(blob)
target.write_bytes(buf.getvalue())
print(len(cases), "cases,", sum(1 for c in cases if c.get("differs")), "different on purpose,", sum(1 for c in cases if c["status"] == 500), "v1 500s")
