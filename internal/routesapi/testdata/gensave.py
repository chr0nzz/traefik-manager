import base64
import gzip
import json
import os
import re
import shutil
import sys
from pathlib import Path
from urllib.parse import parse_qsl, quote, quote_plus

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
os.environ["TM_VIEWS_PREFIX"] = "tm-routessave-"
os.environ["TM_VIEWS_SECRET_KEY"] = "routessave-corpus-secret-key-0123456789abc"
sys.path.insert(0, str(HERE.parents[1] / "viewtest"))
sys.path.insert(0, str(HERE.parents[1] / "routes" / "testdata"))

import harness  # noqa: E402
from harness import BASE, CALLERS, CFG, CSRF, KEY, NOW, OTP_KEY, OUTBOUND, ROOT, SETTINGS, TMP, V1, run  # noqa: E402

import requests  # noqa: E402
from requests.structures import CaseInsensitiveDict  # noqa: E402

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

SENT_HEADERS = ("Content-Type", "Authorization", "X-Title", "X-Priority", "X-Tags", "X-Api-Key")
RAISE = {"refused": lambda: requests.exceptions.ConnectionError("refused")}


def _fake_send(self, request, **kw):
    verify = kw.get("verify", True)
    body = request.body.decode() if isinstance(request.body, bytes) else request.body
    OUTBOUND["sent"].append({"method": request.method, "url": request.url, "body": body,
                             "headers": {k: request.headers[k] for k in SENT_HEADERS if k in request.headers},
                             "verify": verify is not False, "timeout": kw.get("timeout")})
    script = OUTBOUND["script"]
    spec = script.get(request.method + " " + request.url, script.get(request.url))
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
          "CONFIG_DIR", "CONFIG_PATH", "BACKUP_KEEP_COUNT"):
    os.environ.pop(k, None)

CALLERS["fetch"] = ("auth", {"X-CSRF-Token": CSRF, "X-Requested-With": "fetch"})
CALLERS["fetch-key"] = ("none", {"X-Api-Key": KEY, "X-Requested-With": "fetch"})
CALLERS["fetch-nocsrf"] = ("auth", {"X-Requested-With": "fetch"})
CALLERS["fetch-german"] = ("auth", {"X-CSRF-Token": CSRF, "X-Requested-With": "fetch", "Accept-Language": "de"})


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
            data = open(p, "rb").read().decode("utf-8", "replace")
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
    "alias": {"CONFIG_PATHS": "<CFG>/real/dynamic.yml,<CFG>/alias/dynamic.yml,<CFG>/b.yml"},
}
TS = BASE + "traefik_api_url: http://traefik:8080\n"


def setting(extra, layout, full=None):
    text = full if full is not None else TS + extra
    for name, v in SETTINGS.items():
        if v["yaml"] == text and v["layout"] == layout:
            return name
    name = f"s{len(SETTINGS)}@{layout}"
    env = {k: v.replace("<CFG>", C) for k, v in LAYOUT_ENV[layout].items()}
    SETTINGS[name] = {"yaml": text, "env": env, "layout": layout}
    return name


def files_for(layout, text, other=None, extra=()):
    if layout == "dir":
        out = [{"path": "tree/dynamic.yml", "file": text}]
        if other is not None:
            out.append({"path": "tree/b.yml", "file": other})
    else:
        out = [{"path": "dynamic.yml", "file": text}]
        if layout == "multi":
            out.append({"path": "b.yml", "file": other if other is not None else "http:\n  routers: {}\n"})
    return out + list(extra)


AGENT = "http://agent.test:9000"
AGENTS_YML = ("agents:\n- {id: a1, name: edge, url: 'http://agent.test:9000/', api_key: agent-key-1}\n"
              "- {id: a2, name: gitbox, url: 'http://agent2.test:9000', api_key: k2, git_host_backup: true}\n"
              "- {id: a3, name: other, url: 'http://agent3.test', api_key: ''}\n")


def agent_files(files):
    return json.dumps({"files": [{"name": n, "content": c} for n, c in files]})


cases = []
seen_keys = set()


def tpath(rid):
    return "/api/routes/" + quote(rid, safe=":%") + "/toggle"


def dpath(rid):
    return "/delete/" + quote(rid, safe=":%")


MP_B = "----WebKitFormBoundary7MA4YWxkTrZu0gW"
MP_CT = "multipart/form-data; boundary=" + MP_B


def part(name, value, b=MP_B, extra=""):
    return f'--{b}\r\nContent-Disposition: form-data; name="{name}"{extra}\r\n\r\n{value}\r\n'


def multipart(fields, b=MP_B):
    return "".join(part(n, v, b) for n, v in fields) + f"--{b}--\r\n"


def multipart_twin(name, tree, setting_name, caller, method, path, body, ctype, script):
    if caller != "fetch" or method != "POST" or ctype != "application/x-www-form-urlencoded" or path != "/save" or not TWINS[0]:
        return
    try:
        fields = parse_qsl(body or "", keep_blank_values=True, errors="strict")
    except (UnicodeDecodeError, ValueError):
        return
    if any("\r" in v or "\n" in v or '"' in k for k, v in fields):
        return
    run_case("mp-" + name, tree, setting_name, "fetch-nocsrf", method, path, multipart([("csrf_token", CSRF)] + fields), MP_CT, script)


def run_case(name, tree, setting_name, caller, method, path, body, ctype=None, script=None):
    result = run_one(name, tree, setting_name, caller, method, path, body, ctype, script)
    multipart_twin(name, tree, setting_name, caller, method, path, body, ctype, script)
    return result


CFG_TOKENS = ("%3CCFG%3E", "<CFG>")


def run_one(name, tree, setting_name, caller, method, path, body, ctype=None, script=None):
    TREE[:] = list(tree)
    OUTBOUND["script"] = script or {}
    OUTBOUND["sent"] = []
    stored = body
    body_cfg = isinstance(body, str) and any(t in body for t in CFG_TOKENS)
    if body_cfg:
        body = body.replace(CFG_TOKENS[0], quote_plus(C)).replace(CFG_TOKENS[1], C)
    try:
        c = run(setting_name, caller, (name, method, path, body, ctype))
        harness.tag_session(c)
        if body_cfg:
            c["body"], c["body_cfg"] = stored, True
        after = snapshot()
        manager = (CFG / "manager.yml").read_text() if (CFG / "manager.yml").exists() else None
    finally:
        _restore_modes()
    if isinstance(c["body"], bytes):
        c["body_b64"] = base64.b64encode(c["body"]).decode()
        c["body"] = None
    c["tree"] = [dict(e) for e in TREE]
    c["after_tree"] = after
    c["cfg"] = True
    c["resp_body"] = re.sub(r"\.tmp\.\d+\.\d+", ".tmp.<pid>.<thread>", c["resp_body"].replace(C, "<CFG>"))
    c["logs"] = [[lvl, re.sub(r"\.tmp\.\d+\.\d+", ".tmp.<pid>.<thread>", msg.replace(C, "<CFG>"))] for lvl, msg in c["logs"]]
    if script is None:
        c.pop("sent", None)
    if "router-names" in path:
        c["unordered"] = True
        if c["status"] == 200:
            c["resp_body"] = json.dumps(sorted(json.loads(c["resp_body"])), separators=(",", ":")) + "\n"
    key = (c["setting"], c["caller"], c["request"], c["path"])
    if key in seen_keys:
        sys.exit(f"duplicate case key {key}")
    seen_keys.add(key)
    cases.append(c)
    return c, after, manager


def tree_from(after, layout):
    out = []
    for k, v in sorted(after.items()):
        if k.endswith("/") or k.startswith("backups"):
            continue
        out.append({"path": k, "file": v.split(":", 1)[1].replace("<CFG>", C)})
    return out


def router_names(text):
    try:
        data = cfg_mod.yaml_safe.load(text) or {}
    except Exception:
        return []
    out = []
    if not isinstance(data, dict):
        return out
    for proto in ("http", "tcp", "udp"):
        block = data.get(proto)
        if isinstance(block, dict) and isinstance(block.get("routers"), dict):
            out += [str(k) for k in block["routers"]]
    return out


FIXTURES = sorted(p.name for p in (ROOT / "contract" / "upgrade" / "fixtures").iterdir())
OTHER_B = ("http:\n  routers:\n    lan: {rule: Host(`lan`), service: web}\n  services:\n    shared-b: {loadBalancer: {servers: [{url: 'http://b'}]}}\n")

T = "http:\n  routers:\n"
SHAPES = {
    "svc-other": (T + "    web: {rule: Host(`w`), service: websvc}\n",
                  "http:\n  services:\n    websvc:\n      loadBalancer:\n        servers:\n          - url: http://w\n"),
    "svc-other-shared": (T + "    web: {rule: Host(`w`), service: websvc}\n",
                         "http:\n  routers:\n    lan: {rule: Host(`l`), service: websvc}\n  services:\n    websvc: {loadBalancer: {servers: [{url: 'http://w'}]}}\n"),
    "svc-other-tmpl": (T + "    web: {rule: \"Host(`{{ .D }}`)\", service: websvc}\n",
                       "http:\n  routers:\n    x: {rule: \"Host(`{{ .X }}`)\", service: xs}\n  services:\n"
                       "    websvc: {loadBalancer: {servers: [{url: 'http://{{ .H }}'}]}}\n    xs: {loadBalancer: {servers: [{url: 'http://{{ .Y }}'}]}}\n"),
    "svc-shared-file": (T + "    app:\n      rule: Host(`app.example.com`)\n      service: app\n  services:\n    app:\n      loadBalancer:\n"
                        "        servers: [{url: 'http://10.0.0.1:80'}]\n",
                        "http:\n  routers:\n    app-lan:\n      rule: Host(`app.lan`)\n      service: app\n"),
    "same-name": (T + "    app: {rule: Host(`a`), service: app}\n  services:\n    app: {loadBalancer: {servers: [{url: 'http://a'}]}}\n",
                  "http:\n  routers:\n    app: {rule: Host(`b`), service: app}\n"),
    "mw-errors": (T + "    web: {rule: Host(`w`), service: web}\n  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n",
                  "http:\n  middlewares:\n    e: {errors: {service: ' web@file ', query: /e}}\n"),
    "mw-tap": (T + "    web: {rule: Host(`w`), service: web}\n  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n"
                   "  middlewares:\n    t: {tap: {request: {service: web@docker}, response: {service: web}}}\n", None),
    "composite-user": (T + "    web: {rule: Host(`w`), service: web}\n  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n"
                           "    wrr: {weighted: {services: [{name: web@file, weight: 1}]}}\n", None),
    "self-composite": (T + "    web: {rule: Host(`w`), service: web}\n  services:\n    web: {weighted: {services: [{name: web}, {name: web@file}]}}\n", None),
    "mirroring-user": (T + "    web: {rule: Host(`w`), service: web}\n  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n",
                       "http:\n  services:\n    m: {mirroring: {service: web, mirrors: [{name: x}]}}\n    f: {failover: {service: a, fallback: web}}\n"),
    "styles": (T + "    web:\n      rule: \"Host(`w`)\"\n      service: 'web'\n      priority: 0x1F\n      entryPoints: [web, 'websecure']\n"
                   "      tls: {certResolver: le, domains: [{main: a.example.com, sans: [b.example.com]}]}\n      x: 1_000\n      y: 1.50\n"
                   "      z: True\n      n: ~\n      u: \"caf\u00e9\"\n  services:\n    web:\n      loadBalancer: {servers: [{url: 'http://w', weight: 2}],"
                   " passHostHeader: false}\n", None),
    "block-scalars": (T + "    web:\n      rule: >-\n        Host(`w`) &&\n        PathPrefix(`/x`)\n      service: web\n"
                          "  services:\n    web:\n      loadBalancer:\n        servers:\n          - url: |-\n              http://w\n", None),
    "templates": (T + "    tpl:\n      rule: Host(`{{ env \"DOMAIN\" }}`)\n      service: tpl\n      middlewares: [\"{{ .Mw }}\"]\n"
                      "  services:\n    tpl: {loadBalancer: {servers: [{url: 'http://{{ .Host }}:80'}]}}\n", None),
    "comments-section": (T + "    web: {rule: Host(`w`), service: web}  # eol\n  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n", None),
    "comments-elsewhere": ("# top\ntcp:\n  routers:\n    db: {rule: HostSNI(`*`), service: db}  # c\n\n" + T +
                           "    web: {rule: Host(`w`), service: web}\n  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n", None),
    "odd-values": (T + "    nul:\n    str: text\n    nosvc: {rule: Host(`n`)}\n    at: {rule: Host(`a`), service: web@file}\n"
                       "    intsvc: {rule: Host(`i`), service: 5}\n    emptysvc: {rule: Host(`e`), service: ''}\n"
                       "    lsvc: {rule: Host(`l`), service: [x]}\n    spaced: {rule: Host(`s`), service: ' web '}\n"
                       "  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n    nosvc: {loadBalancer: {servers: []}}\n"
                       "    '': {loadBalancer: {servers: []}}\n    nulsvc:\n", None),
    "svc-forms": (T + "    a: {rule: Host(`a`), service: na}\n    b: {rule: Host(`b`), service: es}\n    c: {rule: Host(`c`), service: ls}\n"
                      "    d: {rule: Host(`d`), service: em}\n  services:\n    na:\n    es: ''\n    ls: [1]\n    em: {}\n", None),
    "proto-odd": ("http:\n  routers:\n    web: {rule: Host(`w`), service: web}\ntcp: text\nudp:\n  routers: [x]\n", None),
    "services-list": (T + "    web: {rule: Host(`w`), service: web}\n  services: [web]\n", None),
    "tcp-udp": ("tcp:\n  routers:\n    db: {rule: HostSNI(`*`), service: db}\n  services:\n    db: {loadBalancer: {servers: [{address: 'a:1'}]}}\n"
                "udp:\n  routers:\n    dns: {entryPoints: [dns], service: dns}\n  services:\n    dns: {loadBalancer: {servers: [{address: 'a:53'}]}}\n", None),
    "flow-root": ("http: {routers: {web: {rule: Host(`w`), service: web}}, services: {web: {loadBalancer: {servers: [{url: 'http://w'}]}}}}\n", None),
    "dup": (T + "    web: {rule: Host(`w`)}\n    web: {rule: Host(`x`)}\n", None),
    "broken": (T + "    web: [\n", None),
    "empty": ("", None),
    "list-root": ("- a\n", None),
    "last-router": (T + "    web: {rule: Host(`w`), service: web}\n  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n"
                        "tls:\n  options:\n    o: {minVersion: VersionTLS12}\n", None),
}

OWNED = ("http:\n  routers:\n    app1:\n      rule: Host(`app1.example.com`)\n      service: app1-service\n"
         "    app2:\n      rule: Host(`app2.example.com`)\n      service: app2-service\n"
         "  services:\n    app1-service:\n      loadBalancer:\n        servers: [{url: 'https://10.0.0.1:443'}]\n"
         "        serversTransport: app1-service-transport\n    app2-service:\n      loadBalancer:\n"
         "        servers: [{url: 'https://10.0.0.2:443'}]\n        serversTransport: {tp2}\n"
         "    app1-backend-1: {loadBalancer: {servers: [{url: 'http://c1'}]}}\n    app1-backend-2: {loadBalancer: {servers: [{url: 'http://c2'}]}}\n"
         "  serversTransports:\n    app1-service-transport:\n      insecureSkipVerify: true\n    custom-tp: {serverName: x}\n"
         "tcp:\n  routers:\n    db: {rule: HostSNI(`*`), service: db-svc}\n    db2: {rule: HostSNI(`b`), service: db2-svc}\n"
         "  services:\n    db-svc: {loadBalancer: {servers: [{address: 'a:1'}], serversTransport: ttp}}\n"
         "    db2-svc: {loadBalancer: {servers: [{address: 'a:2'}], serversTransport: {ttp2}}}\n"
         "  serversTransports:\n    ttp: {dialTimeout: 5s}\n")
