import gzip
import hashlib
import io
import json
import os
import re
import shutil
import sys
from pathlib import Path
from urllib.parse import quote

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
os.environ["TM_VIEWS_PREFIX"] = "tm-routesraw-"
os.environ["TM_VIEWS_SECRET_KEY"] = "routesraw-corpus-secret-key-0123456789abcd"
sys.path.insert(0, str(HERE.parents[1] / "viewtest"))
sys.path.insert(0, str(HERE.parents[1] / "routes" / "testdata"))

import harness  # noqa: E402
from harness import BASE, CFG, NOW, OTP_KEY, ROOT, SETTINGS, TMP, V1, run  # noqa: E402

import shapes  # noqa: E402
from core import config as cfg_mod  # noqa: E402
from core import env as env_mod  # noqa: E402

C = str(CFG)
ENV_SRC = (V1 / "core" / "env.py").read_text()
ENV_BLOCK = ENV_SRC[ENV_SRC.index("_config_dir = os.environ.get('CONFIG_DIR', '').strip()"):
                    ENV_SRC.index("MULTI_CONFIG = len(CONFIG_PATHS) > 1") + len("MULTI_CONFIG = len(CONFIG_PATHS) > 1")]
env_mod.BACKUP_DIR = str(CFG / "backups")
harness.record_pushes()
import time as _time  # noqa: E402
from core import backups as _backups  # noqa: E402
_backups._stamp = lambda: _time.strftime("%Y%m%d_%H%M%S", _time.gmtime(NOW))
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


harness.reset = _reset

SKIP = {".secret_key", ".otp_key", "notifications.yml", ".rate_limits.json", "manager.yml"}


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
            else:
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
            if not os.path.isfile(p):
                out[key] = "special"
                continue
            try:
                data = open(p, "rb").read().decode("utf-8", "replace")
            except OSError:
                data = "<unreadable>"
            out[key] = "%o:" % (st.st_mode & 0o777) + data.replace(C, "<CFG>")
    return out


def _restore_modes():
    for root, dirs, files in os.walk(CFG):
        for d in dirs:
            p = os.path.join(root, d)
            if not os.path.islink(p):
                os.chmod(p, 0o755)


for k in ("CONFIG_DIR", "CONFIG_PATH", "BACKUP_KEEP_COUNT"):
    os.environ.pop(k, None)

ENV_KEYS = ("CONFIG_DIR", "CONFIG_PATHS", "CONFIG_PATH")
SETTINGS.clear()
LAYOUT_ENV = {
    "single": {"CONFIG_PATHS": "<CFG>/dynamic.yml"},
    "multi": {"CONFIG_PATHS": "<CFG>/dynamic.yml,<CFG>/b.yml"},
    "dir": {"CONFIG_DIR": "<CFG>/tree"},
    "root": {"CONFIG_DIR": "<CFG>"},
}
TS = BASE + "traefik_api_url: http://traefik:8080\n"
EXTRA = {
    "plain": "",
    "keep1": "backup_keep_count: 1\n",
    "keepstr": "backup_keep_count: '2'\n",
    "git": "git_backup_enabled: true\ngit_backup_auto_push: true\ngit_backup_repo: https://git.example.test/r.git\n",
    "git-manual": "git_backup_enabled: true\ngit_backup_auto_push: false\ngit_backup_repo: https://git.example.test/r.git\n",
    "unreadable": "x: [\n",
}
for name, extra in EXTRA.items():
    for lname, lenv in LAYOUT_ENV.items():
        e = {k: v.replace("<CFG>", C) for k, v in lenv.items()}
        for k in ENV_KEYS:
            e.setdefault(k, None)
        SETTINGS[f"{name}@{lname}"] = {"yaml": TS + extra, "env": {k: v for k, v in e.items() if v is not None}}
SETTINGS["authoff@single"] = {"yaml": TS.replace("auth_enabled: true", "auth_enabled: false"),
                              "env": {"CONFIG_PATHS": C + "/dynamic.yml"}}
SETTINGS["_pop"] = {"yaml": TS, "env": {k: "" for k in ENV_KEYS}}

FIXTURES = sorted(p.name for p in (ROOT / "contract" / "upgrade" / "fixtures").iterdir())
CONTRACT = (ROOT / "contract" / "fixture" / "config" / "dynamic.yml").read_text()
OTHER = shapes.OTHER["b.yml"]


def files_for(layout, text, other=None, extra=()):
    if layout == "dir":
        out = [{"path": "tree/dynamic.yml", "file": text}]
        if other is not None:
            out.append({"path": "tree/b.yml", "file": other})
    else:
        out = [{"path": "dynamic.yml", "file": text}]
        if layout == "multi" or (layout == "root" and other is not None):
            out.append({"path": "b.yml", "file": other if other is not None else OTHER})
    return out + list(extra)