LEDGERS = {
    "none": "",
    "tp": "managed_middlewares:\n  tp::app1-service-transport: {kind: route-transport, route: app1}\n",
    "tp-custom": "managed_middlewares:\n  tp::custom-tp: {kind: route-transport, route: app2}\n  tp::app2-service-transport: {kind: x}\n",
    "children": ("managed_middlewares:\n  svc::app1-service: {kind: route-service, type: weighted, children: [app1-backend-1]}\n"
                 "  svc::app1-backend-1: {kind: route-service, type: loadBalancer, child: true, parent: app1-service}\n"
                 "  svc::other: {kind: x}\n  tp::app1-service-transport: {kind: route-transport}\n"),
    "tcp": "managed_middlewares:\n  tcptp::ttp: {kind: tcp-transport}\n  tcptp::gone: {kind: tcp-transport}\n",
    "agent-keys": "managed_middlewares:\n  agent_zz::tp::app1-service-transport: {kind: x}\n  agent_zz::svc::app1-service: {kind: x}\n",
}

BASE_T = ("http:\n  routers:\n    web: {rule: Host(`w`), service: web}\n  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n")

AG_DYN = ("http:\n  routers:\n    web: {rule: Host(`w`), service: web}\n    api: {rule: Host(`a`), service: shared}\n"
          "  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n    shared: {loadBalancer: {servers: [{url: 'http://s'}]}}\n"
          "tcp:\n  routers:\n    db: {rule: HostSNI(`*`), service: db}\n  services:\n    db: {loadBalancer: {servers: [{address: 'a:1'}]}}\n")
AG_B = "http:\n  routers:\n    lan: {rule: Host(`l`), service: shared}\n"
AG_3P = ("http:\n  routers:\n    web: {rule: Host(`w`), service: web}\n  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n"
         "tcp:\n  routers:\n    web: {rule: HostSNI(`*`), service: tweb}\n  services:\n    tweb: {loadBalancer: {servers: [{address: 'a:1'}]}}\n"
         "udp:\n  routers:\n    web: {entryPoints: [dns], service: uweb}\n  services:\n    uweb: {loadBalancer: {servers: [{address: 'a:53'}]}}\n")
GET_OK = {"status": 200, "headers": {"Content-Type": "application/json"}, "body": agent_files([("dynamic.yml", AG_DYN), ("b.yml", AG_B)])}
POST_OK = {"status": 200, "headers": {"Content-Type": "application/json"}, "body": '{"ok": true}'}
AGENT2 = "http://agent2.test:9000"
AGENT_SCRIPTS = {
    "ok": {f"GET {AGENT}/api/configs": GET_OK, f"POST {AGENT}/api/configs": POST_OK,
           f"GET {AGENT2}/api/configs": GET_OK, f"POST {AGENT2}/api/configs": POST_OK},
    "get-302-json": {f"GET {AGENT}/api/configs": {**GET_OK, "status": 302, "reason": "Found"}, f"POST {AGENT}/api/configs": POST_OK},
    "post-500": {f"GET {AGENT}/api/configs": GET_OK, f"POST {AGENT}/api/configs": {"status": 500, "reason": "Internal Server Error", "body": "x"}},
    "post-403": {f"GET {AGENT}/api/configs": GET_OK, f"POST {AGENT}/api/configs": {"status": 403, "reason": "Forbidden", "body": "x"}},
    "post-302": {f"GET {AGENT}/api/configs": GET_OK, f"POST {AGENT}/api/configs": {"status": 302, "reason": "Found", "headers": {"Location": "https://x"}}},
    "get-500": {f"GET {AGENT}/api/configs": {"status": 500, "reason": "Internal Server Error", "body": "x"}},
    "get-302": {f"GET {AGENT}/api/configs": {"status": 301, "reason": "Moved", "headers": {"Location": "https://x"}}},
    "get-refused": {f"GET {AGENT}/api/configs": {"raise": "refused"}},
    "get-badjson": {f"GET {AGENT}/api/configs": {"status": 200, "body": "{x"}},
    "get-list": {f"GET {AGENT}/api/configs": {"status": 200, "body": "[1]"}},
    "get-nofiles": {f"GET {AGENT}/api/configs": {"status": 200, "body": "{}"}, f"POST {AGENT}/api/configs": POST_OK},
    "get-broken-yaml": {f"GET {AGENT}/api/configs": {"status": 200, "body": agent_files([("dynamic.yml", "http: [\n"), ("b.yml", AG_B)])},
                        f"POST {AGENT}/api/configs": POST_OK},
    "get-null-block": {f"GET {AGENT}/api/configs": {"status": 200, "body": agent_files([("dynamic.yml", "http:\n" + AG_DYN.split("\n", 1)[1]), ("x.yml", "tcp:\n")])},
                       f"POST {AGENT}/api/configs": POST_OK},
    "get-dup-names": {f"GET {AGENT}/api/configs": {"status": 200, "body": agent_files([("dynamic.yml", AG_B), ("dynamic.yml", AG_DYN)])},
                      f"POST {AGENT}/api/configs": POST_OK},
    "get-unicode": {f"GET {AGENT}/api/configs": {"status": 200, "body": agent_files([("dynamic.yml", AG_DYN.replace("Host(`w`)", "Host(`caf\u00e9`)"))])},
                    f"POST {AGENT}/api/configs": POST_OK},
    "get-three-protos": {f"GET {AGENT}/api/configs": {"status": 200, "body": agent_files([("dynamic.yml", AG_3P), ("b.yml", AG_B)])},
                         f"POST {AGENT}/api/configs": POST_OK},
}

from urllib.parse import urlencode  # noqa: E402

TWINS = [True]
U = "application/x-www-form-urlencoded"
BODIES = json.loads((HERE / "save-bodies.json").read_text())


def enc(fields):
    return urlencode(fields)


def save(name, tree, s, fields, caller="fetch", script=None, ctype=U, body=None):
    return run_case(name, tree, s, caller, "POST", "/save", enc(fields) if body is None else body, ctype, script)


BE = json.dumps({"servers": [{"host": "10.0.0.5", "port": "8080", "scheme": "http"}]})
WEB = [("serviceName", ""), ("subdomain", ""), ("protocol", "http"), ("isEdit", "false"), ("originalId", ""),
       ("originalName", ""), ("configFile", ""), ("entryPoints", "https"), ("entryPoints", ""),
       ("targetIp", "10.0.0.5"), ("targetIp", ""), ("targetIp", ""), ("targetPort", "8080"), ("targetPort", ""),
       ("targetPort", ""), ("certResolver", "le"), ("certResolver", ""), ("scheme", "http"), ("passHostHeader", "true"),
       ("middlewares", ""), ("httpRule", ""), ("domains", "example.com"), ("tlsWildcardMain", ""), ("tlsWildcardSans", ""),
       ("tlsOptionsProfile", ""), ("insecureSkipVerify", "false"), ("backendServerName", ""), ("peerCertSans", ""),
       ("routerReadTimeout", ""), ("routerWriteTimeout", ""), ("backendReadTimeout", ""), ("backendWriteTimeout", ""),
       ("stCipherSuites", ""), ("stMinVersion", ""), ("stMaxVersion", ""), ("stCurvePreferences", ""),
       ("headersPresetPresent", "true"), ("headersPresetEnabled", "false"), ("headersPresetCustom", "false"),
       ("streamingPresetPresent", "true"), ("streamingPresetEnabled", "false"), ("backendsJsonHttp", BE),
       ("cloneOf", ""), ("cloneOfFile", ""), ("udpEntryPoint", ""), ("tcpRule", ""), ("useTls", "false"),
       ("tlsPassthrough", "false"), ("middlewaresTcp", "")]
MOBILE = [("serviceName", ""), ("protocol", "http"), ("subdomain", "app"), ("domain", "example.com"),
          ("targetIp", "10.0.0.9"), ("targetPort", "80"), ("scheme", "http"), ("entryPoints", "websecure"),
          ("certResolver", "le"), ("isEdit", "false"), ("originalId", ""), ("configFile", ""), ("middlewares", "")]


def form(base, name, drop=(), add=(), **over):
    out = []
    used = set()
    for k, v in base:
        if k in drop:
            continue
        if k == "serviceName" and "serviceName" not in over:
            v = name
        if k in over and k not in used:
            v = over[k]
            used.add(k)
        out.append((k, v))
    for k, v in over.items():
        if k not in used and k not in dict(base):
            out.append((k, v))
    return out + list(add)


def web(name, **kw):
    return form(WEB, name, **kw)


def mobile(name, **kw):
    return form(MOBILE, name, **kw)


def edit_of(rid, name=None, base=WEB, **kw):
    plain = rid.split("::")[-1]
    cf = rid.split("::")[0] if "::" in rid else ""
    kw.setdefault("configFile", cf)
    kw.setdefault("isEdit", "true")
    kw.setdefault("originalId", rid)
    kw.setdefault("originalName", plain)
    return form(base, name or plain, **kw)


def chain(name, tree, layout, steps, extra="", script=None):
    s = setting(extra, layout)
    for i, fields in enumerate(steps):
        c, after, manager = save(f"{name}-{i}", tree, s, fields, script=script)
        if c["status"] != 200 or manager is None:
            return
        s = setting(None, layout, full=manager)
        tree = tree_from(after, layout)


for v in FIXTURES:
    text = (ROOT / "contract" / "upgrade" / "fixtures" / v / "config" / "dynamic.yml").read_text()
    names = router_names(text)
    http_names = []
    try:
        data = cfg_mod.yaml_safe.load(text) or {}
        http_names = [str(k) for k in ((data.get("http") or {}).get("routers") or {})]
    except Exception:
        pass
    for layout in ("single", "multi", "dir"):
        tree = files_for(layout, text, OTHER_B if layout != "single" else None)
        s = setting("", layout)
        save(f"fx-{v}-{layout}-new", tree, s, web("newapp"))
        save(f"fx-{v}-{layout}-new-mobile", tree, s, mobile("newmob"))
        for n in http_names[:3]:
            rid = f"dynamic.yml::{n}" if layout != "single" else n
            save(f"fx-{v}-{layout}-edit-{n}", tree, s, edit_of(rid))
            save(f"fx-{v}-{layout}-editmob-{n}", tree, s, edit_of(rid, base=MOBILE))
        if http_names:
            n = http_names[0]
            rid = f"dynamic.yml::{n}" if layout != "single" else n
            save(f"fx-{v}-{layout}-rename-{n}", tree, s, edit_of(rid, name=n + "-renamed"))
            save(f"fx-{v}-{layout}-taken-{n}", tree, s, web(n))
            save(f"fx-{v}-{layout}-tls-{n}", tree, s, edit_of(rid, tlsWildcardMain="*.example.com", tlsWildcardSans="example.com\nwww.example.com"))
            save(f"fx-{v}-{layout}-hdr-{n}", tree, s, edit_of(rid, headersPresetEnabled="true"))
            save(f"fx-{v}-{layout}-tp-{n}", tree, s, edit_of(rid, insecureSkipVerify="true", backendServerName="api.local", scheme="https"))
        for n in names[:2]:
            if n not in http_names:
                save(f"fx-{v}-{layout}-cross-{n}", tree, s, edit_of(n))

for sname, text in shapes.CONFIGS.items():
    if sname == "template-literal":
        continue
    names = router_names(text)[:3]
    tree = files_for("single", text)
    s = setting("", "single")
    save(f"shape-{sname}-new", tree, s, web("newapp"))
    for n in names:
        save(f"shape-{sname}-edit-{n}", tree, s, edit_of(n))
        save(f"shape-{sname}-renm-{n}", tree, s, edit_of(n, name=n + "2"))

for sname, (text, other) in SHAPES.items():
    names = router_names(text) or ["web"]
    for layout in (("single", "multi") if other is not None else ("single",)):
        tree = files_for(layout, text, other)
        s = setting("", layout)
        save(f"sh-{sname}-{layout}-new", tree, s, web("fresh"))
        for n in names[:5]:
            rid = f"dynamic.yml::{n}" if layout != "single" else n
            save(f"sh-{sname}-{layout}-edit-{n}", tree, s, edit_of(rid))
            save(f"sh-{sname}-{layout}-ref-{n}", tree, s, edit_of(rid, add=[("serviceRef", "web")]))
            save(f"sh-{sname}-{layout}-rn-{n}", tree, s, edit_of(rid, name=n + "-b", headersPresetEnabled="true"))

BASE_TREE = files_for("single", BASE_T)
TS0 = setting("", "single")
TM0 = setting("", "multi")
TD0 = setting("", "dir")
for i, b in enumerate(BODIES):
    fields = [tuple(p) for p in b["form"]]
    for tname, tree, s in (("base", BASE_TREE, TS0), ("own", files_for("single", OWNED.replace("{tp2}", "custom-tp").replace("{ttp2}", "ttp")),
                                                      setting(LEDGERS["tp"], "single")),
                           ("multi", files_for("multi", BASE_T, OTHER_B), TM0)):
        save(f"py-{i}-{tname}", tree, s, fields)

NAMES = {"empty": "", "space": "   ", "dot": ".", "dotdot": "..", "at": "a@b", "slash": "a/b", "comma": "a,b", "colon": "a:b",
         "brace": "a{b", "ctl": "a\x01b", "del": "a\x7fb", "long": "x" * 101, "long-ok": "y" * 100, "unicode": "caf\u00e9",
         "emoji": "app\U0001f600", "spaced": "  web2  ", "tab": "\tweb3", "nbsp": "\u00a0web4\u00a0", "dash": "-a-", "under": "_a_",
         "quote": "a'b", "dq": 'a"b', "hash": "a#b", "star": "*", "yamlish": "true", "num": "123", "null": "null"}
for nname, n in NAMES.items():
    save(f"name-{nname}", BASE_TREE, TS0, web(n))
    save(f"name-mob-{nname}", BASE_TREE, TS0, mobile(n))
PROTOS = {"upper": "HTTP", "spaced": " http ", "tcp": "tcp", "udp": "udp", "bad": "ftp", "empty": "", "unicode": "htt\u0440",
          "TCP": "TCP", "kelvin": "tcp\u212a"}
for pname, pv in PROTOS.items():
    save(f"proto-{pname}", BASE_TREE, TS0, web("p1", protocol=pv))
    save(f"proto-noip-{pname}", BASE_TREE, TS0, web("p2", protocol=pv, targetIp="", backendsJsonHttp=""))
BEJ = {"none": "", "empty-obj": "{}", "list": "[1]", "str": '"x"', "bad": "{x", "nan": '{"servers": [{"host": "h", "port": NaN}]}',
       "dup": '{"servers": [], "servers": [{"host": "d"}]}', "trailing": '{"servers": [{"host": "h"}]} x', "ws": ' {"servers": [{"host": "h"}]} \n',
       "rows-odd": json.dumps({"servers": [1, None, {"host": ""}, {"host": " h1 "}, {"host": "https://h2"}, {"host": "H2C://h3", "port": 9},
                                           {"host": "h4", "port": 0}, {"host": "h5", "port": 8080, "scheme": ""}, {"host": "h6", "scheme": "https"},
                                           {"host": True}, {"host": 5, "port": 5}, {"host": "h7", "port": " 81 "}]}),
       "rows-list-host": json.dumps({"servers": [{"host": ["x"]}]}), "rows-float": json.dumps({"servers": [{"host": "h", "port": 1.5}]}),
       "servers-obj": json.dumps({"servers": {"host": "h"}}), "servers-zero": json.dumps({"servers": 0}),
       "sticky": json.dumps({"servers": [{"host": "h"}], "sticky": {"enabled": True, "cookieName": " c ", "secure": 1, "httpOnly": "x"}}),
       "sticky-off": json.dumps({"servers": [{"host": "h"}], "sticky": {"enabled": False, "cookieName": "c"}}),
       "sticky-noname": json.dumps({"servers": [{"host": "h"}], "sticky": {"enabled": "yes"}}),
       "hc": json.dumps({"servers": [{"host": "h"}], "healthCheck": {"enabled": True, "path": " /hz ", "interval": "10", "unhealthyInterval": "1m30s",
                                                                  "timeout": "bad", "scheme": "https", "mode": "grpc", "hostname": " h ",
                                                                  "method": "HEAD", "port": "8081", "status": " 204 ", "followRedirects": False,
                                                                  "headers": {" X-A ": "1", "": "skip", "X-B": 2, "X-C": True, "X-D": None}}}),
       "hc-min": json.dumps({"servers": [{"host": "h"}], "healthCheck": {"enabled": 1}}),
       "hc-ports": json.dumps({"servers": [{"host": "h"}], "healthCheck": {"enabled": True, "port": "a1", "status": -1, "interval": "1.5s", "timeout": 0}}),
       "hc-big": json.dumps({"servers": [{"host": "h"}], "healthCheck": {"enabled": True, "port": "99999999999999999999999"}}),
       "hc-fr-true": json.dumps({"servers": [{"host": "h"}], "healthCheck": {"enabled": True, "followRedirects": True, "path": "/"}}),
       "prio": json.dumps({"servers": [{"host": "h"}], "priority": "10"}), "prio-int": json.dumps({"servers": [{"host": "h"}], "priority": 7}),
       "prio-zero": json.dumps({"servers": [{"host": "h"}], "priority": 0}), "prio-neg": json.dumps({"servers": [{"host": "h"}], "priority": "-3"}),
       "prio-bad": json.dumps({"servers": [{"host": "h"}], "priority": "x"}), "prio-float": json.dumps({"servers": [{"host": "h"}], "priority": 2.5}),
       "prio-bool": json.dumps({"servers": [{"host": "h"}], "priority": True}), "prio-under": json.dumps({"servers": [{"host": "h"}], "priority": "1_0"}),
       "prio-space": json.dumps({"servers": [{"host": "h"}], "priority": " +4 "}), "prio-null": json.dumps({"servers": [{"host": "h"}], "priority": None}),
       "children": json.dumps({"servers": [{"host": "h"}], "children": [{"host": "c1"}, {"host": "c2"}], "compositeType": "weighted"}),
       "surrogate": '{"servers": [{"host": "\\ud800"}]}', "deep": "[" * 300 + "]" * 300, "big": json.dumps({"servers": [{"host": "h" * 5000}]}),
       "unicode-host": json.dumps({"servers": [{"host": "caf\u00e9.local"}]}), "longs": json.dumps({"servers": [{"host": "httpſ://x"}]})}