M = "  middlewares:\n"
RAW = {
    "deps-local": "http:\n  routers:\n    web:\n      rule: Host(`w`)\n      service: web\n"
                  "      middlewares: [auth, 'auth@file', hdr@docker, chain-a]\n      tls: {options: modern@file}\n"
                  "  services:\n    web:\n      loadBalancer:\n        servers: [{url: 'http://w'}]\n        serversTransport: tr\n"
                  "  serversTransports:\n    tr: {insecureSkipVerify: true}\n"
                  "  middlewares:\n    auth: {basicAuth: {users: ['a:b']}}\n"
                  "    chain-a:\n      chain:\n        middlewares: [auth, gone, other@docker]\n"
                  "    errs:\n      errors: {service: nosvc, query: /e}\n"
                  "tls:\n  options:\n    modern: {minVersion: VersionTLS13}\n",
    "deps-other": "http:\n  routers:\n    web:\n      rule: Host(`w`)\n      service: web\n      middlewares: [b-headers, local]\n"
                  "  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}], serversTransport: btr}}\n"
                  "  middlewares:\n    local: {chain: {middlewares: [b-headers, missing-one]}}\n"
                  "tcp:\n  routers:\n    db: {rule: HostSNI(`*`), service: db, tls: {options: bopt}}\n",
    "warn-tap": "http:\n  routers:\n    web: {rule: Host(`w`), service: web, middlewares: [t, e]}\n"
                "  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n"
                "  middlewares:\n    t: {tap: {request: {service: ' tapsvc '}, response: {service: web@file}}}\n"
                "    e: {errors: {service: other@docker}, chain: {middlewares: 'web-x@file'}}\n",
    "svc-forms": "http:\n  routers:\n    at: {rule: Host(`a`), service: web@file}\n    quoted: {rule: Host(`q`), service: 'web'}\n"
                 "    dq: {rule: Host(`d`), service: \"123\"}\n    none: {rule: Host(`n`)}\n    nullsvc: {rule: Host(`x`), service: }\n"
                 "    intsvc: {rule: Host(`i`), service: 5}\n    empty: {}\n    nul:\n    str: text\n"
                 "  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n    '123': {loadBalancer: {servers: []}}\n"
                 "    none: {weighted: {services: [{name: web}]}}\n    emptysvc: ''\n",
    "flow-block": "http:\n  routers:\n    web:\n      rule: Host(`w`)\n      service: web\n      entryPoints:\n        - web\n"
                  "        - websecure\n      tls:\n        certResolver: le\n        domains:\n          - main: example.com\n"
                  "            sans: [a.example.com, b.example.com]\n      priority: 10\n      ruleSyntax: v3\n"
                  "  services:\n    web:\n      loadBalancer:\n        servers:\n          - url: http://w:1\n"
                  "          - url: \"http://w:2\"\n        passHostHeader: false\n        healthCheck: {path: /h, interval: 10s}\n"
                  "        sticky:\n          cookie:\n            name: s\n            secure: true\n",
    "templates": "http:\n  routers:\n    tpl:\n      rule: Host(`{{ env \"DOMAIN\" }}`)\n      service: tpl\n"
                 "      middlewares: [\"{{ .Mw }}\"]\n    k-{{ .N }}: {rule: Host(`k`), service: tpl}\n"
                 "  services:\n    tpl: {loadBalancer: {servers: [{url: 'http://{{ .Host }}:80'}]}}\n",
    "comments-elsewhere": "# top comment\n\ntcp:\n  routers:\n    db: {rule: HostSNI(`*`), service: db}  # eol\n  # inside tcp\n"
                          "  services:\n    db: {loadBalancer: {servers: [{address: 'a:1'}]}}\n\n"
                          "http:\n  routers:\n    web:\n      rule: Host(`w`)\n      service: web\n"
                          "  services:\n    web:\n      loadBalancer:\n        servers:\n          - url: http://w\n",
    "comments-router": "http:\n  routers:\n    web:  # the web router\n      rule: Host(`w`)\n      # note\n      service: web\n"
                       "  services:\n    web:\n      loadBalancer:\n        servers:\n          - url: http://w\n",
    "comments-after": "http:\n  routers:\n    web:\n      rule: Host(`w`)\n      service: web\n    # between\n    api: {rule: Host(`a`), service: web}\n"
                      "  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n",
    "blank-lines": "http:\n  routers:\n    web:\n      rule: Host(`w`)\n      service: web\n\n    api: {rule: Host(`a`), service: web}\n\n"
                   "  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n",
    "block-scalars": "http:\n  routers:\n    web:\n      rule: >-\n        Host(`w`) &&\n        PathPrefix(`/x`)\n      service: web\n"
                     "  services:\n    web:\n      loadBalancer:\n        servers:\n          - url: http://w\n"
                     "  middlewares:\n    p:\n      plugin:\n        x:\n          s: |\n            one\n            two\n",
    "plugin-mw": "http:\n  routers:\n    web: {rule: Host(`w`), service: web, middlewares: [p]}\n"
                 "  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n"
                 "  middlewares:\n    p:\n      plugin:\n        x:\n          s: |\n            one\n            two\n          f: >\n            folded\n            text\n",
    "tcp-udp": "tcp:\n  routers:\n    db:\n      rule: HostSNI(`db`)\n      service: db\n      tls: {passthrough: true, options: tcpopt}\n"
               "  services:\n    db:\n      loadBalancer:\n        servers: [{address: '10.0.0.1:5432'}]\n        serversTransport: ttr\n"
               "  serversTransports:\n    ttr: {dialTimeout: 5s}\n  middlewares:\n    ipw: {ipAllowList: {sourceRange: [10.0.0.0/8]}}\n"
               "udp:\n  routers:\n    dns: {entryPoints: [dns], service: dns}\n  services:\n    dns: {loadBalancer: {servers: [{address: '1.1.1.1:53'}]}}\n"
               "tls:\n  options:\n    tcpopt: {minVersion: VersionTLS12}\n",
    "values": "http:\n  routers:\n    web: {rule: Host(`w`), service: web, priority: 0x1F, observability: {accessLogs: false}}\n"
              "    'caf\u00e9': {rule: \"Host(`caf\u00e9`)\", service: web}\n    \"emoji-\U0001f600\": {rule: Host(`e`), service: web}\n"
              "  services:\n    web: {loadBalancer: {servers: [{url: 'http://w', weight: 1.5}], responseForwarding: {flushInterval: -1}}}\n",
    "anchors": "http:\n  routers:\n    web: &r {rule: Host(`w`), service: web}\n    api: *r\n"
               "  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n",
    "dup": "http:\n  routers:\n    web: {rule: Host(`w`)}\n    web: {rule: Host(`x`)}\n",
    "broken": "http:\n  routers:\n    web: [\n",
    "list-root": "- a\n- b\n",
    "empty": "",
    "null-sections": "http:\n  routers:\n    web: {rule: Host(`w`), service: web}\n  services:\n  middlewares:\ntcp:\nudp:\n  routers:\ntls:\n",
    "proto-str": "http:\n  routers:\n    web: {rule: Host(`w`), service: web}\ntcp: text\n",
    "routers-list": "tcp:\n  routers: [web]\nhttp:\n  routers:\n    web: {rule: Host(`w`), service: web}\n",
    "mw-forms": "http:\n  routers:\n    a: {rule: Host(`a`), service: s, middlewares: one}\n    b: {rule: Host(`b`), service: s, middlewares: {one: x, two: y}}\n"
                "    c: {rule: Host(`c`), service: s, middlewares: [one, null, '', ' two ']}\n    d: {rule: Host(`d`), service: s, middlewares: 5}\n"
                "    e: {rule: Host(`e`), service: s, middlewares: [7]}\n"
                "  middlewares:\n    one: {headers: {frameDeny: true}}\n    two: {headers: {frameDeny: true}}\n    ' two ': {headers: {}}\n",
    "tls-forms": "http:\n  routers:\n    a: {rule: Host(`a`), service: s, tls: {options: default}}\n    b: {rule: Host(`b`), service: s, tls: true}\n"
                 "    c: {rule: Host(`c`), service: s, tls: {options: 'opt@kubernetescrd'}}\n    d: {rule: Host(`d`), service: s, tls: {options: opt}}\n"
                 "tls:\n  options:\n    opt: {sniStrict: true}\n    default: {minVersion: VersionTLS12}\n",
    "dep-null": "http:\n  routers:\n    web: {rule: Host(`w`), service: web, middlewares: [m, n]}\n  services:\n    web:\n  middlewares:\n    m:\n    n: text\n",
    "empty-flow": "http:\n  routers: {}\n  services: {}\n",
    "tls-empty": "http:\n  routers:\n    web: {rule: Host(`w`), service: web}\n  services:\n    web: {loadBalancer: {servers: []}}\n"
                 "tls:\n  options:\n  stores:\n  certificates: []\n  other: 1\n",
}
OTHERS = {
    "deps-other": "http:\n  middlewares:\n    b-headers:\n      headers:\n        frameDeny: true\n"
                  "  serversTransports:\n    btr: {serverName: b}\n"
                  "tcp:\n  routers:\n    other: {rule: HostSNI(`o`), service: db}\n"
                  "tls:\n  options:\n    bopt: {minVersion: VersionTLS13}\n",
    "broken-other": "http:\n  middlewares:\n    b-headers: [\n",
    "dup-other": "http:\n  middlewares:\n    b-headers: {headers: {}}\n    b-headers: {headers: {}}\n",
}