for bname, raw in BEJ.items():
    save(f"be-{bname}", BASE_TREE, TS0, web("be1", backendsJsonHttp=raw))
    save(f"be-noip-{bname}", BASE_TREE, TS0, web("be2", backendsJsonHttp=raw, targetIp=""))
    save(f"be-edit-{bname}", BASE_TREE, TS0, edit_of("web", backendsJsonHttp=raw))
FIELDS = {
    "sni-bad": {"backendServerName": "bad name"}, "sni-ok": {"backendServerName": "api.internal"}, "sni-star": {"backendServerName": "*"},
    "sni-long": {"backendServerName": "a" * 254}, "sni-unicode": {"backendServerName": "caf\u00e9"}, "sni-nl": {"backendServerName": "a\nb"},
    "insecure": {"insecureSkipVerify": "true"}, "rt-ok": {"routerReadTimeout": "10s", "routerWriteTimeout": "30"},
    "rt-bad": {"routerReadTimeout": "10x"}, "rt-order": {"routerReadTimeout": "1m", "routerWriteTimeout": "30s"},
    "rt-order-ok": {"routerReadTimeout": "30s", "routerWriteTimeout": "0"}, "rt-mu": {"routerReadTimeout": "500\u00b5s"},
    "rt-frac": {"routerReadTimeout": "1.5h", "routerWriteTimeout": "2h"}, "rt-one": {"routerWriteTimeout": "5"},
    "bt-ok": {"backendReadTimeout": "15s", "backendWriteTimeout": "1m"}, "bt-bad": {"backendWriteTimeout": "-1s"},
    "bt-big": {"backendReadTimeout": "99999999999999999999"}, "rt-unicode-digit": {"routerReadTimeout": "\u0663s"},
    "sans-ok": {"peerCertSans": "a.example.com\nspiffe://x/y\n\n"}, "sans-bad": {"peerCertSans": "bad name"},
    "sans-crlf": {"peerCertSans": "a.example.com\r\nb.example.com\u2028c.example.com"},
    "tls-ok": {"stCipherSuites": "TLS_AES_128_GCM_SHA256, TLS_AES_256_GCM_SHA384", "stMinVersion": "VersionTLS12", "stMaxVersion": "VersionTLS13",
               "stCurvePreferences": "X25519 CurveP256 X25519"},
    "tls-bad": {"stCipherSuites": "nope"}, "tls-order": {"stMinVersion": "VersionTLS13", "stMaxVersion": "VersionTLS12"},
    "tls-badver": {"stMinVersion": "TLS1.2"}, "tls-long": {"stCurvePreferences": "z" * 120},
    "tls-tabs": {"stCipherSuites": "TLS_AES_128_GCM_SHA256\t\x0bTLS_FALLBACK_SCSV"},
    "stream": {"streamingPresetEnabled": "true"}, "stream-nopass": {"streamingPresetEnabled": "true", "passHostHeader": "false"},
    "hdr": {"headersPresetEnabled": "true", "hp_hsts": "true", "hp_nosniff": "true", "hp_frameDeny": "false", "hp_referrer": " same-origin ",
            "hp_perm_camera": "all", "hp_perm_usb": "self", "hp_perm_geolocation": "bogus"},
    "hdr-custom": {"headersPresetEnabled": "true", "headersPresetCustom": "true"},
    "hdr-off": {"headersPresetEnabled": "false"}, "hdr-absent": {"headersPresetPresent": "false", "headersPresetEnabled": "true"},
    "mws": {"middlewares": "a, b,,c@file , fresh-headers"}, "rule": {"httpRule": "Host(`x.example.com`) && PathPrefix(`/a`)"},
    "sub": {"subdomain": "app"}, "subdot": {"subdomain": "app.other.com"}, "domains2": {"subdomain": "app", "add": [("domains", "example.org")]},
    "nodomains": {"drop": ("domains",)}, "eps": {"entryPoints": " web , websecure ,"}, "eps-empty": {"entryPoints": " , "},
    "cert-none": {"certResolver": "__none__"}, "cert-disabled": {"certResolver": "__disabled__"}, "cert-empty": {"certResolver": ""},
    "cert-none2": {"certResolver": "none"}, "tls-main": {"tlsWildcardMain": "*.example.com", "tlsWildcardSans": "  \nexample.com\n"},
    "tls-opts": {"tlsOptionsProfile": "modern"}, "scheme-https": {"scheme": "HTTPS"}, "scheme-odd": {"scheme": "h2c"},
    "ip-url": {"targetIp": "https://10.0.0.1:8443/x"}, "ip-noport": {"targetPort": ""}, "ip-v6": {"targetIp": "[::1]"},
    "nopass": {"passHostHeader": "false"}, "ref": {"add": [("serviceRef", "web")]}, "ref-empty": {"add": [("serviceRef", "  ")]},
    "ref-missing": {"add": [("serviceRef", "nope")]}, "ref-provider": {"add": [("serviceRef", "api@docker")]},
    "ref-detach": {"add": [("detachServiceRef", "true")]}, "clone": {"cloneOf": "web"}, "agent": {"agent_id": "a1"},
    "agent-space": {"agent_id": "  "}, "huge-field": {"middlewares": "m" * 200000}, "huge-rule": {"httpRule": "Host(`" + "a" * 100000 + "`)"},
    "cf-trav": {"configFile": "../manager.yml"}, "cf-abs": {"configFile": "/etc/passwd"}, "cf-nope": {"configFile": "nope.yml"},
    "cf-b": {"configFile": "b.yml"}, "cf-dyn": {"configFile": "dynamic.yml"}, "cf-space": {"configFile": " dynamic.yml "},
    "cf-dir": {"configFile": "sub/x.yml"}, "cf-new": {"configFile": "newfile"}, "cf-own": {"configFile": "manager.yml"},
    "orig-cross": {"isEdit": "true", "originalId": "b.yml::web", "originalName": "web"},
    "orig-missing": {"isEdit": "true", "originalId": "ghost", "originalName": "ghost"},
    "edit-noorig": {"isEdit": "true", "originalId": ""}, "edit-str": {"isEdit": "True"},
}
for fname, over in FIELDS.items():
    over = dict(over)
    add = over.pop("add", ())
    drop = over.pop("drop", ())
    for lname, tree, s in (("s", BASE_TREE, TS0), ("m", files_for("multi", BASE_T, OTHER_B), TM0), ("d", files_for("dir", BASE_T, OTHER_B), TD0)):
        if lname != "s" and not fname.startswith(("cf-", "orig-", "ref", "hdr", "tp", "clone", "agent")):
            continue
        save(f"f-{fname}-{lname}-new", tree, s, web("fresh", add=add, drop=drop, **over))
        save(f"f-{fname}-{lname}-edit", tree, s, edit_of("web" if lname == "s" else "dynamic.yml::web", add=add, drop=drop, **over))

OWN_TEXT = OWNED.replace("{tp2}", "app2-service-transport").replace("{ttp2}", "ttp")
for lname, ledger in LEDGERS.items():
    s = setting(ledger, "single")
    tree = files_for("single", OWN_TEXT)
    for rid in ("app1", "app2"):
        save(f"own-{lname}-{rid}-plain", tree, s, edit_of(rid))
        save(f"own-{lname}-{rid}-insecure", tree, s, edit_of(rid, insecureSkipVerify="true"))
        save(f"own-{lname}-{rid}-sni", tree, s, edit_of(rid, backendServerName="x.local", stMinVersion="VersionTLS13"))
        save(f"own-{lname}-{rid}-rename", tree, s, edit_of(rid, name=rid + "-new", insecureSkipVerify="true"))
        save(f"own-{lname}-{rid}-stream", tree, s, edit_of(rid, streamingPresetEnabled="true"))
        save(f"own-{lname}-{rid}-ref", tree, s, edit_of(rid, add=[("serviceRef", "app1-backend-1")]))
        save(f"own-{lname}-{rid}-maxver", tree, s, edit_of(rid, stMaxVersion="VersionTLS10"))

STEPS = {
    "tp-cycle": [web("cyc", insecureSkipVerify="true"), edit_of("cyc", backendServerName="a.local"),
                 edit_of("cyc", insecureSkipVerify="false", backendServerName=""), edit_of("cyc", streamingPresetEnabled="true"),
                 edit_of("cyc", streamingPresetEnabled="false", backendReadTimeout="5s"), edit_of("cyc", name="cyc2", backendReadTimeout="")],
    "hdr-cycle": [web("hd", headersPresetEnabled="true"), edit_of("hd", headersPresetEnabled="true", hp_hsts="true"),
                  edit_of("hd", name="hd2", headersPresetEnabled="true"), edit_of("hd2", headersPresetEnabled="false")],
    "be-cycle": [web("bc", backendsJsonHttp=BEJ["sticky"]), edit_of("bc", backendsJsonHttp=BEJ["hc"]),
                 edit_of("bc", backendsJsonHttp=BEJ["hc-min"]), edit_of("bc", backendsJsonHttp=BEJ["prio"]), edit_of("bc", backendsJsonHttp="")],
    "ref-cycle": [web("rc"), edit_of("rc", add=[("serviceRef", "web")]), edit_of("rc"), edit_of("rc", add=[("detachServiceRef", "true")])],
    "tls-cycle": [web("tl", tlsWildcardMain="*.a.com", tlsWildcardSans="a.com"), edit_of("tl", tlsWildcardMain="*.b.com"),
                  edit_of("tl", certResolver="__disabled__"), edit_of("tl", certResolver="__none__", tlsOptionsProfile="p")],
    "38-cycle": [web("t8", routerReadTimeout="5s", routerWriteTimeout="10s", peerCertSans="a.b"), edit_of("t8", routerReadTimeout=""),
                 edit_of("t8", drop=("routerReadTimeout", "routerWriteTimeout", "peerCertSans"))],
    "mob-cycle": [mobile("mb"), edit_of("mb", base=MOBILE, targetIp="10.0.0.10"), edit_of("mb", base=MOBILE, name="mb2")],
}
for cname, steps in STEPS.items():
    for layout in ("single", "multi"):
        fix = steps
        if layout == "multi":
            fix = []
            for st in steps:
                st = [(k, ("dynamic.yml::" + v) if k == "originalId" and v else v) for k, v in st]
                st = [(k, "dynamic.yml" if k == "configFile" else v) for k, v in st]
                fix.append(st)
        chain(f"chain-{cname}-{layout}", files_for(layout, BASE_T, OTHER_B if layout == "multi" else None), layout, fix)

TPL = ("http:\n  routers:\n    tpl:\n      rule: Host(`{{ env \"DOMAIN\" }}`)\n      service: tpl\n  services:\n"
       "    tpl: {loadBalancer: {servers: [{url: 'http://{{ .Host }}:80'}]}}\n")
for tname, text in (("tpl", TPL), ("comments", "# c\n" + BASE_T), ("comments-tail", BASE_T + "# end\n"),
                    ("flow", "http: {routers: {web: {rule: Host(`w`), service: web}}, services: {web: {loadBalancer: {servers: [{url: 'http://w'}]}}}}\n"),
                    ("quoted", "http:\n  routers:\n    web:\n      rule: 'Host(`w`)'\n      service: \"web\"\n      entryPoints: ['websecure']\n"
                               "  services:\n    web:\n      loadBalancer:\n        servers:\n        - url: 'http://w'\n          weight: 0x2\n"),
                    ("tcp-only", "tcp:\n  routers:\n    db: {rule: HostSNI(`*`), service: db}\n"), ("empty", ""), ("list", "- a\n"),
                    ("http-null", "http:\n"), ("routers-list", "http:\n  routers: [a]\n"), ("services-str", "http:\n  services: x\n"),
                    ("mws-list", "http:\n  middlewares: [a]\n"), ("router-null", "http:\n  routers:\n    web:\n"),
                    ("tps-str", "http:\n  serversTransports: x\n"), ("lb-null", "http:\n  services:\n    web-service:\n      loadBalancer:\n"),
                    ("tls-domains", "http:\n  routers:\n    web:\n      rule: Host(`w`)\n      service: web\n      tls:\n        certResolver: le\n"
                                    "        domains:\n        - main: a.com\n          sans: [b.com]\n        - {main: c.com}\n        - main: d.com\n"),
                    ("hc-existing", "http:\n  routers:\n    web: {rule: Host(`w`), service: web}\n  services:\n    web:\n      loadBalancer:\n"
                                    "        servers: [{url: 'http://w'}]\n        healthCheck: {path: /old, scheme: https, interval: 5s}\n")):
    tree = files_for("single", text)
    s = setting("", "single")
    save(f"doc-{tname}-new", tree, s, web("fresh"))
    save(f"doc-{tname}-edit", tree, s, edit_of("web", backendsJsonHttp=BEJ["hc"], tlsWildcardMain="a.com"))
    save(f"doc-{tname}-tpl", tree, s, edit_of("tpl"))

EXTRA_DOCS = {
    "tp-foreign": ("http:\n  routers:\n    web: {rule: Host(`w`), service: web}\n  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n"
                   "  serversTransports:\n    web-transport: {serverName: 'x'}\n", ""),
    "tp-owned": ("http:\n  routers:\n    web: {rule: Host(`w`), service: web}\n  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n"
                 "  serversTransports:\n    web-transport: {serverName: 'old', insecureSkipVerify: true, forwardingTimeouts: {dialTimeout: '5s'}}\n",
                 "managed_middlewares:\n  tp::web-transport: {kind: route-transport, route: web}\n"),
    "hdr-cross": ("http:\n  routers:\n    x: {rule: Host(`x`), service: x}\n  middlewares:\n    web-headers: {headers: {frameDeny: true}}\n",
                  "managed_middlewares:\n  web-headers: {kind: route-headers, route: web}\n"),
    "tls-many": ("http:\n  routers:\n    web:\n      rule: Host(`w`)\n      service: web\n      tls:\n        domains:\n        - {main: a.com}\n"
                 "        - {main: c.com, sans: ['x.c.com']}\n        - main: d.com\n  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n", ""),
}
for dname, (text, extra) in EXTRA_DOCS.items():
    for layout in ("single", "multi"):
        tree = files_for(layout, text, BASE_T if layout == "multi" else None)
        s = setting(extra, layout)
        rid = "web" if layout == "single" else "dynamic.yml::web"
        save(f"x-{dname}-{layout}-sni", tree, s, edit_of(rid, backendServerName="new.local", insecureSkipVerify="true"))
        save(f"x-{dname}-{layout}-plain", tree, s, edit_of(rid))
        save(f"x-{dname}-{layout}-stream", tree, s, edit_of(rid, streamingPresetEnabled="true"))
        save(f"x-{dname}-{layout}-hdr", tree, s, edit_of(rid, headersPresetEnabled="true"))
        save(f"x-{dname}-{layout}-tlsmain", tree, s, edit_of(rid, tlsWildcardMain="c.com"))
        save(f"x-{dname}-{layout}-tlsmain-d", tree, s, edit_of(rid, tlsWildcardMain="d.com", tlsWildcardSans="e.com"))
        if layout == "multi":
            save(f"x-{dname}-cross-hdr", tree, s, edit_of("b.yml::web", headersPresetEnabled="true", configFile="dynamic.yml"))