REQ = []


def add(name, tree, layouts=("single",), paths=(), callers=("session",), settings=("plain",), method="GET", body=None,
        ctype=None, odd_any=False):
    REQ.append({"name": name, "tree": tree, "layouts": layouts, "paths": paths, "callers": callers, "settings": settings,
                "method": method, "body": body, "ctype": ctype})


def rp(rid):
    return "/api/routes/" + quote(rid, safe=":%") + "/raw"


ALL = ("single", "multi", "dir")
for v in FIXTURES:
    text = (ROOT / "contract" / "upgrade" / "fixtures" / v / "config" / "dynamic.yml").read_text()
    add(f"fx-{v}", lambda lay, t=text: files_for(lay, t), ALL,
        [rp("web"), rp("db"), rp("nope"), rp("dynamic.yml::web"), rp("dynamic::db"), rp("b.yml::web")])
add("contract", lambda lay: files_for(lay, CONTRACT), ALL + ("root",),
    [rp("app"), rp("api"), rp("db"), rp("nope"), rp("dynamic.yml::api"), rp("..%2F..%2F..%2Fetc%2Fpasswd::app"),
     rp("..%2Fmanager.yml::password_hash"), rp("manager::app"), rp("b::app"), rp(" dynamic.yml ::app"), rp("::app"),
     rp("dynamic.yml::"), rp("a::b::c"), rp("%2E%2E::app"), rp("backups::app")])
for name, text in RAW.items():
    other = OTHERS.get(name)
    add(f"raw-{name}", lambda lay, t=text, o=other: files_for(lay, t, o), ALL,
        [rp(r) for r in ("web", "db", "dns", "api", "at", "quoted", "dq", "none", "nullsvc", "intsvc", "empty", "nul", "str", "tpl",
                         "k-{{ .N }}", "caf\u00e9", "emoji-\U0001f600", "a", "b", "c", "d", "e")])
for oname in ("broken-other", "dup-other"):
    add(f"other-{oname}", lambda lay, o=OTHERS[oname]: files_for(lay, RAW["deps-other"], o), ("multi", "dir"), [rp("web")])
add("other-is-dir", lambda lay: [{"path": "dynamic.yml", "file": RAW["deps-other"]}, {"path": "b.yml", "dir": True}], ("multi",),
    [rp("web"), rp("db"), rp("b.yml::web")])
NULL_OWN = ("http:\n  routers:\n    web: {rule: Host(`w`), service: web, middlewares: [m, b-headers]}\n"
            "  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n  middlewares:\n    m:\n    b-headers:\n")
NULL_OTHER = "http:\n  middlewares:\n    m: {headers: {frameDeny: true}}\n    b-headers: {headers: {frameDeny: false}}\n"
add("null-own", lambda lay: files_for(lay, NULL_OWN, NULL_OTHER), ("multi", "dir"), [rp("web")])
add("dup-names-rev", lambda lay: [{"path": "tree/a/dynamic.yml", "file": OTHERS["deps-other"]},
                                  {"path": "tree/b/dynamic.yml", "file": RAW["deps-other"]}], ("dir",), [rp("web"), rp("db")])
add("dir-as-file", lambda lay: [{"path": "dynamic.yml", "dir": True}] if lay != "dir" else [{"path": "tree/dynamic.yml", "dir": True}],
    ("single", "dir"), [rp("web"), rp("dynamic.yml::web")])
add("missing-file", lambda lay: [], ("single", "multi", "dir"), [rp("web")])
add("locked-file", lambda lay: files_for(lay, CONTRACT) + [{"path": "dynamic.yml" if lay != "dir" else "tree/dynamic.yml", "mode": 0o200}],
    ("single", "dir"), [rp("app")])
add("symlink", lambda lay: [{"path": "real.yml", "file": CONTRACT}, {"path": "dynamic.yml", "link": "<CFG>/real.yml"}], ("single",),
    [rp("app"), rp("dynamic.yml::app")])
add("dup-names", lambda lay: [{"path": "tree/a/dynamic.yml", "file": RAW["deps-other"]},
                              {"path": "tree/b/dynamic.yml", "file": OTHERS["deps-other"]}], ("dir",), [rp("web"), rp("dynamic.yml::web")])
add("symlink-out", lambda lay: [{"path": "outside.yml", "file": CONTRACT}, {"path": "tree/dynamic.yml", "file": RAW["deps-local"]},
                                {"path": "tree/evil.yml", "link": "<CFG>/outside.yml"}, {"path": "tree/inner.yml", "link": "<CFG>/tree/dynamic.yml"}],
    ("dir",), [rp("evil::app"), rp("evil.yml::app"), rp("inner::web"), rp("app"), rp("web")])
WIDE = "http:\n  routers:\n    web: {rule: Host(`w`), service: web, entryPoints: [" + ", ".join(f"ep{i}" for i in range(700)) + "]}\n" \
       "    narrow: {rule: Host(`n`), service: web}\n  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n"
add("wide", lambda lay: files_for(lay, WIDE), ("single",), [rp("web"), rp("narrow")])
add("callers", lambda lay: files_for(lay, CONTRACT), ("single",), [rp("app"), rp("nope")],
    callers=("session", "key", "anon", "badkey", "german"))
add("callers-off", lambda lay: files_for(lay, CONTRACT), ("single",), [rp("app")], callers=("anon",), settings=("authoff",))
add("unreadable-settings", lambda lay: files_for(lay, CONTRACT), ("single",), [rp("app")], settings=("unreadable",))
add("head", lambda lay: files_for(lay, CONTRACT), ("single",), [rp("app")], method="HEAD")
add("odd-paths", lambda lay: files_for(lay, CONTRACT), ("single",),
    ["/api/routes//raw", "/api/routes/app//raw", "/api/routes/a%2F%2Fb/raw", "/api/routes/app%2F/raw", "/api/routes/x/raw/raw",
     "/de/api/routes/app/raw", "/api/routes/app/raw?x=1"])


def content_body(content, **kw):
    d = {"content": content}
    d.update(kw)
    return json.dumps(d)


POSTS = []


def post(name, tree, layouts, path, body, settings=("plain",), callers=("session",), ctype=None):
    add("p-" + name, tree, layouts, (path,), callers, settings, "POST", body, ctype)


WEB_EDIT = ("http:\n  routers:\n    web:\n      rule: Host(`edited.example.com`)\n      entryPoints:\n        - websecure\n"
            "      service: web-service\n  services:\n    web-service:\n      loadBalancer:\n        servers:\n"
            "          - url: http://10.0.0.99:8080\n")
DB_EDIT = ("tcp:\n  routers:\n    db:\n      rule: HostSNI(`db2.example.com`)\n      service: db-service\n"
           "  services:\n    db-service:\n      loadBalancer:\n        servers:\n          - address: 10.0.0.21:5432\n")
RENAME = WEB_EDIT.replace("    web:\n", "    web-renamed:\n")
for v in FIXTURES:
    text = (ROOT / "contract" / "upgrade" / "fixtures" / v / "config" / "dynamic.yml").read_text()
    tree = (lambda lay, t=text: files_for(lay, t))
    POSTS.append((f"fx-{v}", tree, ALL, ["web", "db", "dynamic.yml::web"]))
    post(f"fx-{v}-edit", tree, ALL, rp("web"), content_body(WEB_EDIT))
    post(f"fx-{v}-edit-tcp", tree, ("single", "dir"), rp("db"), content_body(DB_EDIT))
    post(f"fx-{v}-rename", tree, ("single", "dir"), rp("dynamic.yml::web"), content_body(RENAME))
    post(f"fx-{v}-empty-map", tree, ("single",), rp("web"), content_body("{}\n"))
    post(f"fx-{v}-keep1", tree, ("single",), rp("web"), content_body(WEB_EDIT), settings=("keep1",))
POSTS.append(("contract", lambda lay: files_for(lay, CONTRACT), ALL + ("root",), ["app", "api", "db", "dynamic.yml::api"]))
for name in RAW:
    POSTS.append((f"raw-{name}", lambda lay, t=RAW[name], o=OTHERS.get(name): files_for(lay, t, o), ALL,
                  ["web", "db", "dns", "at", "quoted", "dq", "none", "intsvc", "empty", "tpl", "a", "b", "c", "d", "caf\u00e9"]))

SH_T = ("http:\n  routers:\n    web:\n      rule: Host(`w`)\n      service: web\n      middlewares:\n        - b-headers\n        - wh\n"
        "  services:\n    web:\n      loadBalancer:\n        servers:\n          - url: http://w\n"
        "  middlewares:\n    wh:\n      headers:\n        customRequestHeaders:\n          X-A: a\n    unused: {headers: {}}\n")
SH_O = ("http:\n  routers:\n    other:\n      rule: Host(`o`)\n      service: web\n      middlewares:\n        - b-headers\n"
        "    other2: {rule: Host(`o2`), service: web, middlewares: [b-headers]}\n    third: {rule: Host(`o3`), service: web, middlewares: [b-headers]}\n"
        "    fourth: {rule: Host(`o4`), service: web, middlewares: [wh]}\n"
        "  middlewares:\n    b-headers:\n      headers:\n        frameDeny: true\n")