for sname, extra in (("disabled-agent-only", "disabled_routes:\n  agent_a1::fresh: {protocol: http}\n  agent_a1::b.yml::cl: {protocol: http}\n"),
                     ("disabled-udp", "disabled_routes:\n  fresh: {protocol: udp}\n  cl: {protocol: 7}\n")):
    s = setting(extra, "single")
    save(f"set-{sname}-new", BASE_TREE, s, web("fresh"))
    save(f"set-{sname}-cl", BASE_TREE, s, web("cl"))

TWINS[0] = False
for caller in ("session", "key", "anon", "badkey", "fetch-key", "fetch-nocsrf", "fetch-german", "proxied"):
    save(f"caller-{caller}", BASE_TREE, TS0, web("cl"), caller=caller)
    save(f"caller-{caller}-err", BASE_TREE, TS0, web(""), caller=caller)
for bname, (body, ctype) in {"json": (json.dumps({"serviceName": "j"}), harness.J), "text": ("serviceName=t", "text/plain"),
                             "none": (None, None), "semicolon": ("serviceName=a;b", U), "badpct": ("serviceName=%zz", U),
                             "latin": ("serviceName=%E9", U), "brace": ("{serviceName=x", U)}.items():
    run_case(f"body-{bname}", BASE_TREE, TS0, "fetch", "POST", "/save", body, ctype)
for q in ("?agent_id=a1", "?server=x", "?x=1"):
    run_case("query", BASE_TREE, TS0, "fetch", "POST", "/save" + q, enc(web("q1")), U)
run_case("prefix", BASE_TREE, TS0, "fetch", "POST", "/de/save", enc(web("q2")), U)
TWINS[0] = True
for sname, extra in (("git", "git_backup_enabled: true\ngit_backup_auto_push: true\ngit_backup_repo: https://git.example.test/r.git\n"),
                     ("git-manual", "git_backup_enabled: true\ngit_backup_auto_push: false\n"), ("keep1", "backup_keep_count: 1\n"),
                     ("ledger-list", "managed_middlewares: [a]\n"), ("ledger-null", "managed_middlewares: null\n"),
                     ("disabled-null", "disabled_routes: null\n"), ("disabled-list", "disabled_routes: [a]\n"),
                     ("domains", "domains: [a.example.com, b.example.com]\ncert_resolver: ' le , zerossl '\n"),
                     ("domains-empty", "domains: []\n"), ("resolver-empty", "cert_resolver: ''\n"),
                     ("disabled-other", "disabled_routes:\n  fresh: {protocol: http, router: {rule: Host(`x`)}}\n  t-fresh: {protocol: tcp}\n"
                                        "  agent_a1::fresh: {protocol: http}\n  b.yml::cl: {protocol: 5}\n"),
                     ("disabled-web", "disabled_routes:\n  web: {protocol: http, router: {rule: Host(`x`), service: web}, service: {}}\n"),
                     ("hdr-ledger", "managed_middlewares:\n  web-headers: {kind: route-headers, route: web}\n  fresh-headers: {kind: route-headers}\n"),
                     ("unreadable", "x: [\n")):
    s = setting(extra, "single")
    tree = BASE_TREE + ([{"path": f"backups/dynamic.yml.2025010{i}_000000.bak", "file": f"old{i}"} for i in range(1, 4)] if sname == "keep1" else [])
    save(f"set-{sname}-new", tree, s, web("fresh"))
    save(f"set-{sname}-cl", tree, s, web("cl", subdomain="z"))
    save(f"set-{sname}-edit", tree, s, edit_of("web", headersPresetEnabled="true"))
    save(f"set-{sname}-err", tree, s, web("x", targetIp="", backendsJsonHttp=""))
    save(f"set-{sname}-taken", tree, s, web("web"))
FS = [("readonly-file", BASE_TREE + [{"path": "dynamic.yml", "mode": 0o444}]),
      ("readonly-dir", [{"path": "tree/dynamic.yml", "file": BASE_T}, {"path": "tree", "mode": 0o555}]),
      ("backups-file", BASE_TREE + [{"path": "backups", "file": "x"}]),
      ("is-dir", [{"path": "dynamic.yml", "dir": True}]), ("missing", [])]
for fname, tree in FS:
    s = setting("", "dir" if fname == "readonly-dir" else "single")
    save(f"fs-{fname}-new", tree, s, web("fresh"))
    save(f"fs-{fname}-taken", tree, s, web("web"))
    save(f"fs-{fname}-err", tree, s, web("x", backendServerName="bad name"))
AGT = BASE_TREE + [{"path": "agents.yml", "file": AGENTS_YML}]
for scname in ("ok", "get-500"):
    save(f"agent-{scname}", AGT, TS0, web("ag", agent_id="a1"), script=AGENT_SCRIPTS[scname])
    save(f"agent-{scname}-unknown", AGT, TS0, web("ag", agent_id="zz"), script=AGENT_SCRIPTS[scname])


def cj(children, ctype="weighted", **extra):
    out = dict(extra)
    out["children"] = children
    if ctype is not None:
        out["compositeType"] = ctype
    return json.dumps(out)


M1 = {"kind": "manual", "address": "10.0.0.1:80", "weight": 3, "percent": 10}
M2 = {"kind": "manual", "address": "https://10.0.0.2:443", "scheme": "http", "weight": 1, "percent": 20}
M3 = {"address": "h3", "scheme": "h2c"}
S1 = {"kind": "service", "name": "web", "weight": 2, "percent": 50}
SRV = [{"host": "10.0.0.7", "port": "80"}]
COMP = {
    "w2": cj([M1, M2]), "w-svc": cj([S1, M1]), "w-svc-only": cj([S1]), "m3": cj([M1, M2, M3], "mirroring"),
    "m1": cj([M1], "mirroring"), "m-svc": cj([S1, M2], "mirroring"), "f2": cj([M1, S1], "failover"),
    "f1": cj([M2], "failover"), "f3": cj([M1, M2, M3], "failover"), "lb": cj([M1, S1, M2], "loadBalancer"),
    "lb-svc-only": cj([S1], "loadBalancer"), "bad-type": cj([M1], "random"), "type-upper": cj([M1], " Weighted "),
    "type-spaced": cj([M1, M2], " mirroring "), "type-false": cj([M1], False), "type-null": cj([M1], None),
    "type-missing": json.dumps({"children": [M1]}), "type-num": cj([M1], 5), "type-list": cj([M1], ["weighted"]),
    "empty": cj([]), "null": cj(None), "obj": cj({"a": 1}), "str": cj("abc"), "num": cj(5), "true": cj(True),
    "zero": cj(0), "items-odd": cj([1, "x", None, [M1], {"kind": "service"}, {"kind": "service", "name": "  "}, {"address": ""},
                                    {"address": "   "}, M1]),
    "weights": cj([dict(M1, weight=" 4 "), dict(M1, weight="1_0"), dict(M1, weight="x"), dict(M1, weight=2.7),
                   dict(M1, weight=True), dict(M1, weight=None), dict(M1, weight=[]), dict(M1, weight=-5),
                   dict(M1, weight="+7"), dict(M1, weight="_1"), dict(M1, weight="1__0"), dict(M1, weight="\t9 "),
                   dict(M1, weight=0), dict(M1, weight=1e2), dict(M1, weight={})]),
    "weights-nl": cj([dict(M1, weight="\t9\n")]), "weights-big": cj([dict(M1, weight=10 ** 20)]), "weights-float-big": cj([dict(M1, weight=1e30)]),
    "weights-unicode": cj([dict(M1, weight="\u0663")]), "percents": cj([M1, dict(M2, percent="33"), dict(M3, percent=-1.5)], "mirroring"),
    "kinds": cj([{"kind": "SERVICE", "name": "web"}, {"kind": " Service ", "name": " api@docker "}, {"kind": 5, "address": "k5"},
                 {"kind": "other", "address": "o1", "name": "ignored"}, {"kind": True, "address": "kt"}]),
    "kind-unicode": cj([{"kind": "\u017fervice", "name": "web"}]), "kind-float": cj([{"kind": 1.5, "address": "x"}]),
    "addr": cj([{"address": "a://b"}, {"address": " h:1 ", "scheme": "  "}, {"address": 5, "scheme": 7}, {"address": True},
                {"address": "caf\u00e9.local", "scheme": "HTTPS"}]),
    "addr-float": cj([{"address": 1.5}]), "name-num": cj([{"kind": "service", "name": 12}]),
    "self": cj([{"kind": "service", "name": "fresh-service"}]), "self-at": cj([{"kind": "service", "name": "fresh-service@file"}]),
    "self-web": cj([{"kind": "service", "name": "web@docker"}, M1]),
    "loop": cj([{"kind": "service", "name": "loopx"}, M1]), "loop-deep": cj([{"kind": "service", "name": "loopa"}]),
    "srv-w2": cj([M1, M2], servers=SRV), "srv-sticky-2": cj([M1, M2], servers=SRV, sticky={"enabled": True, "cookieName": "c"}),
    "srv-sticky-1": cj([M1, S1], servers=SRV, sticky={"enabled": True}),
    "srv-hc-2": cj([M1, M3], "mirroring", servers=SRV, healthCheck={"enabled": True, "path": "/h"}),
    "srv-hc-lb": cj([M1, M2], "loadBalancer", servers=SRV, healthCheck={"enabled": True, "path": "/h"}, priority=5),
    "srv-prio": cj([M1, M2], servers=SRV, priority="9"), "srv-empty-w": cj([M1, M2], servers=[]),
}
COMP_T = ("http:\n  routers:\n    web: {rule: Host(`w`), service: web}\n    other: {rule: Host(`o`), service: web-backend-1}\n  services:\n"
          "    web:\n      weighted:\n        services:\n        - {name: web-backend-1, weight: 1}\n        - {name: web-backend-2, weight: 2}\n"
          "        sticky: {cookie: {name: x}}\n      loadBalancer: {servers: [{url: 'http://stale'}]}\n"
          "    web-backend-1:\n      loadBalancer:\n        servers: [{url: 'http://old1'}]\n        passHostHeader: false\n"
          "    web-backend-2: {loadBalancer: {servers: [{url: 'http://old2'}]}}\n    web-backend-9: {loadBalancer: {servers: [{url: 'http://old9'}]}}\n"
          "    web-backend-x: text\n    fresh-backend-1: {loadBalancer: {servers: [{url: 'http://f1'}]}}\n"
          "    loopx:\n      mirroring: {service: loopy, mirrors: [{name: fresh-service@file}]}\n"
          "    loopy: {failover: {service: a, fallback: web-service}}\n    loopa: {weighted: {services: [{name: loopb}]}}\n"
          "    loopb: {weighted: {services: [{name: loopa}, {name: 7}, {name: fresh-service}]}}\n")
COMP_L = ("managed_middlewares:\n  svc::web: {kind: composite-service, type: weighted, children: [web-backend-1, web-backend-2], file: dynamic.yml}\n"
          "  svc::web-backend-1: {kind: composite-service, type: loadBalancer, child: true, parent: web}\n"
          "  svc::web-backend-9: {kind: composite-service}\n  svc::fresh-service: {kind: composite-service}\n"
          "  agent_a1::svc::web: {kind: x}\n")
COMP_M = ("http:\n  routers:\n    web: {rule: Host(`w`), service: web}\n  services:\n    web:\n      mirroring:\n        service: web-backend-1\n"
          "        mirrors: [{name: web-backend-2, percent: 5}]\n        maxBodySize: 100\n    web-backend-1: {loadBalancer: {servers: [{url: 'http://m1'}]}}\n"
          "    web-backend-2: {loadBalancer: {servers: [{url: 'http://m2'}]}}\n")
for kname, raw in COMP.items():
    save(f"cmp-{kname}-new", BASE_TREE, TS0, web("fresh", backendsJsonHttp=raw))
    save(f"cmp-{kname}-noip", BASE_TREE, TS0, web("fresh", backendsJsonHttp=raw, targetIp=""))
    save(f"cmp-{kname}-edit", BASE_TREE, TS0, edit_of("web", backendsJsonHttp=raw))
    for tname, text, extra in (("c", COMP_T, ""), ("cl", COMP_T, COMP_L), ("m", COMP_M, COMP_L)):
        s = setting(extra, "single")
        tree = files_for("single", text)
        save(f"cmp-{tname}-{kname}-edit", tree, s, edit_of("web", backendsJsonHttp=raw))
        save(f"cmp-{tname}-{kname}-new", tree, s, web("fresh", backendsJsonHttp=raw))
    if kname in ("w2", "m3", "f2", "lb", "empty", "srv-w2", "w-svc"):
        for tname, text, extra in (("c", COMP_T, ""), ("cl", COMP_T, COMP_L)):
            s = setting(extra, "single")
            tree = files_for("single", text)
            save(f"cmp-{tname}-{kname}-rn", tree, s, edit_of("web", name="web2", backendsJsonHttp=raw))
            save(f"cmp-{tname}-{kname}-ins", tree, s, edit_of("web", backendsJsonHttp=raw, insecureSkipVerify="true", passHostHeader="false"))
            save(f"cmp-{tname}-{kname}-ref", tree, s, edit_of("web", backendsJsonHttp=raw, add=[("serviceRef", "loopa")]))
        s = setting("", "multi")
        save(f"cmp-multi-{kname}-new", files_for("multi", BASE_T, COMP_T), s, web("fresh", backendsJsonHttp=raw, configFile="b.yml"))
        save(f"cmp-multi-{kname}-edit", files_for("multi", COMP_T, BASE_T), s, edit_of("dynamic.yml::web", backendsJsonHttp=raw))
for tname, text, extra in (("c", COMP_T, ""), ("cl", COMP_T, COMP_L), ("m", COMP_M, COMP_L)):
    s = setting(extra, "single")
    tree = files_for("single", text)
    save(f"cmp-{tname}-plain-edit", tree, s, edit_of("web"))
    save(f"cmp-{tname}-noip-edit", tree, s, edit_of("web", targetIp="", backendsJsonHttp=""))
    save(f"cmp-{tname}-noip-name", tree, s, web("x9", targetIp="", backendsJsonHttp="", originalName="web"))
    save(f"cmp-{tname}-srv-edit", tree, s, edit_of("web", backendsJsonHttp=json.dumps({"servers": SRV})))
CSTEPS = {
    "w-m-f": [web("cc", backendsJsonHttp=COMP["w2"]), edit_of("cc", backendsJsonHttp=COMP["m3"]), edit_of("cc", backendsJsonHttp=COMP["f2"]),
              edit_of("cc", backendsJsonHttp=COMP["lb"]), edit_of("cc", backendsJsonHttp=COMP["w-svc"]), edit_of("cc", name="cc2", backendsJsonHttp=COMP["w2"]),
              edit_of("cc2", backendsJsonHttp=COMP["empty"]), edit_of("cc2", backendsJsonHttp=json.dumps({"servers": SRV}))],
    "w-plain": [web("cp", backendsJsonHttp=COMP["srv-w2"], insecureSkipVerify="true"), edit_of("cp", backendsJsonHttp=COMP["w2"]),
                edit_of("cp", backendsJsonHttp="", targetIp=""), edit_of("cp"), edit_of("cp", backendsJsonHttp=COMP["m1"])],
    "loop": [web("la", backendsJsonHttp=COMP["w2"]), web("lb", backendsJsonHttp=cj([{"kind": "service", "name": "la-service"}])),
             edit_of("la", backendsJsonHttp=cj([{"kind": "service", "name": "lb-service"}]))],
}
for cname, steps in CSTEPS.items():
    chain(f"cchain-{cname}-single", files_for("single", BASE_T), "single", steps)