SH_FP = hashlib.sha256(SH_O.encode()).hexdigest()[:16]
SH_C = ("http:\n  routers:\n    web:\n      rule: Host(`w`)\n      service: web\n      middlewares:\n        - b-headers\n        - wh\n"
        "  services:\n    web:\n      loadBalancer:\n        servers:\n          - url: http://w\n"
        "  middlewares:\n    b-headers:\n      headers:\n        frameDeny: {fd}\n"
        "    wh:\n      headers:\n        customRequestHeaders:\n          X-A: a\n")
same = SH_C.replace("{fd}", "true")
changed = SH_C.replace("{fd}", "false")
sh_tree = (lambda lay: files_for(lay, SH_T, SH_O))
SHL = ("multi", "dir", "root")
post("sh-unchanged", sh_tree, SHL, rp("web"), content_body(same))
post("sh-changed", sh_tree, SHL, rp("web"), content_body(changed))
post("sh-changed-german", sh_tree, ("multi",), rp("web"), content_body(changed), callers=("german",))
post("sh-apply", sh_tree, SHL, rp("web"), content_body(changed, applyShared=True))
post("sh-apply-keep1", sh_tree, ("multi",), rp("web"), content_body(changed, applyShared=True), settings=("keep1", "keepstr"))
post("sh-apply-fp-ok", sh_tree, ("multi",), rp("web"), content_body(changed, applyShared=True, fingerprints={"b.yml": SH_FP}))
post("sh-apply-fp-stale", sh_tree, ("multi",), rp("web"), content_body(changed, applyShared=True, fingerprints={"b.yml": "0000000000000000"}))
post("sh-apply-fp-stale-german", sh_tree, ("multi",), rp("web"), content_body(changed, applyShared=True, fingerprints={"b.yml": "x"}),
     callers=("german",))
post("sh-apply-fp-num", sh_tree, ("multi",), rp("web"), content_body(changed, applyShared=True, fingerprints={"b.yml": 5}))
post("sh-apply-fp-empty", sh_tree, ("multi",), rp("web"), content_body(changed, applyShared=True, fingerprints={"b.yml": ""}))
post("sh-apply-fp-list", sh_tree, ("multi",), rp("web"), content_body(changed, applyShared=True, fingerprints=["b.yml"]))
post("sh-apply-fp-other", sh_tree, ("multi",), rp("web"), content_body(changed, applyShared=True, fingerprints={"dynamic.yml": "1"}))
post("sh-apply-falsy", sh_tree, ("multi",), rp("web"), content_body(changed, applyShared=0))
post("sh-readonly", lambda lay: files_for(lay, SH_T, SH_O) + [{"path": "b.yml" if lay != "dir" else "tree/b.yml", "mode": 0o444}],
     ("multi", "dir"), rp("web"), content_body(changed, applyShared=True))
post("sh-readonly-unchanged", lambda lay: files_for(lay, SH_T, SH_O) + [{"path": "b.yml" if lay != "dir" else "tree/b.yml", "mode": 0o444}],
     ("multi",), rp("web"), content_body(same))
RENAMED = same.replace("        - b-headers\n", "        - b-headers-new\n").replace("    b-headers:\n", "    b-headers-new:\n")
post("sh-renamed", sh_tree, SHL, rp("web"), content_body(RENAMED))
RENAMED_KEY = same.replace("    b-headers:\n", "    b-headers-x:\n")
post("sh-renamed-key", sh_tree, SHL, rp("web"), content_body(RENAMED_KEY))
post("sh-renamed-key-german", sh_tree, ("multi",), rp("web"), content_body(RENAMED_KEY), callers=("german",))
post("other-is-dir", lambda lay: [{"path": "dynamic.yml", "file": SH_T}, {"path": "b.yml", "dir": True}], ("multi",), rp("web"),
     content_body(same))
post("null-own", lambda lay: files_for(lay, NULL_OWN, NULL_OTHER), ("multi",), rp("web"),
     content_body("http:\n  routers:\n    web: {rule: Host(`w`), service: web, middlewares: [m]}\n  services:\n    web: {loadBalancer: {servers: []}}\n"
                  "  middlewares:\n    m: {headers: {frameDeny: false}}\n", applyShared=True))
COPY = same.replace("        - wh\n", "        - wh2\n").replace("    wh:\n", "    wh2:\n")
post("copy", sh_tree, SHL, rp("web"), content_body(COPY))
post("copy-apply", sh_tree, SHL, rp("web"), content_body(COPY, applyRename=True))
post("copy-apply-str", sh_tree, ("multi",), rp("web"), content_body(COPY, applyRename="yes"))
COPY_DIFF = COPY.replace("X-A: a", "X-A: b")
post("copy-different", sh_tree, ("multi",), rp("web"), content_body(COPY_DIFF))
MISSING = {
    "mw": "http:\n  routers:\n    web: {rule: Host(`w`), service: web, middlewares: [nope, nope@file, x@docker, b-headers]}\n"
          "  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n",
    "svc": "http:\n  routers:\n    web: {rule: Host(`w`), service: ghost}\n",
    "svc-default": "http:\n  routers:\n    ghost: {rule: Host(`w`)}\n",
    "svc-at": "http:\n  routers:\n    web: {rule: Host(`w`), service: api@internal}\n",
    "transport": "http:\n  routers:\n    web: {rule: Host(`w`), service: web}\n  services:\n    web: {loadBalancer: {servers: [], serversTransport: gone}}\n",
    "tls": "http:\n  routers:\n    web: {rule: Host(`w`), service: web, tls: {options: gone}}\n  services:\n    web: {loadBalancer: {servers: []}}\n",
    "tls-default": "http:\n  routers:\n    web: {rule: Host(`w`), service: web, tls: {options: default}}\n  services:\n    web: {loadBalancer: {servers: []}}\n",
    "chain": "http:\n  routers:\n    web: {rule: Host(`w`), service: web, middlewares: [c]}\n  services:\n    web: {loadBalancer: {servers: []}}\n"
             "  middlewares:\n    c: {chain: {middlewares: [b-headers, lost]}, errors: {service: lostsvc}}\n",
    "several": "http:\n  routers:\n    web: {rule: Host(`w`), service: s1, middlewares: [m1, m2, m1]}\n"
               "tcp:\n  routers:\n    t: {rule: HostSNI(`*`), service: s2, tls: {options: o1}}\n",
    "tcp-only": "tcp:\n  routers:\n    web: {rule: HostSNI(`*`), service: web}\n  services:\n    web: {loadBalancer: {servers: [{address: 'a:1'}]}}\n",
    "udp": "udp:\n  routers:\n    web: {entryPoints: [dns], service: web}\n  services:\n    web: {loadBalancer: {servers: [{address: 'a:53'}]}}\n",
}
for k, body in MISSING.items():
    post(f"ref-{k}", sh_tree, ("multi",), rp("web"), content_body(body))
    post(f"ref-{k}-german", sh_tree, ("multi",), rp("web"), content_body(body), callers=("german",))
EDITS = {
    "add-mw": "http:\n  routers:\n    web:\n      rule: Host(`w`)\n      service: web\n      middlewares: [new-mw]\n"
              "  services:\n    web:\n      loadBalancer:\n        servers:\n          - url: http://w\n"
              "  middlewares:\n    new-mw:\n      headers:\n        frameDeny: true\n",
    "add-tls": "http:\n  routers:\n    web:\n      rule: Host(`w`)\n      service: web\n      tls:\n        options: newopt\n"
               "  services:\n    web:\n      loadBalancer:\n        servers:\n          - url: http://w\n"
               "tls:\n  options:\n    newopt:\n      minVersion: VersionTLS13\n",
    "add-transport": "http:\n  routers:\n    web: {rule: Host(`w`), service: web}\n"
                     "  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}], serversTransport: nt}}\n"
                     "  serversTransports:\n    nt: {insecureSkipVerify: true}\n",
    "move-tcp": "tcp:\n  routers:\n    web: {rule: HostSNI(`*`), service: web}\n  services:\n    web: {loadBalancer: {servers: [{address: 'a:1'}]}}\n",
    "two-routers": "http:\n  routers:\n    web: {rule: Host(`w`), service: web}\n    web-extra: {rule: Host(`x`), service: web}\n"
                   "  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n",
    "quoted": "http:\n  routers:\n    'web':\n      rule: 'Host(`w`)'\n      service: \"web\"\n      priority: '5'\n"
              "  services:\n    \"web\":\n      loadBalancer:\n        servers:\n          - url: 'http://w'\n",
    "flow": "http: {routers: {web: {rule: Host(`w`), service: web}}, services: {web: {loadBalancer: {servers: [{url: 'http://w'}]}}}}\n",
    "templates": "http:\n  routers:\n    web:\n      rule: Host(`{{ env \"D\" }}`) || Host(`{{.X}}`)\n      service: web\n"
                 "    \"{{ .Name }}-r\": {rule: \"{{ .R }}\", service: web}\n"
                 "  services:\n    web: {loadBalancer: {servers: [{url: 'http://{{ .H }}'}]}}\n",
    "templates-odd": "http:\n  routers:\n    web: {rule: \"{{{ x }}} {{a}}{{b}} }}{{\", service: web}\n"
                     "  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n",
    "literal": "http:\n  routers:\n    web:\n      rule: |-\n        Host(`w`)\n      service: web\n"
               "  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n"
               "  middlewares:\n    pm:\n      plugin:\n        x:\n          f: >\n            folded\n            text\n\n            more\n",
    "unicode": "http:\n  routers:\n    web: {rule: \"Host(`caf\u00e9.example`)\", service: web}\n"
               "  services:\n    web: {loadBalancer: {servers: [{url: 'http://\u00e9'}]}}\n",
    "values": "http:\n  routers:\n    web: {rule: Host(`w`), service: web, priority: 0x10, x: 1_000, y: 1.50, z: yes, n: ~, t: True}\n"
              "  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n",
    "comment": "http:\n  routers:\n    web:  # mine\n      rule: Host(`w`)\n      service: web\n",
    "blank": "http:\n  routers:\n    web:\n      rule: Host(`w`)\n\n      service: web\n",
    "trailing": "http:\n  routers:\n    web: {rule: Host(`w`), service: web}\n\n\n",
    "crlf": "http:\r\n  routers:\r\n    web: {rule: Host(`w`), service: web}\r\n",
    "tabs": "http:\n\trouters: {}\n",
    "anchors": "x: &a {rule: Host(`w`)}\nhttp:\n  routers:\n    web: *a\n",
    "dup": "http:\n  routers:\n    web: {rule: Host(`w`)}\n    web: {rule: Host(`x`)}\n",
    "invalid": "http: [unclosed",
    "invalid2": "http:\n  routers:\n   web: 1\n  x: 2\n",
    "list": "- just\n- a list\n",
    "scalar": "just text\n",
    "comment-only": "# nothing here\n",
    "nulls": "http:\n  routers:\n  services:\ntcp:\n",
    "http-null": "http:\n",
    "proto-str": "http: text\n",
    "proto-list": "tcp: [1, 2]\n",
    "routers-list": "http:\n  routers: [a]\n",
    "routers-str": "http:\n  routers: abc\n",
    "mw-list": "http:\n  middlewares: [a]\n  routers:\n    web: {rule: Host(`w`), service: web}\n",
    "tls-str": "tls: abc\n",
    "tls-options-list": "tls:\n  options: [a]\n",
    "tls-certs": "tls:\n  certificates:\n    - certFile: /c\n",
    "big": "http:\n  routers:\n" + "".join(f"    r{i}: {{rule: Host(`r{i}`), service: web}}\n" for i in range(1200)),
    "deep": "x: " + "[" * 120 + "]" * 120 + "\n",
    "markers": "http:\n  routers:\n    web: {rule: __TM_TEMPLATE_0__, service: web}\n",
    "markers2": "http:\n  routers:\n    web: {rule: TM_USER_1, service: web}\n",
    "bom": "\ufeffhttp:\n  routers:\n    web: {rule: Host(`w`), service: web}\n",
    "multi-doc": "http: {}\n---\nhttp: {}\n",
}
for k, body in EDITS.items():
    post(f"edit-{k}", lambda lay: files_for(lay, CONTRACT.replace("    app:\n", "    web:\n").replace("service: app-service", "service: web")
                                            .replace("    app-service:\n", "    web:\n")), ("single", "dir"), rp("web"), content_body(body))
    post(f"edit-{k}-sh", sh_tree, ("multi",), rp("web"), content_body(body))