MV_A = ("http:\n  routers:\n    web:\n      rule: Host(`w`)\n      service: web\n      middlewares: [web-headers]\n      tls: {certResolver: le, domains: [{main: a.com}, {main: b.com, sans: [c.b.com]}]}\n"
        "    api: {rule: Host(`a`), service: shared}\n    errs: {rule: Host(`e`), service: errsvc}\n"
        "  services:\n    web:\n      loadBalancer:\n        servers: [{url: 'http://w'}]\n        serversTransport: web-transport\n"
        "    shared: {loadBalancer: {servers: [{url: 'http://s'}]}}\n    errsvc: {loadBalancer: {servers: [{url: 'http://e'}]}}\n"
        "    mwsvc: {loadBalancer: {servers: [{url: 'http://m'}]}}\n"
        "  middlewares:\n    web-headers: {headers: {frameDeny: true}}\n    err: {errors: {service: mwsvc, query: /e}}\n"
        "  serversTransports:\n    web-transport: {insecureSkipVerify: true}\n"
        "tcp:\n  routers:\n    web: {rule: HostSNI(`*`), service: tweb}\n  services:\n    tweb: {loadBalancer: {servers: [{address: 'a:1'}]}}\n"
        "  serversTransports:\n    web-transport: {dialTimeout: 5s}\n")
MV_A_ONLY = ("http:\n  routers:\n    solo: {rule: Host(`s`), service: solo}\n  services:\n    solo: {loadBalancer: {servers: [{url: 'http://s'}]}}\n")
MV_B = "http:\n  routers:\n    lan: {rule: Host(`l`), service: shared}\n"
MV_L = ("managed_middlewares:\n  tp::web-transport: {kind: route-transport, route: web}\n  web-headers: {kind: route-headers, route: web}\n"
        "  tcptp::web-transport: {kind: route-transport, route: web}\n  tp::api-transport: {kind: route-transport}\n")
MV_LATE = {"sni": {"backendServerName": "bad name"}, "f3": {"backendsJsonHttp": COMP["f3"]},
           "self": {"backendsJsonHttp": cj([{"kind": "service", "name": "web"}])},
           "loop": {"backendsJsonHttp": cj([{"kind": "service", "name": "loopz"}, M1])},
           "rt": {"routerReadTimeout": "10x"}, "tls": {"stCipherSuites": "nope"}}
MV_B_LOOP = MV_B + "  services:\n    loopz: {weighted: {services: [{name: web}]}}\n"
MV_TPL = MV_A.replace("Host(`a`)", "Host(`{{ env \"A\" }}`)")
for layout in ("multi", "dir"):
    for lname, extra in (("l", MV_L), ("n", "")):
        s = setting(extra, layout)
        tree = files_for(layout, MV_A, MV_B)
        pre = f"mv-{layout}-{lname}"
        save(f"{pre}-plain", tree, s, edit_of("dynamic.yml::web", configFile="b.yml"))
        save(f"{pre}-rename", tree, s, edit_of("dynamic.yml::web", name="web2", configFile="b.yml"))
        save(f"{pre}-hdr-on", tree, s, edit_of("dynamic.yml::web", configFile="b.yml", headersPresetEnabled="true"))
        save(f"{pre}-hdr-absent", tree, s, edit_of("dynamic.yml::web", configFile="b.yml", headersPresetPresent="false"))
        save(f"{pre}-ins", tree, s, edit_of("dynamic.yml::web", configFile="b.yml", insecureSkipVerify="true", backendServerName="x.local"))
        save(f"{pre}-ref", tree, s, edit_of("dynamic.yml::web", configFile="b.yml", add=[("serviceRef", "shared")]))
        save(f"{pre}-ref-api", tree, s, edit_of("dynamic.yml::api", configFile="b.yml"))
        save(f"{pre}-shared", tree, s, edit_of("dynamic.yml::api", configFile="b.yml", add=[("detachServiceRef", "true")]))
        save(f"{pre}-errs", tree, s, edit_of("dynamic.yml::errs", configFile="b.yml"))
        save(f"{pre}-tls", tree, s, edit_of("dynamic.yml::web", configFile="b.yml", tlsWildcardMain="z.com"))
        save(f"{pre}-cmp", tree, s, edit_of("dynamic.yml::web", configFile="b.yml", backendsJsonHttp=COMP["w2"]))
        save(f"{pre}-back", tree, s, edit_of("b.yml::lan", configFile="dynamic.yml"))
        save(f"{pre}-taken", tree, s, edit_of("b.yml::lan", name="web", configFile="dynamic.yml"))
        save(f"{pre}-ghost", tree, s, edit_of("ghost.yml::web", configFile="b.yml"))
        save(f"{pre}-noext", tree, s, edit_of("dynamic::web", configFile="b.yml"))
        save(f"{pre}-same", tree, s, edit_of("dynamic::web", configFile="dynamic.yml"))
        save(f"{pre}-blank", tree, s, edit_of("::web", configFile="b.yml"))
        save(f"{pre}-blank2", tree, s, edit_of("::lan", configFile="dynamic.yml"))
        save(f"{pre}-trav", tree, s, edit_of("../manager.yml::web", configFile="b.yml"))
        save(f"{pre}-new", tree, s, edit_of("dynamic.yml::web", configFile="brand-new"))
        save(f"{pre}-solo", files_for(layout, MV_A_ONLY, MV_B), s, edit_of("dynamic.yml::solo", configFile="b.yml"))
        save(f"{pre}-tpl", files_for(layout, MV_TPL, MV_B), s, edit_of("dynamic.yml::web", configFile="b.yml"))
        save(f"{pre}-tpl-target", files_for(layout, MV_B, MV_TPL), s, edit_of("dynamic.yml::lan", configFile="b.yml"))
        save(f"{pre}-comments", files_for(layout, "# c\n" + MV_A, MV_B), s, edit_of("dynamic.yml::web", configFile="b.yml"))
        for late, over in MV_LATE.items():
            save(f"{pre}-late-{late}", files_for(layout, MV_A, MV_B_LOOP), s, edit_of("dynamic.yml::web", configFile="b.yml", **over))
            save(f"{pre}-late-rn-{late}", files_for(layout, MV_A, MV_B_LOOP), s, edit_of("dynamic.yml::web", name="web5", configFile="b.yml", **over))
    mv_steps = [[(k, v) for k, v in edit_of("dynamic.yml::web", configFile="b.yml", headersPresetEnabled="true")],
                edit_of("b.yml::web", configFile="dynamic.yml", insecureSkipVerify="true"),
                edit_of("dynamic.yml::web", name="w3", configFile="b.yml", backendsJsonHttp=COMP["m3"])]
    chain(f"mvchain-{layout}", files_for(layout, MV_A, MV_B), layout, mv_steps, extra=MV_L)
DIR_NEW = [("plain", "fresh2"), ("ext", "fresh3.yml"), ("yaml", "fresh4.yaml"), ("hidden", ".hid"), ("own", "manager"),
           ("sub", "sub/x"), ("bs", "a\\b"), ("dots", ".."), ("space", " sp "), ("unicode", "caf\u00e9")]
HID = [{"path": "tree/.hid.yml", "file": "http:\n  routers:\n    hidr: {rule: Host(`h`), service: hids}\n"}]
for nname, cf in DIR_NEW:
    s = setting("", "dir")
    tree = files_for("dir", BASE_T, MV_B, extra=HID)
    save(f"nf-{nname}-new", tree, s, web("fresh", configFile=cf))
    save(f"nf-{nname}-hdr", tree, s, web("fresh", configFile=cf, headersPresetEnabled="true", insecureSkipVerify="true"))
    save(f"nf-{nname}-cmp", tree, s, web("fresh", configFile=cf, backendsJsonHttp=COMP["w2"]))
    save(f"nf-{nname}-move", tree, s, edit_of("dynamic.yml::web", configFile=cf))
    save(f"nf-{nname}-taken", tree, s, web("hidr", configFile=cf))
    save(f"nf-{nname}-ref", tree, s, web("fresh", configFile=cf, add=[("serviceRef", "web")]))
chain("nfchain", files_for("dir", BASE_T, MV_B), "dir",
      [web("nn", configFile="newone"), edit_of("newone::nn", insecureSkipVerify="true"), edit_of("newone::nn", configFile="b.yml")])
CL_A = ("http:\n  routers:\n    src:\n      rule: Host(`s`)\n      service: src\n      tls:\n        certResolver: le\n        domains:\n        - {main: a.com, sans: [x.a.com]}\n"
        "        - main: b.com\n          sans:\n          - y.b.com\n        - {main: c.com}\n  services:\n    src: {loadBalancer: {servers: [{url: 'http://s'}]}}\n")
CL_DIS = ("disabled_routes:\n  dsrc: {protocol: http, router: {rule: Host(`d`), service: dsrc, tls: {domains: [{main: d.com}, {main: e.com, sans: [f.e.com]}]}},"
          " service: {}}\n  tsrc: {protocol: tcp, router: {rule: HostSNI(`t`), tls: {domains: [{main: t.com}, {main: u.com}]}}}\n"
          "  b.yml::bsrc: {protocol: http, router: {tls: {domains: [{main: g.com}, {main: h.com}]}}}\n  odd: {protocol: http, router: [x]}\n")
for layout in ("single", "multi", "dir"):
    s = setting(CL_DIS, layout)
    for tname, tree in (("a", files_for(layout, CL_A, MV_B)), ("b", files_for(layout, MV_B, CL_A)),
                        ("tpl", files_for(layout, MV_B, CL_A.replace("Host(`s`)", "Host(`{{ .S }}`)")))):
        if layout == "single" and tname != "a":
            continue
        for cname, clone, cfile in (("plain", "src", ""), ("file", "b.yml::src", ""), ("cof", "src", "b.yml"), ("cof-dyn", "src", "dynamic.yml"),
                                    ("dis", "dsrc", ""), ("dis-tcp", "tsrc", ""), ("dis-file", "b.yml::bsrc", ""), ("dis-odd", "odd", ""),
                                    ("missing", "nope", ""), ("ghost", "ghost.yml::src", ""), ("cof-ghost", "src", "ghost.yml"),
                                    ("multi-colon", "a::b.yml::src", ""), ("blank-file", "::src", "")):
            for main in ("a.com", "z.com"):
                save(f"cl-{layout}-{tname}-{cname}-{main}", tree, s, web("fresh", cloneOf=clone, cloneOfFile=cfile, tlsWildcardMain=main))
            save(f"cl-{layout}-{tname}-{cname}-nomain", tree, s, web("fresh", cloneOf=clone, cloneOfFile=cfile))
            save(f"cl-{layout}-{tname}-{cname}-edit", tree, s, edit_of("web" if layout == "single" else "dynamic.yml::web", cloneOf=clone, tlsWildcardMain="q.com"))

HOSTILE = ["a\nb", "a\rb", "a\r\nb", "\na", "a\n", "a\x85b", "a\u2028b", "a\u2029b", "\u2028", "a\n\nb", "a\n  b", "a \n b",
           "a: b", "a #b", "#a", "- a", "-a", "? a", "?a", ": a", "a:", "[a]", "{a}", "a,b", "&a", "*a", "!a", "!!str a",
           "|a", ">a", "%a", "@a", "`a", "'a", "a'", '"a', 'a"', "a'b\"c", "a\\b", "a\tb", "\ta", "a\x00b", "a\x1bb",
           "a\x7fb", "a\u00a0b", "\u00a0a", "\ufeffa", "a\ufeff", "a\u200bb", "\u3000a", "caf\u00e9", "\U0001f600",
           "true", "null", "~", "0x1F", "1e3", "0o7", "<<", "---", "...", "a" * 300, "{{ .X }}", "__TM_TEMPLATE_0__"]
HFIELDS = ["serviceName", "targetIp", "targetPort", "scheme", "httpRule", "subdomain", "domains", "middlewares", "entryPoints",
           "certResolver", "tlsWildcardMain", "tlsOptionsProfile", "backend"]
H_DOCS = {"new": BASE_T, "edit": BASE_T,
          "quoted": "http:\n  routers:\n    web:\n      rule: 'Host(`w`)'\n      service: \"web\"\n  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n",
          "tpl": TPL.replace("tpl", "web")}
TWINS[0] = False
for hi, hv in enumerate(HOSTILE):
    for field in HFIELDS:
        for dname, text in H_DOCS.items():
            over = {}
            if field == "backend":
                over["backendsJsonHttp"] = json.dumps({"servers": [{"host": hv, "port": "80"}]})
            elif field != "serviceName":
                over[field] = hv
            tree = files_for("single", text)
            name = hv if field == "serviceName" else ("fresh" if dname == "new" else "web")
            if dname == "new":
                fields = web(name, **over)
            else:
                fields = edit_of("web", name=name, **over)
            save(f"hx-{hi}-{field}-{dname}", tree, TS0, fields)
TWINS[0] = True
for tname, text in (("dom-tpl", CL_A.replace("main: b.com", "main: '{{ .B }}.com'")),):
    for layout in ("multi", "dir"):
        s = setting("", layout)
        tree = files_for(layout, MV_B, text)
        save(f"cl-{layout}-{tname}-a.com", tree, s, web("fresh", cloneOf="src", tlsWildcardMain="a.com"))
        save(f"cl-{layout}-{tname}-nomain", tree, s, web("fresh", cloneOf="src"))

DIS_T0 = "http:\n  routers:\n    other: {rule: Host(`o`), service: osvc}\n  services:\n    osvc: {loadBalancer: {servers: [{url: 'http://o'}]}}\n"
DIS_T1 = ("http:\n  routers:\n    lan: {rule: Host(`l`), service: web}\n  services:\n    web:\n      loadBalancer:\n        servers: [{url: 'http://shared'}]\n"
          "  serversTransports:\n    web-transport: {insecureSkipVerify: true}\n")
DIS_TPL = DIS_T0 + "    tsvc: {loadBalancer: {servers: [{url: 'http://{{ .T }}'}]}}\n"
WEB_SNAP = ("{protocol: http, router: {rule: Host(`w`), service: web, entryPoints: [websecure], middlewares: [a, b], "
            "tls: {certResolver: le, domains: [{main: a.com}, {main: b.com, sans: [c.b.com]}]}}, "
            "service: {loadBalancer: {servers: [{url: 'http://w'}], passHostHeader: false}}, configFile: '', serviceConfigFile: ''}")
DSNAPS = {
    "plain": WEB_SNAP,
    "nosvc": "{protocol: http, router: {rule: Host(`w`), service: web}}",
    "svc-empty": "{protocol: http, router: {rule: Host(`w`), service: web}, service: {}}",
    "svc-at": "{protocol: http, router: {rule: Host(`w`), service: web@file}, service: {loadBalancer: {servers: [{url: 'http://w'}]}}}",
    "svc-other": "{protocol: http, router: {rule: Host(`w`), service: osvc}, service: {loadBalancer: {servers: [{url: 'http://x'}]}}}",
    "svc-cf": ("{protocol: http, router: {rule: Host(`w`), service: web}, service: {loadBalancer: {servers: [{url: 'http://w'}]}},"
               " configFile: dynamic.yml, serviceConfigFile: b.yml}"),
    "svc-cf-ghost": ("{protocol: http, router: {rule: Host(`w`), service: web}, service: {loadBalancer: {servers: [{url: 'http://w'}]}},"
                     " configFile: dynamic.yml, serviceConfigFile: ghost.yml}"),
    "composite": ("{protocol: http, router: {rule: Host(`w`), service: web}, service: {weighted: {services: [{name: web-backend-1, weight: 1}]}}}"),
    "tcp": "{protocol: tcp, router: {rule: HostSNI(`*`), service: web}, service: {loadBalancer: {servers: [{address: 'a:1'}]}}}",
    "udp": "{protocol: udp, router: {entryPoints: [dns], service: web}, service: {loadBalancer: {servers: [{address: 'a:53'}]}}}",
    "proto-odd": "{protocol: ftp, router: {rule: Host(`w`), service: web}, service: {}}",
    "proto-num": "{protocol: 7, router: {rule: Host(`w`), service: web}, service: {}}",
    "proto-missing": "{router: {rule: Host(`w`), service: web}, service: {loadBalancer: {servers: [{url: 'http://w'}]}}}",
    "router-list": "{protocol: http, router: [x], service: {}}",
    "router-svc-num": "{protocol: http, router: {rule: Host(`w`), service: 5}, service: {loadBalancer: {servers: []}}}",
    "cf-num": "{protocol: http, router: {rule: Host(`w`), service: web}, service: {}, configFile: 5, serviceConfigFile: 6}",
    "tpl": ("{protocol: http, router: {rule: 'Host(`{{ env \"W\" }}`)', service: web}, "
            "service: {loadBalancer: {servers: [{url: 'http://{{ .W }}'}]}}}"),
    "tp": ("{protocol: http, router: {rule: Host(`w`), service: web}, service: {loadBalancer: {servers: [{url: 'https://w'}],"
           " serversTransport: web-transport}}}"),
}
DEDITS = {
    "plain": {}, "rename": {"name": "web2"}, "taken": {"name": "other"}, "ref": {"add": [("serviceRef", "osvc")]},
    "ref-web": {"add": [("serviceRef", "web")]}, "ins": {"insecureSkipVerify": "true", "backendServerName": "x.local"},
    "hdr": {"headersPresetEnabled": "true"}, "cmp": {"backendsJsonHttp": COMP["w2"]}, "noip": {"targetIp": "", "backendsJsonHttp": ""},
    "tls": {"tlsWildcardMain": "z.com"}, "detach": {"add": [("detachServiceRef", "true")]}, "srv": {"backendsJsonHttp": json.dumps({"servers": SRV})},
}
for sname, snap in DSNAPS.items():
    for layout in ("single", "multi"):
        rid = "web" if layout == "single" else "dynamic.yml::web"
        for tname, text in (("t0", DIS_T0), ("t1", DIS_T1), ("tpl", DIS_TPL)):
            if tname == "tpl" and sname not in ("plain", "tpl"):
                continue
            s = setting("disabled_routes:\n  " + rid + ": " + snap + "\n  agent_a1::web: {protocol: http, router: {rule: Host(`a`)}}\n", layout)
            tree = files_for(layout, text, MV_B)
            for ename, over in DEDITS.items():
                if tname != "t0" and ename not in ("plain", "rename", "ref-web", "ins", "cmp"):
                    continue
                over = dict(over)
                add = over.pop("add", ())
                name = over.pop("name", None)
                save(f"dis-{sname}-{layout}-{tname}-{ename}", tree, s, edit_of(rid, name=name, add=add, **over))
            if layout == "multi" and tname == "t0":
                save(f"dis-{sname}-multi-move", tree, s, edit_of(rid, configFile="b.yml"))
                save(f"dis-{sname}-multi-move-rn", tree, s, edit_of(rid, name="web3", configFile="b.yml"))
    s = setting("disabled_routes:\n  web: " + snap + "\n", "dir")
    save(f"dis-{sname}-dir-plain", files_for("dir", DIS_T0, MV_B), s, edit_of("web"))
dis_steps = [edit_of("web", name="web2", insecureSkipVerify="true"), edit_of("web2", headersPresetEnabled="true"),
             edit_of("web2", backendsJsonHttp=COMP["m3"]), edit_of("web2", backendsJsonHttp=json.dumps({"servers": SRV}))]
chain("dischain", files_for("single", DIS_T0), "single", dis_steps, extra="disabled_routes:\n  web: " + WEB_SNAP + "\n")

AG_L = ("managed_middlewares:\n  agent_a1::tp::web-transport: {kind: route-transport, route: web}\n  agent_a1::web-headers: {kind: route-headers, route: web}\n"
        "  tp::web-transport: {kind: route-transport}\n  agent_a1::svc::web: {kind: composite-service}\n  agent_zz::svc::fresh-backend-1: {kind: x}\n")
AG_DIS = ("disabled_routes:\n  agent_a1::dynamic.yml::gone: {protocol: http, router: {rule: Host(`g`), service: gone}, "
          "service: {loadBalancer: {servers: [{url: 'http://g'}]}}, configFile: dynamic.yml}\n"
          "  agent_a1::dynamic.yml::fresh: {protocol: http, router: {rule: Host(`f`)}}\n  fresh2: {protocol: http}\n")
AG_EDITS = {
    "new": web("fresh", agent_id="a1"), "new-b": web("fresh", agent_id="a1", configFile="b.yml"),
    "new-missing": web("fresh", agent_id="a1", configFile="new.yml"), "new-space": web("fresh", agent_id=" a1 "),
    "new-taken": web("lan", agent_id="a1"), "new-taken-tcp": web("db", agent_id="a1"), "new-dis": web("fresh", agent_id="a1", configFile="dynamic.yml"),
    "new-dis2": web("fresh2", agent_id="a1"),
    "edit": edit_of("dynamic.yml::web", agent_id="a1"), "edit-rn": edit_of("dynamic.yml::web", name="web2", agent_id="a1"),
    "edit-ins": edit_of("dynamic.yml::web", agent_id="a1", insecureSkipVerify="true", backendServerName="x.local"),
    "edit-hdr": edit_of("dynamic.yml::web", agent_id="a1", headersPresetEnabled="true"),
    "edit-hdr-off": edit_of("dynamic.yml::web", agent_id="a1", headersPresetEnabled="false"),
    "edit-cmp": edit_of("dynamic.yml::web", agent_id="a1", backendsJsonHttp=COMP["w2"]),
    "edit-cmp-empty": edit_of("dynamic.yml::web", agent_id="a1", backendsJsonHttp=COMP["empty"]),
    "edit-ref": edit_of("dynamic.yml::web", agent_id="a1", add=[("serviceRef", "shared")]),
    "edit-ref-missing": edit_of("dynamic.yml::web", agent_id="a1", add=[("serviceRef", "nope")]),
    "edit-api": edit_of("dynamic.yml::api", agent_id="a1"), "edit-api-rn": edit_of("dynamic.yml::api", name="api2", agent_id="a1"),
    "edit-api-detach": edit_of("dynamic.yml::api", agent_id="a1", add=[("detachServiceRef", "true")]),
    "edit-noip": edit_of("dynamic.yml::web", agent_id="a1", targetIp="", backendsJsonHttp=""),
    "edit-tls": edit_of("dynamic.yml::web", agent_id="a1", tlsWildcardMain="z.com"),
    "move": edit_of("dynamic.yml::web", agent_id="a1", configFile="b.yml"),
    "move-rn": edit_of("dynamic.yml::web", name="web9", agent_id="a1", configFile="b.yml", headersPresetEnabled="true"),
    "move-missing": edit_of("ghost.yml::web", agent_id="a1", configFile="b.yml"),
    "move-lan": edit_of("b.yml::lan", agent_id="a1", configFile="dynamic.yml"),
    "move-late-sni": edit_of("dynamic.yml::web", agent_id="a1", configFile="b.yml", backendServerName="bad name"),
    "move-late-f3": edit_of("dynamic.yml::web", agent_id="a1", configFile="b.yml", backendsJsonHttp=COMP["f3"]),
    "move-late-self": edit_of("dynamic.yml::web", agent_id="a1", configFile="b.yml", backendsJsonHttp=cj([{"kind": "service", "name": "web"}])),
    "move-late-rt": edit_of("dynamic.yml::web", agent_id="a1", configFile="b.yml", routerReadTimeout="10x"),
    "edit-plain-id": edit_of("web", agent_id="a1"), "edit-gone": edit_of("dynamic.yml::gone", agent_id="a1"),
    "edit-gone-rn": edit_of("dynamic.yml::gone", name="gone2", agent_id="a1", insecureSkipVerify="true"),
    "edit-gone-move": edit_of("dynamic.yml::gone", agent_id="a1", configFile="b.yml"),
    "clone": web("fresh", agent_id="a1", cloneOf="web", tlsWildcardMain="q.com"),
    "clone-file": web("fresh", agent_id="a1", cloneOf="b.yml::lan", tlsWildcardMain="q.com"),
    "clone-cof": web("fresh", agent_id="a1", cloneOf="lan", cloneOfFile="b.yml", tlsWildcardMain="q.com"),
    "clone-dis": web("fresh", agent_id="a1", cloneOf="dynamic.yml::gone", tlsWildcardMain="q.com"),
    "unknown-new": web("fresh", agent_id="zz"), "unknown-cmp": web("fresh", agent_id="zz", backendsJsonHttp=COMP["w2"]),
    "unknown-edit": edit_of("web", agent_id="zz", insecureSkipVerify="true", headersPresetEnabled="true"),
    "git": web("fresh", agent_id="a2"), "nokey": web("fresh", agent_id="a3"),
}
AG_TREE = BASE_TREE + [{"path": "agents.yml", "file": AGENTS_YML}]
for lname, extra in (("plain", ""), ("ledger", AG_L), ("dis", AG_DIS)):
    s = setting(extra, "single")
    for ename, fields in AG_EDITS.items():
        save(f"ag-{lname}-{ename}", AG_TREE, s, fields, script=AGENT_SCRIPTS["ok"])
for scname, script in AGENT_SCRIPTS.items():
    if scname == "ok":
        continue
    for ename in ("new", "edit", "edit-api", "move", "clone", "edit-ref"):
        save(f"agsc-{scname}-{ename}", AG_TREE, TS0, AG_EDITS[ename], script=script)
ag_steps = [web("cy", agent_id="a1", insecureSkipVerify="true"), edit_of("dynamic.yml::cy", agent_id="a1", headersPresetEnabled="true")]
chain("agchain", AG_TREE, "single", ag_steps, script=AGENT_SCRIPTS["ok"])

AL_TREE = [{"path": "real/dynamic.yml", "file": MV_A}, {"path": "alias", "link": "<CFG>/real"}, {"path": "b.yml", "file": MV_B}]
AL_S = setting(MV_L, "alias")
for aname, rid, cf in (("same", "dynamic.yml::web", "<CFG>/alias/dynamic.yml"), ("same-back", "<CFG>/alias/dynamic.yml::web", "dynamic.yml"),
                       ("same-real", "dynamic.yml::web", "<CFG>/real/dynamic.yml"), ("other", "dynamic.yml::web", "b.yml"),
                       ("other-alias", "<CFG>/alias/dynamic.yml::api", "b.yml")):
    save(f"al-{aname}", AL_TREE, AL_S, edit_of(rid, configFile=cf))
    save(f"al-{aname}-rn", AL_TREE, AL_S, edit_of(rid, name="web7", configFile=cf, insecureSkipVerify="true"))


def setn(fields, key, idx, value):
    out, n = [], 0
    for k, v in fields:
        if k == key:
            if n == idx:
                v = value
            n += 1
        out.append((k, v))
    if n <= idx:
        out += [(key, "")] * (idx - n) + [(key, value)]
    return out


NTH = {"ip1": ("targetIp", 1), "port1": ("targetPort", 1), "ep1": ("entryPoints", 1), "cert1": ("certResolver", 1),
       "ip2": ("targetIp", 2), "port2": ("targetPort", 2)}


def pf(proto, name, rid=None, base=None, **kw):
    nth = {k: kw.pop(k) for k in list(kw) if k in NTH}
    if proto == "tcp":
        nth.setdefault("ip1", "10.0.0.8")
        nth.setdefault("port1", "5432")
        nth.setdefault("ep1", "postgres")
    else:
        nth.setdefault("ip2", "10.0.0.53")
        nth.setdefault("port2", "53")
    kw.setdefault("protocol", proto)
    b = base if base is not None else WEB
    fields = edit_of(rid, name=name, base=b, **kw) if rid else form(b, name, **kw)
    for k, v in nth.items():
        key, i = NTH[k]
        fields = setn(fields, key, i, v)
    return fields


def tf(name, rid=None, **kw):
    return pf("tcp", name, rid, **kw)


def uf(name, rid=None, **kw):
    return pf("udp", name, rid, **kw)


TCP_T = ("http:\n  routers:\n    web: {rule: Host(`w`), service: web}\n  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n"
         "tcp:\n  routers:\n    db:\n      rule: HostSNI(`db.example.com`)\n      service: db\n      entryPoints: [postgres]\n"
         "      middlewares: [ipallow, 'quoted']\n      tls: {certResolver: le, domains: [{main: db.example.com, sans: [x.db.example.com]}], options: 'modern'}\n"
         "    pt: {rule: HostSNI(`pt.example.com`), service: pt, tls: {passthrough: true}}\n"
         "    shared1: {rule: HostSNI(`s1`), service: tshared}\n    shared2: {rule: HostSNI(`s2`), service: tshared}\n"
         "    ref: {rule: HostSNI(`r`), service: tshared@file, middlewares: m1}\n"
         "    bare: {rule: HostSNI(`b`), service: bare-service}\n"
         "  services:\n    db:\n      loadBalancer:\n        servers:\n        - address: '10.0.0.1:5432'\n        serversTransport: db-transport\n"
         "    pt: {loadBalancer: {servers: [{address: 'p:443'}], serversTransport: foreign-tp}}\n"
         "    tshared: {loadBalancer: {servers: [{address: 's:1'}]}}\n"
         "    bare-service: {loadBalancer: {servers: [{address: 'b:1'}], passHostHeader: false, serversTransport: bare-transport}}\n"
         "  serversTransports:\n    db-transport:\n      dialTimeout: 5s\n      proxyProtocol: {version: 1}\n      tls:\n        serverName: db.internal\n"
         "        rootCAs: [/ca.pem]\n        minVersion: VersionTLS12\n        insecureSkipVerify: true\n"
         "    foreign-tp: {dialTimeout: 3s}\n    bare-transport: {tls: {spiffe: {ids: [x]}}}\n"
         "udp:\n  routers:\n    dns: {entryPoints: [dns], service: dns}\n    dns2: {entryPoints: [dns], service: dns}\n"
         "  services:\n    dns: {loadBalancer: {servers: [{address: '10.0.0.53:53'}]}}\n")
TCP_B = ("tcp:\n  routers:\n    lan: {rule: HostSNI(`l`), service: tshared, tls: {certResolver: le}}\n"
         "udp:\n  routers:\n    ulan: {entryPoints: [dns], service: dns}\n")
TCP_L = ("managed_middlewares:\n  tcptp::db-transport: {kind: route-transport, route: db}\n  tcptp::bare-transport: {kind: route-transport, route: bare}\n"
         "  tcptp::fresh-transport: {kind: route-transport, route: fresh}\n")