for k in ("comments-elsewhere", "comments-router", "comments-after", "blank-lines", "block-scalars", "plugin-mw", "templates",
          "null-sections", "empty-flow", "tls-empty", "proto-str", "routers-list", "values", "tcp-udp", "deps-local", "svc-forms", "list-root", "empty"):
    post(f"file-{k}", lambda lay, t=RAW[k]: files_for(lay, t), ("single", "dir"), rp("web"), content_body(EDITS["add-mw"]))
    post(f"file-{k}-tcp", lambda lay, t=RAW[k]: files_for(lay, t), ("single",), rp("dynamic.yml::web"), content_body(EDITS["move-tcp"]))
NEWFILE = "http:\n  routers:\n    web: {rule: Host(`n`), service: web}\n  services:\n    web: {loadBalancer: {servers: [{url: 'http://n'}]}}\n"
for rid in ("newfile::web", "newfile.yaml::web", "..::web", " spaced ::web", "manager::web", "backups::web", "sub%2Fx::web",
            "..%2Fmanager.yml::web", "..%2F..%2Fetc%2Fpasswd::web", "%2Fetc%2Fhosts::web", "dynamic::web", "b.yml::web",
            "b.yml::other", "ghost", "dynamic.yml::ghost", "a\\b::web"):
    post(f"target-{rid}", lambda lay: files_for(lay, SH_T, SH_O), ("single", "multi", "dir", "root"), rp(rid), content_body(NEWFILE))
post("target-symlink-out", lambda lay: [{"path": "outside.yml", "file": SH_T}, {"path": "tree/dynamic.yml", "file": SH_T},
                                        {"path": "tree/evil.yml", "link": "<CFG>/outside.yml"}], ("dir",), rp("evil::web"), content_body(NEWFILE))
post("target-symlink-in", lambda lay: [{"path": "tree/dynamic.yml", "file": SH_T}, {"path": "tree/inner.yml", "link": "<CFG>/tree/dynamic.yml"}],
     ("dir",), rp("inner::web"), content_body(NEWFILE))
post("wide-edit", lambda lay: files_for(lay, WIDE), ("single",), rp("narrow"), content_body(EDITS["add-mw"]))
post("target-readonly-file", lambda lay: files_for(lay, SH_T) + [{"path": "dynamic.yml" if lay != "dir" else "tree/dynamic.yml", "mode": 0o444}],
     ("single", "dir"), rp("web"), content_body(EDITS["add-mw"]))
post("target-readonly-dir", lambda lay: files_for(lay, SH_T) + [{"path": "tree", "mode": 0o555}], ("dir",), rp("web"), content_body(EDITS["add-mw"]))
post("target-symlink", lambda lay: [{"path": "real.yml", "file": SH_T}, {"path": "dynamic.yml", "link": "<CFG>/real.yml"}], ("single",),
     rp("web"), content_body(EDITS["add-mw"]))
post("target-backups-file", lambda lay: files_for(lay, SH_T) + [{"path": "backups", "file": "x"}], ("single",), rp("web"), content_body(EDITS["add-mw"]))
post("target-backups-readonly", lambda lay: files_for(lay, SH_T) + [{"path": "backups", "dir": True}, {"path": "backups", "mode": 0o555}],
     ("single",), rp("web"), content_body(EDITS["add-mw"]))
post("prune", lambda lay: files_for(lay, SH_T) + [{"path": f"backups/dynamic.yml.2025010{i}_000000.bak", "file": f"old{i}"} for i in range(1, 4)]
     + [{"path": "backups/b.yml.20250101_000000.bak", "file": "b"}], ("single",), rp("web"), content_body(EDITS["add-mw"]),
     settings=("plain", "keep1", "keepstr"))
post("dup-names", lambda lay: [{"path": "tree/a/dynamic.yml", "file": SH_T}, {"path": "tree/b/dynamic.yml", "file": SH_O}], ("dir",),
     rp("web"), content_body(changed, applyShared=True))
post("dup-names-keep", lambda lay: [{"path": "tree/a/dynamic.yml", "file": SH_T}, {"path": "tree/b/dynamic.yml", "file": SH_O},
                                    {"path": "backups/a__dynamic.yml.20250101_000000.bak", "file": "x"}], ("dir",),
     rp("web"), content_body(changed, applyShared=True), settings=("keep1",))