TFIELDS = {
    "plain": {}, "rule": {"tcpRule": "HostSNI(`a.example.com`) || HostSNI(`b`)"}, "sub": {"subdomain": "db2"},
    "subdot": {"subdomain": "db.other.com"}, "sub-dom": {"subdomain": "db3", "domain": "x.org"},
    "eps": {"ep1": " pg , pg2 ,"}, "eps-empty": {"ep1": ""}, "eps-one": {"drop": ("entryPoints",), "add": [("entryPoints", "web")]},
    "mws": {"middlewaresTcp": "a, ,b"}, "mws-absent": {"drop": ("middlewaresTcp",)}, "mws-empty": {"middlewaresTcp": "  "},
    "tls": {"useTls": "true"}, "tls-none": {"useTls": "true", "cert1": "__none__"}, "tls-le": {"useTls": "true", "cert1": " zerossl "},
    "tls-disabled": {"useTls": "true", "cert1": "__disabled__"}, "tls-none2": {"useTls": "true", "cert1": "none"},
    "tls-nocert": {"useTls": "true", "drop": ("certResolver",)}, "pt": {"tlsPassthrough": "true"},
    "pt-tls": {"tlsPassthrough": "true", "useTls": "true"},
    "be": {"backendsJsonTcp": json.dumps({"servers": [{"host": "10.0.0.20", "port": "5432"}, {"host": " h2 "}, {"host": ""}, 3]})},
    "be-prio": {"backendsJsonTcp": json.dumps({"servers": [{"host": "h", "port": 1}], "priority": "5"})},
    "be-prio0": {"backendsJsonTcp": json.dumps({"servers": [{"host": "h", "port": 1}], "priority": 0})},
    "be-empty": {"backendsJsonTcp": json.dumps({"servers": []})}, "be-bad": {"backendsJsonTcp": "{x"},
    "be-noip": {"ip1": "", "port1": "", "backendsJsonTcp": json.dumps({"servers": [{"host": "h", "port": "9"}]})},
    "be-http": {"backendsJsonHttp": json.dumps({"servers": [{"host": "x"}]}), "ip1": ""},
    "ref": {"add": [("serviceRef", "tshared")]}, "ref-missing": {"add": [("serviceRef", "nope")]},
    "ref-http": {"add": [("serviceRef", "web")]}, "ref-provider": {"add": [("serviceRef", "x@docker")]},
    "ref-btls": {"add": [("serviceRef", "tshared")], "tcpBackendTls": "true", "tcpBackendServerName": "bad name"},
    "ref-detach": {"add": [("detachServiceRef", "true")]},
    "noport": {"ip1": "h:5432", "port1": ""}, "noport-v6": {"ip1": "[::1]:53", "port1": ""}, "noport-bare6": {"ip1": "::1", "port1": ""},
    "noport-v6bad": {"ip1": "fe80::1:53", "port1": ""}, "noport-bad": {"ip1": "h", "port1": ""}, "noport-colon": {"ip1": "h:", "port1": ""},
    "noport-unicode": {"ip1": "h:\u0663", "port1": ""}, "noip": {"ip1": "", "port1": ""}, "ip-only1": {"drop": ("targetIp",), "add": [("targetIp", "h")]},
    "btls": {"tcpBackendTls": "true", "tcpBackendServerName": "db.local", "tcpInsecureSkipVerify": "true",
             "tcpPeerCertSans": "a.b\nspiffe://x/y\r\na.b\n\n  c.d  "},
    "btls-min": {"tcpBackendTls": "true"}, "btls-off": {"tcpBackendTls": "false"}, "btls-off-sni": {"tcpBackendTls": "false", "tcpBackendServerName": "bad name"},
    "btls-bad-sni": {"tcpBackendTls": "true", "tcpBackendServerName": "bad name"}, "btls-sni-long": {"tcpBackendTls": "true", "tcpBackendServerName": "a" * 300},
    "btls-sni-star": {"tcpBackendTls": "true", "tcpBackendServerName": "*"}, "btls-bad-san": {"tcpBackendTls": "true", "tcpPeerCertSans": "bad name"},
    "btls-bad-uri": {"tcpBackendTls": "true", "tcpPeerCertSans": "x: y"}, "btls-uri-long": {"tcpBackendTls": "true", "tcpPeerCertSans": "u:" + "a" * 2001},
    "btls-uri-2000": {"tcpBackendTls": "true", "tcpPeerCertSans": "u:" + "a" * 2000}, "btls-uri-scheme": {"tcpBackendTls": "true", "tcpPeerCertSans": "1u:x"},
    "btls-uri-unicode": {"tcpBackendTls": "true", "tcpPeerCertSans": "u:caf\u00e9"}, "btls-uri-nbsp": {"tcpBackendTls": "true", "tcpPeerCertSans": "u:a\u00a0b"},
    "btls-uri-1f": {"tcpBackendTls": "true", "tcpPeerCertSans": "u:a\x1fb"}, "btls-uri-colon": {"tcpBackendTls": "true", "tcpPeerCertSans": "u::"},
    "btls-san-sep": {"tcpBackendTls": "true", "tcpPeerCertSans": "a.b\x1cc.d\x0be.f\u2028g.h"},
    "btls-ciphers": {"tcpBackendTls": "true", "tcpStCipherSuites": "TLS_AES_128_GCM_SHA256 TLS_AES_128_GCM_SHA256,TLS_AES_256_GCM_SHA384",
                     "tcpStMinVersion": "VersionTLS12", "tcpStMaxVersion": " VersionTLS13 ", "tcpStCurvePreferences": "X25519,CurveP256"},
    "btls-cipher-bad": {"tcpBackendTls": "true", "tcpStCipherSuites": "nope"}, "btls-order": {"tcpBackendTls": "true", "tcpStMinVersion": "VersionTLS13", "tcpStMaxVersion": "VersionTLS12"},
    "btls-ver-bad": {"tcpBackendTls": "true", "tcpStMinVersion": "TLS1.2"}, "btls-max11": {"tcpBackendTls": "true", "tcpStMaxVersion": "VersionTLS11"},
    "btls-clear": {"tcpBackendTls": "true", "tcpStMinVersion": "", "tcpStCipherSuites": ""},
    "btls-off-ciphers": {"tcpBackendTls": "false", "tcpStCipherSuites": "nope"},
    "to": {"tcpDialTimeout": "10", "tcpDialKeepAlive": "30s", "tcpTerminationDelay": "-1"}, "to-neg": {"tcpTerminationDelay": "-5s"},
    "to-bad": {"tcpDialTimeout": "-1"}, "to-bad2": {"tcpDialKeepAlive": "5x"}, "to-empty": {"tcpDialTimeout": ""}, "to-mu": {"tcpDialTimeout": "500\u00b5s"},
    "to-big": {"tcpDialTimeout": "99999999999999999999"}, "to-unicode": {"tcpDialTimeout": "\u0663s"}, "to-lead0": {"tcpDialTimeout": "007"},
    "to-frac": {"tcpDialKeepAlive": "1.5h2m"}, "to-long": {"tcpDialTimeout": "x" * 100}, "to-neg-bad": {"tcpTerminationDelay": "-x"},
    "proxy1": {"tcpProxyProtocol": "1"}, "proxy2": {"tcpProxyProtocol": " 2 "}, "proxy-empty": {"tcpProxyProtocol": ""},
    "proxy-bad": {"tcpProxyProtocol": "3"}, "proxy-long": {"tcpProxyProtocol": "y" * 30}, "proxy-unicode": {"tcpProxyProtocol": "\u0662"},
    "pt-btls": {"tlsPassthrough": "true", "tcpBackendTls": "true"}, "pt-btls-off": {"tlsPassthrough": "true", "tcpBackendTls": "false", "tcpProxyProtocol": "2"},
    "all": {"tcpBackendTls": "true", "tcpBackendServerName": "x.local", "tcpDialTimeout": "3s", "tcpProxyProtocol": "2", "useTls": "true",
            "backendsJsonTcp": json.dumps({"servers": [{"host": "h", "port": "1"}]})},
    "order": {"tcpProxyProtocol": "9", "tcpDialTimeout": "bad", "tcpBackendTls": "true", "tcpBackendServerName": "bad name"},
    "order2": {"tcpProxyProtocol": "9", "tcpDialTimeout": "bad"},
    "cf-b": {"configFile": "b.yml"}, "cf-new": {"configFile": "newtcp"}, "agent": {"agent_id": "a1"},
}
TEDIT_ONLY = {"plain", "mws-absent", "tls", "tls-none", "pt", "btls", "btls-off", "btls-max11", "btls-clear", "to", "to-empty", "proxy-empty",
              "ref", "ref-detach", "be", "noport", "all", "cf-b", "mws", "proxy2", "btls-min"}
TCP_TREES = {"s": (files_for("single", TCP_T), "single"), "m": (files_for("multi", TCP_T, TCP_B), "multi"), "d": (files_for("dir", TCP_T, TCP_B), "dir")}
for lname, ledger in (("n", ""), ("l", TCP_L)):
    for tname, (tree, layout) in TCP_TREES.items():
        s = setting(ledger, layout)
        pre = "" if layout == "single" else "dynamic.yml::"
        for fname, over in TFIELDS.items():
            if tname != "s" and fname not in TEDIT_ONLY:
                continue
            over = dict(over)
            add, drop = over.pop("add", ()), over.pop("drop", ())
            tag = f"tcp-{lname}-{tname}-{fname}"
            save(f"{tag}-new", tree, s, tf("fresh", add=add, drop=drop, **over))
            for rid in ("db", "pt", "shared1", "ref", "bare"):
                if fname not in TEDIT_ONLY and rid not in ("db", "bare"):
                    continue
                save(f"{tag}-edit-{rid}", tree, s, tf(rid, pre + rid, add=add, drop=drop, **over))
            if fname in TEDIT_ONLY:
                save(f"{tag}-rn-db", tree, s, tf("db9", pre + "db", add=add, drop=drop, **over))
                save(f"{tag}-rn-bare", tree, s, tf("bare2", pre + "bare", add=add, drop=drop, **over))
                if tname != "s":
                    save(f"{tag}-mv-db", tree, s, tf("db", "dynamic.yml::db", add=add, drop=drop, **{**over, "configFile": "b.yml"}))
                    save(f"{tag}-mv-rn-db", tree, s, tf("db8", "dynamic.yml::db", add=add, drop=drop, **{**over, "configFile": "b.yml"}))
                    save(f"{tag}-mv-lan", tree, s, tf("lan", "b.yml::lan", add=add, drop=drop, **{**over, "configFile": "dynamic.yml"}))
                    save(f"{tag}-edit-lan", tree, s, tf("lan", "b.yml::lan", add=add, drop=drop, **{**over, "configFile": "b.yml"}))
        for taken in ("db", "dns", "web", "lan", "fresh"):
            save(f"tcp-{lname}-{tname}-taken-{taken}", tree, s, tf(taken))
            save(f"udp-{lname}-{tname}-taken-{taken}", tree, s, uf(taken))
UFIELDS = {
    "plain": {}, "ep": {"udpEntryPoint": " dns2 "}, "ep-empty": {"udpEntryPoint": " "}, "ep-absent": {"drop": ("udpEntryPoint",)},
    "be": {"backendsJsonUdp": json.dumps({"servers": [{"host": "10.0.0.54", "port": 53}, {"host": "h2"}]})},
    "be-empty": {"backendsJsonUdp": json.dumps({"servers": []})}, "be-noip": {"ip2": "", "backendsJsonUdp": json.dumps({"servers": [{"host": "h"}]})},
    "ref": {"add": [("serviceRef", "dns")]}, "ref-missing": {"add": [("serviceRef", "tshared")]}, "ref-provider": {"add": [("serviceRef", "d@docker")]},
    "noport": {"ip2": "h:53", "port2": ""}, "noport-bad": {"ip2": "h", "port2": ""}, "noip": {"ip2": "", "port2": ""},
    "noport-v6": {"ip2": "[fe80::1]:53", "port2": ""}, "only2": {"drop": ("targetIp", "targetPort"), "add": [("targetIp", "a"), ("targetIp", "b")]},
    "tcpfields": {"tcpBackendTls": "true", "tcpBackendServerName": "bad name", "tcpProxyProtocol": "9", "useTls": "true"},
    "hdr": {"headersPresetEnabled": "true"}, "cf-b": {"configFile": "b.yml"},
}
for lname, ledger in (("n", ""), ("l", TCP_L)):
    for tname, (tree, layout) in TCP_TREES.items():
        s = setting(ledger, layout)
        pre = "" if layout == "single" else "dynamic.yml::"
        for fname, over in UFIELDS.items():
            if tname != "s" and fname not in ("plain", "ep", "be", "ref", "cf-b"):
                continue
            over = dict(over)
            add, drop = over.pop("add", ()), over.pop("drop", ())
            tag = f"udp-{lname}-{tname}-{fname}"
            save(f"{tag}-new", tree, s, uf("fresh", add=add, drop=drop, **over))
            save(f"{tag}-edit-dns", tree, s, uf("dns", pre + "dns", add=add, drop=drop, **over))
            save(f"{tag}-rn-dns", tree, s, uf("dns9", pre + "dns", add=add, drop=drop, **over))
            if tname != "s":
                save(f"{tag}-mv-dns", tree, s, uf("dns", "dynamic.yml::dns", add=add, drop=drop, **{**over, "configFile": "b.yml"}))
                save(f"{tag}-mv-ulan", tree, s, uf("ulan", "b.yml::ulan", add=add, drop=drop, **{**over, "configFile": "dynamic.yml"}))
for tname, (tree, layout) in TCP_TREES.items():
    s = setting(TCP_L, layout)
    pre = "" if layout == "single" else "dynamic.yml::"
    save(f"xp-{tname}-tcp-of-http", tree, s, tf("web", pre + "web"))
    save(f"xp-{tname}-udp-of-tcp", tree, s, uf("db", pre + "db"))
    save(f"xp-{tname}-http-of-tcp", tree, s, edit_of(pre + "db"))
    save(f"xp-{tname}-http-of-udp", tree, s, edit_of(pre + "dns", name="dns"))
    save(f"xp-{tname}-tcp-of-udp-rn", tree, s, tf("dnsx", pre + "dns"))
    save(f"xp-{tname}-mobile-tcp", tree, s, mobile("mt", protocol="tcp"))
    save(f"xp-{tname}-mobile-udp", tree, s, mobile("mu", protocol="udp", targetIp="a:53"))
TCP_DOCS = {
    "flow-root": "tcp: {routers: {db: {rule: HostSNI(`*`), service: db, middlewares: [a]}}, services: {db: {loadBalancer: {servers: [{address: 'a:1'}]}}}}\n",
    "tcp-null": "tcp:\n", "tcp-str": "tcp: x\n", "routers-null": "tcp:\n  routers:\n", "services-list": "tcp:\n  routers: {}\n  services: [a]\n",
    "tps-null": "tcp:\n  serversTransports:\n", "tps-str": "tcp:\n  serversTransports: ''\n", "tps-list": "tcp:\n  serversTransports: [a]\n",
    "tp-str": "tcp:\n  serversTransports:\n    fresh-transport: x\n", "tp-empty": "tcp:\n  serversTransports:\n    fresh-transport: {}\n",
    "tp-tls-str": "tcp:\n  serversTransports:\n    fresh-transport: {tls: x, dialTimeout: 1s}\n",
    "tp-tls-files": "tcp:\n  serversTransports:\n    fresh-transport:\n      tls:\n        certificates: [{certFile: a, keyFile: b}]\n        serverName: old\n        rootCAs: ['/r']\n",
    "router-null": "tcp:\n  routers:\n    fresh:\n", "router-str": "tcp:\n  routers:\n    fresh: x\n",
    "mws-str": "tcp:\n  routers:\n    fresh: {rule: HostSNI(`f`), service: fresh-service, middlewares: 'a,b'}\n",
    "mws-map": "tcp:\n  routers:\n    fresh: {rule: HostSNI(`f`), service: fresh-service, middlewares: {a: 1}}\n",
    "mws-block": "tcp:\n  routers:\n    fresh:\n      rule: HostSNI(`f`)\n      service: fresh-service\n      middlewares:\n      - a\n      - \"b\"\n",
    "tls-str": "tcp:\n  routers:\n    fresh: {rule: HostSNI(`f`), service: fresh-service, tls: x}\n",
    "tls-opts": "tcp:\n  routers:\n    fresh:\n      rule: HostSNI(`f`)\n      service: fresh-service\n      tls:\n        options: \"strict\"\n        domains:\n        - main: a.com\n          sans: [b.com]\n        certResolver: old\n        passthrough: false\n",
    "svc-lb-null": "tcp:\n  services:\n    fresh-service:\n      loadBalancer:\n",
    "svc-servers-str": "tcp:\n  routers:\n    fresh: {rule: HostSNI(`f`), service: fresh-service}\n  services:\n    fresh-service: {loadBalancer: {servers: x, passHostHeader: true, serversTransport: fresh-transport}}\n",
    "svc-weighted": "tcp:\n  routers:\n    fresh: {rule: HostSNI(`f`), service: fresh-service}\n  services:\n    fresh-service: {weighted: {services: [{name: a}]}}\n",
    "svc-link-int": "tcp:\n  routers:\n    fresh: {rule: HostSNI(`f`), service: fresh-service}\n  services:\n    fresh-service: {loadBalancer: {servers: [{address: 'a:1'}], serversTransport: 5}}\n",
    "svc-link-other": ("tcp:\n  routers:\n    fresh: {rule: HostSNI(`f`), service: fresh-service}\n  services:\n"
                       "    fresh-service: {loadBalancer: {servers: [{address: 'a:1'}], serversTransport: oldtp}}\n"
                       "    other: {loadBalancer: {servers: [{address: 'a:2'}], serversTransport: sharedtp}}\n"
                       "  serversTransports:\n    oldtp: {dialTimeout: 1s}\n    sharedtp: {dialTimeout: 2s}\n"),
    "comments": "# top\ntcp:\n  routers:\n    fresh: {rule: HostSNI(`f`), service: fresh-service}  # c\n",
    "comments-http": "http:\n  routers:\n    w: {rule: Host(`w`), service: w}  # c\ntcp:\n  routers:\n    fresh: {rule: HostSNI(`f`), service: fresh-service}\n",
    "tpl": "tcp:\n  routers:\n    fresh: {rule: \"HostSNI(`{{ .H }}`)\", service: fresh-service}\n  services:\n    fresh-service: {loadBalancer: {servers: [{address: '{{ .A }}:1'}]}}\n",
    "udp-null": "udp:\n", "udp-routers-list": "udp:\n  routers: [a]\n",
    "udp-svc": "udp:\n  routers:\n    fresh: {entryPoints: [a, b], service: fresh-service}\n  services:\n    fresh-service: {loadBalancer: {servers: [{address: 'u:1', weight: 2}], serversTransport: ''}}\n",
    "udp-svc-str": "udp:\n  routers:\n    fresh: {entryPoints: [a], service: fresh-service}\n  services:\n    fresh-service: {loadBalancer: {servers: [x]}}\n",
    "provider": "tcp:\n  routers:\n    fresh: {rule: HostSNI(`f`), service: dock@docker, middlewares: [m]}\nudp:\n  routers:\n    fresh: {entryPoints: [d], service: udock@docker}\n",
    "provider-file": "tcp:\n  routers:\n    fresh: {rule: HostSNI(`f`), service: other@file}\nudp:\n  routers:\n    fresh: {entryPoints: [d], service: uo@file}\n",
}
TDOC_FORMS = {"new": {}, "btls": {"tcpBackendTls": "true", "tcpBackendServerName": "n.local"}, "btls-off": {"tcpBackendTls": "false"},
              "to": {"tcpDialTimeout": "2s"}, "to-clear": {"tcpDialTimeout": "", "tcpDialKeepAlive": "", "tcpTerminationDelay": ""},
              "tls": {"useTls": "true"}, "mws-absent": {"drop": ("middlewaresTcp",)}, "proxy": {"tcpProxyProtocol": "1"}, "detach": {"add": [("detachServiceRef", "true")]}}