post("git", sh_tree, ("multi",), rp("web"), content_body(changed, applyShared=True), settings=("git", "git-manual"))
post("unreadable-settings", sh_tree, ("multi",), rp("web"), content_body(same), settings=("unreadable",))
BODIES = {
    "not-json": ("content=x", None), "form": ("content=http%3A+%7B%7D", "application/x-www-form-urlencoded"),
    "text-ctype": (content_body(EDITS["add-mw"]), "text/plain"), "empty-body": ("", None), "ws-body": ("  \n", None),
    "null": ("null", None), "false": ("false", None), "zero": ("0", None), "empty-list": ("[]", None), "empty-obj": ("{}", None),
    "list": ("[1]", None), "str": ("\"x\"", None), "true": ("true", None), "content-int": (json.dumps({"content": 5}), None),
    "content-null": (json.dumps({"content": None}), None), "content-blank": (json.dumps({"content": " \n\t"}), None),
    "content-list": (json.dumps({"content": ["a"]}), None), "agent-body": (content_body(EDITS["add-mw"], agent_id="a1"), None),
    "agent-empty": (content_body(EDITS["add-mw"], agent_id=""), None), "server-body": (content_body(EDITS["add-mw"], server="s"), None),
    "nan": ('{"content": "x", "n": NaN}', None), "dup-keys": ('{"content": "x: 1", "content": "' + EDITS["add-mw"].replace("\n", "\\n") + '"}', None),
    "surrogate": ('{"content": "\\ud800"}', None), "bom": ("\ufeff" + content_body(EDITS["add-mw"]), None),
    "utf16": (None, None), "huge": (content_body("x: " + "a" * 70000), None),
    "near-limit": (content_body("http:\n  routers:\n    web: {rule: Host(`w`), service: web}\n  middlewares:\n    big: {headers: {customRequestHeaders: {"
                                + ", ".join(f"h{i}: v{i}" for i in range(4000)) + "}}}\n"), None),
    "unicode-escape": ('{"content": "http:\\n  routers:\\n    web: {rule: \\"Host(`\\u00e9`)\\", service: web}\\n"}', None),
    "trailing-garbage": (content_body(EDITS["add-mw"]) + " x", None),
}
for k, (body, ctype) in BODIES.items():
    if k == "utf16":
        continue
    post(f"body-{k}", sh_tree, ("multi",), rp("web"), body, ctype=ctype)
post("query-agent", sh_tree, ("multi",), rp("web") + "?agent_id=a1", content_body(EDITS["add-mw"]))
post("query-agent-empty", sh_tree, ("multi",), rp("web") + "?agent_id=", content_body(EDITS["add-mw"]))
post("query-other", sh_tree, ("multi",), rp("web") + "?x=1", content_body(EDITS["add-mw"]))
post("callers", sh_tree, ("multi",), rp("web"), content_body(EDITS["add-mw"]),
     callers=("session", "key", "anon", "badkey", "session-nocsrf", "german", "oidc", "proxied"))
post("callers-off", sh_tree, ("single",), rp("web"), content_body(EDITS["add-mw"]), settings=("authoff",), callers=("anon",))
post("odd-paths-1", sh_tree, ("multi",), "/api/routes/web//raw", content_body(EDITS["add-mw"]))
post("odd-paths-2", sh_tree, ("multi",), "/de/api/routes/web/raw", content_body(EDITS["add-mw"]))

cases = []


def run_case(req, setting, layout, path, caller, method, body):
    tree = list(req["tree"](layout))
    TREE[:] = tree
    try:
        ctype = req["ctype"] or (harness.J if body is not None else None)
        c = run(setting, caller, (req["name"], method, path, body, ctype))
        after = snapshot()
    finally:
        _restore_modes()
    c["tree"] = [dict(e) for e in TREE]
    c["after_tree"] = after
    c["cfg"] = True
    c["resp_body"] = re.sub(r"\.tmp\.\d+\.\d+", ".tmp.<pid>.<thread>", c["resp_body"].replace(C, "<CFG>"))
    c["logs"] = [[lvl, msg.replace(C, "<CFG>")] for lvl, msg in c["logs"]]
    return c


for req in REQ:
    for sname in req["settings"]:
        lays = req["layouts"] if "@" not in sname else ("",)
        for layout in lays:
            setting = sname if "@" in sname or sname == "authoff" else f"{sname}@{layout}"
            if sname == "authoff":
                setting = "authoff@single"
            for path in req["paths"]:
                for caller in req["callers"]:
                    cases.append(run_case(req, setting, layout or "single", path, caller, req["method"], req["body"]))

for name, tree, layouts, rids in POSTS:
    for layout in layouts:
        for rid in rids:
            fake = {"name": f"{name}-get", "tree": tree, "ctype": None}
            g = run_case(fake, f"plain@{layout}", layout, rp(rid), "session", "GET", None)
            if g["status"] != 200:
                continue
            raw = json.loads(g["resp_body"])["raw"]
            for variant, body in (("unchanged", content_body(raw)), ("unchanged-fp", content_body(raw, fingerprints=json.loads(g["resp_body"])["fingerprints"]))):
                req = {"name": f"p-{name}-{variant}", "tree": tree, "ctype": None}
                cases.append(run_case(req, f"plain@{layout}", layout, rp(rid), "session", "POST", body))

keys = [(c["setting"], c["caller"], c["request"], c["path"]) for c in cases]
problems = [f"{key}: duplicate case key" for key in sorted({k for k in keys if keys.count(k) > 1})] if len(set(keys)) != len(keys) else []
problems += harness.mark(cases, HERE, "views-raw", "--draft" in sys.argv)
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
target = HERE / "views-raw.json.gz"
shutil.rmtree(TMP, ignore_errors=True)
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}")
    sys.exit(0)
buf = io.BytesIO()
with gzip.GzipFile(fileobj=buf, mode="wb", mtime=0, filename="") as gz:
    gz.write(blob)
target.write_bytes(buf.getvalue())
print(len(cases), "cases,", sum(1 for c in cases if c.get("differs")), "different on purpose,", sum(1 for c in cases if c["status"] == 500), "v1 500s,",
      sum(1 for c in cases if c["method"] == "POST"), "posts")