for dname, text in TCP_DOCS.items():
    for lname, ledger in (("n", ""), ("l", TCP_L.replace("tcptp::bare-transport", "tcptp::oldtp"))):
        s = setting(ledger, "single")
        tree = files_for("single", text)
        for fname, over in TDOC_FORMS.items():
            over = dict(over)
            add, drop = over.pop("add", ()), over.pop("drop", ())
            save(f"tdoc-{dname}-{lname}-{fname}", tree, s, tf("fresh", "fresh" if fname != "new" else None, add=add, drop=drop, **over))
        save(f"tdoc-{dname}-{lname}-udp", tree, s, uf("fresh", "fresh"))
        save(f"tdoc-{dname}-{lname}-udp-new", tree, s, uf("fresh"))
        save(f"tdoc-{dname}-{lname}-udp-be", tree, s, uf("fresh", "fresh", backendsJsonUdp=json.dumps({"servers": [{"host": "z", "port": 1}]})))
        save(f"tdoc-{dname}-{lname}-udp-detach", tree, s, uf("fresh", "fresh", add=[("detachServiceRef", "true")]))
TSTEPS = {
    "tp": [tf("ct", tcpBackendTls="true", tcpBackendServerName="a.local", tcpStMinVersion="VersionTLS12"),
           tf("ct", "ct", tcpBackendTls="true", tcpBackendServerName="b.local"), tf("ct", "ct", tcpBackendTls="true", tcpStMaxVersion="VersionTLS11"),
           tf("ct", "ct", tcpBackendTls="false"), tf("ct", "ct", tcpProxyProtocol="2"), tf("ct", "ct", tcpProxyProtocol=""),
           tf("ct", "ct", tcpDialTimeout="5s", tcpTerminationDelay="-1"), tf("ct2", "ct", tcpDialTimeout=""), tf("ct2", "ct2", useTls="true", tlsPassthrough="true"),
           tf("ct2", "ct2", add=[("serviceRef", "tshared")]), tf("ct2", "ct2", tcpBackendTls="true")],
    "mws": [tf("cm", middlewaresTcp="a,b", useTls="true"), tf("cm", "cm", drop=("middlewaresTcp",)), tf("cm2", "cm", drop=("middlewaresTcp",), useTls="true"),
            tf("cm2", "cm2", middlewaresTcp="")],
    "udp": [uf("cu"), uf("cu", "cu", udpEntryPoint="dns"), uf("cu2", "cu", backendsJsonUdp=json.dumps({"servers": [{"host": "h", "port": 1}]})),
            uf("cu2", "cu2", add=[("serviceRef", "dns")])],
}
for cname, steps in TSTEPS.items():
    for layout in ("single", "multi"):
        fix = steps
        if layout == "multi":
            fix = []
            for st in steps:
                st = [(k, ("dynamic.yml::" + v) if k == "originalId" and v else v) for k, v in st]
                st = [(k, "dynamic.yml" if k == "configFile" else v) for k, v in st]
                fix.append(st)
        chain(f"tchain-{cname}-{layout}", files_for(layout, TCP_T, TCP_B if layout == "multi" else None), layout, fix, extra=TCP_L)
T_DIS = ("disabled_routes:\n  tdb: {protocol: tcp, router: {rule: HostSNI(`d`), service: tdb, middlewares: [m1], "
         "tls: {certResolver: le, domains: [{main: d.com}], options: o}}, service: {loadBalancer: {servers: [{address: 'a:1'}], "
         "serversTransport: tdb-transport}}, configFile: '', serviceConfigFile: ''}\n"
         "  udns: {protocol: udp, router: {entryPoints: [dns], service: udns}, service: {loadBalancer: {servers: [{address: 'u:53'}]}}}\n"
         "  b.yml::tdb: {protocol: tcp, router: {rule: HostSNI(`e`), service: tdb}, configFile: b.yml}\n"
         "  dynamic.yml::tdb: {protocol: tcp, router: {rule: HostSNI(`e`), service: tdb, tls: {passthrough: true}}, service: {loadBalancer: {servers: [{address: 'x:1'}]}}, configFile: dynamic.yml}\n"
         "  dynamic.yml::udns: {protocol: udp, router: {entryPoints: [d], service: udns}, configFile: dynamic.yml}\n"
         "managed_middlewares:\n  tcptp::tdb-transport: {kind: route-transport, route: tdb}\n")
T_DIS_TREE = {"single": files_for("single", BASE_T), "multi": files_for("multi", BASE_T, TCP_B)}
for layout, tree in T_DIS_TREE.items():
    s = setting(T_DIS, layout)
    pre = "" if layout == "single" else "dynamic.yml::"
    for ename, over in (("plain", {}), ("rn", {"name": "tdb2"}), ("btls", {"tcpBackendTls": "true", "tcpBackendServerName": "z.local"}),
                        ("mws-absent", {"drop": ("middlewaresTcp",)}), ("tls", {"useTls": "true"}), ("pt", {"tlsPassthrough": "true"}),
                        ("ref", {"add": [("serviceRef", "tshared")]}), ("to", {"tcpDialTimeout": "9s"}), ("cf-b", {"configFile": "b.yml"})):
        over = dict(over)
        add, drop = over.pop("add", ()), over.pop("drop", ())
        name = over.pop("name", "tdb")
        save(f"tdis-{layout}-{ename}", tree, s, tf(name, pre + "tdb", add=add, drop=drop, **over))
        uname = "udns2" if ename == "rn" else "udns"
        if ename in ("plain", "rn", "ref", "cf-b"):
            uo = {"add": [("serviceRef", "udns")]} if ename == "ref" else ({"configFile": "b.yml"} if ename == "cf-b" else {})
            save(f"udis-{layout}-{ename}", tree, s, uf(uname, pre + "udns", **uo))
    save(f"tdis-{layout}-as-http", tree, s, edit_of(pre + "tdb", name="tdb"))
    save(f"tdis-{layout}-taken", tree, s, tf("tdb"))
    save(f"udis-{layout}-taken", tree, s, uf("udns"))
for layout in ("single", "multi", "dir"):
    s = setting(CL_DIS, layout)
    tree = files_for(layout, TCP_T, TCP_B)
    for cname, clone, cfile in (("db", "db", ""), ("db-file", "dynamic.yml::db", ""), ("lan", "lan", "b.yml"), ("dis", "tsrc", ""),
                                ("dis-http", "dsrc", ""), ("missing", "nope", ""), ("http-src", "web", ""), ("pt", "pt", "")):
        for tls in ("true", "false"):
            save(f"tcl-{layout}-{cname}-{tls}", tree, s, tf("fresh", cloneOf=clone, cloneOfFile=cfile, useTls=tls))
        save(f"ucl-{layout}-{cname}", tree, s, uf("fresh", cloneOf=clone, cloneOfFile=cfile))
    save(f"tcl-{layout}-edit", tree, s, tf("db", ("dynamic.yml::" if layout != "single" else "") + "db", cloneOf="pt", useTls="true"))
AG_TL = ("managed_middlewares:\n  agent_a1::tcptp::db-transport: {kind: route-transport, route: db}\n  tcptp::db-transport: {kind: route-transport}\n"
         "  agent_a1::tcptp::fresh-transport: {kind: route-transport}\n")
AG_TCP = {
    "new": tf("fresh", agent_id="a1"), "new-b": tf("fresh", agent_id="a1", configFile="b.yml"), "new-btls": tf("fresh", agent_id="a1", tcpBackendTls="true"),
    "new-taken": tf("db", agent_id="a1"), "edit": tf("db", "dynamic.yml::db", agent_id="a1"),
    "edit-btls": tf("db", "dynamic.yml::db", agent_id="a1", tcpBackendTls="true", tcpBackendServerName="a.local", useTls="true"),
    "edit-to": tf("db", "dynamic.yml::db", agent_id="a1", tcpDialTimeout="4s"), "edit-off": tf("db", "dynamic.yml::db", agent_id="a1", tcpBackendTls="false"),
    "edit-rn": tf("db2", "dynamic.yml::db", agent_id="a1", tcpProxyProtocol="1"), "move": tf("db", "dynamic.yml::db", agent_id="a1", configFile="b.yml"),
    "move-late": tf("db", "dynamic.yml::db", agent_id="a1", configFile="b.yml", tcpDialTimeout="bad"),
    "move-pt-btls": tf("db", "dynamic.yml::db", agent_id="a1", configFile="b.yml", tlsPassthrough="true", tcpBackendTls="true"),
    "edit-ref": tf("db", "dynamic.yml::db", agent_id="a1", add=[("serviceRef", "db")]), "clone": tf("fresh", agent_id="a1", cloneOf="db", useTls="true"),
    "udp-new": uf("fresh", agent_id="a1"), "udp-taken-tcp": uf("db", agent_id="a1"), "udp-ref": uf("fresh", agent_id="a1", add=[("serviceRef", "nope")]),
    "unknown": tf("fresh", agent_id="zz", tcpBackendTls="true"), "unknown-udp": uf("fresh", agent_id="zz"), "git": tf("fresh", agent_id="a2"),
}
for lname, extra in (("plain", ""), ("ledger", AG_TL)):
    s = setting(extra, "single")
    for ename, fields in AG_TCP.items():
        for scname in ("ok", "get-three-protos"):
            save(f"agt-{lname}-{scname}-{ename}", AG_TREE, s, fields, script=AGENT_SCRIPTS[scname])
for scname in ("get-500", "post-500", "get-null-block"):
    for ename in ("new", "edit-btls", "move", "udp-new"):
        save(f"agtsc-{scname}-{ename}", AG_TREE, TS0, AG_TCP[ename], script=AGENT_SCRIPTS[scname])
for v in FIXTURES:
    text = (ROOT / "contract" / "upgrade" / "fixtures" / v / "config" / "dynamic.yml").read_text()
    try:
        data = cfg_mod.yaml_safe.load(text) or {}
        tcp_names = [str(k) for k in ((data.get("tcp") or {}).get("routers") or {})]
        udp_names = [str(k) for k in ((data.get("udp") or {}).get("routers") or {})]
    except Exception:
        tcp_names, udp_names = [], []
    for layout in ("single", "multi"):
        tree = files_for(layout, text, TCP_B if layout != "single" else None)
        s = setting("", layout)
        pre = "dynamic.yml::" if layout != "single" else ""
        save(f"tfx-{v}-{layout}-new", tree, s, tf("newtcp"))
        save(f"tfx-{v}-{layout}-new-udp", tree, s, uf("newudp"))
        for n in tcp_names[:3]:
            save(f"tfx-{v}-{layout}-edit-{n}", tree, s, tf(n, pre + n))
            save(f"tfx-{v}-{layout}-btls-{n}", tree, s, tf(n, pre + n, tcpBackendTls="true", useTls="true", tcpDialTimeout="7s"))
            save(f"tfx-{v}-{layout}-rn-{n}", tree, s, tf(n + "-x", pre + n, drop=("middlewaresTcp",)))
        for n in udp_names[:2]:
            save(f"ufx-{v}-{layout}-edit-{n}", tree, s, uf(n, pre + n))
            save(f"ufx-{v}-{layout}-rn-{n}", tree, s, uf(n + "-x", pre + n, udpEntryPoint="u"))
TWINS[0] = False
THFIELDS = ["tcpRule", "middlewaresTcp", "tcpBackendServerName", "tcpPeerCertSans", "udpEntryPoint", "tcpDialTimeout", "tcpProxyProtocol",
            "tcpStCipherSuites", "subdomain", "targetIp", "backend"]
for hi, hv in enumerate(HOSTILE):
    for field in THFIELDS:
        over = {"tcpBackendTls": "true"} if field.startswith(("tcpBackend", "tcpPeer", "tcpSt")) else {}
        proto = "udp" if field == "udpEntryPoint" else "tcp"
        if field == "backend":
            over["backendsJsonTcp"] = json.dumps({"servers": [{"host": hv, "port": "80"}]})
        elif field == "targetIp":
            over["ip1"] = hv
        else:
            over[field] = hv
        save(f"thx-{hi}-{field}", files_for("single", TCP_T), TS0, pf(proto, "fresh", **over))
        if field in ("tcpRule", "middlewaresTcp", "tcpPeerCertSans"):
            save(f"thx-{hi}-{field}-edit", files_for("single", TCP_T), TS0, pf(proto, "db", "db", **over))
TWINS[0] = True


problems = [p for p in harness.mark(cases, HERE, "views-save", "--draft" in sys.argv)
            if not (p.endswith("500 not listed") and re.search(r", '(mp-)?(agsc-post-|agtsc-post-|agsc-get-list-|agtsc-get-list-)", p))]
for c in cases:
    c["sent_any_order"] = False
if problems:
    shutil.rmtree(TMP, ignore_errors=True)
    sys.exit("\n".join(problems[:20]))

meta_settings = {}
for k, v in SETTINGS.items():
    meta_settings[k] = {"yaml": v["yaml"].replace(C, "<CFG>"), "env": {ek: ev.replace(C, "<CFG>") for ek, ev in v["env"].items()}}
meta = {"dns": {}, "new_password": "", "env": {"BACKUP_DIR": "<CFG>/backups"}, "now": NOW,
        "secret_key": os.environ["SECRET_KEY"], "otp_key": OTP_KEY, "settings": meta_settings, "inactivity_minutes": 30,
        "trusted_proxies": os.environ["TRUSTED_PROXIES"]}
blob = json.dumps({"meta": meta, "cases": cases}, sort_keys=True, ensure_ascii=False, indent=0).encode() + b"\n"
blob = blob.replace(str(TMP).encode(), b"<TMP>")
target = HERE / "views-save.json.gz"
shutil.rmtree(TMP, ignore_errors=True)
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.name} is out of date")
    print(f"{target.name}: {len(cases)} cases, up to date")
else:
    target.write_bytes(gzip.compress(blob, mtime=0))
    print(f"wrote {len(cases)} cases to {target.name}")
