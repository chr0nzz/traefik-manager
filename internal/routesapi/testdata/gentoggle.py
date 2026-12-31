import base64
import gzip
import json
import os
import re
import shutil
import sys
from pathlib import Path
from urllib.parse import parse_qsl, quote

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
os.environ["TM_VIEWS_PREFIX"] = "tm-routestoggle-"
os.environ["TM_VIEWS_SECRET_KEY"] = "routestoggle-corpus-secret-key-0123456789"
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
    if caller != "fetch" or method != "POST" or ctype != "application/x-www-form-urlencoded" or not path.startswith("/delete/"):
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


def run_one(name, tree, setting_name, caller, method, path, body, ctype=None, script=None):
    TREE[:] = list(tree)
    OUTBOUND["script"] = script or {}
    OUTBOUND["sent"] = []
    try:
        c = run(setting_name, caller, (name, method, path, body, ctype))
        harness.tag_session(c)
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


def toggle_body(enable, **kw):
    d = {"enable": enable}
    d.update(kw)
    return json.dumps(d)


def chain(name, tree, layout, rids, extra="", script=None, agent_id=None):
    s = setting(extra, layout)
    for rid in rids:
        kw = {"agent_id": agent_id} if agent_id else {}
        c, after, manager = run_case(f"{name}-off-{rid}", tree, s, "session", "POST", tpath(rid), toggle_body(False, **kw),
                                     harness.J, script)
        run_case(f"{name}-del-{rid}", tree, s, "fetch", "POST", dpath(rid.split("::")[-1]),
                 "configFile=" + quote(rid.split("::")[0]) + ("&agent_id=" + agent_id if agent_id else "") if "::" in rid else
                 ("agent_id=" + agent_id if agent_id else ""), "application/x-www-form-urlencoded", script)
        if c["status"] != 200 or manager is None:
            continue
        s2 = setting(None, layout, full=manager)
        tree2 = tree_from(after, layout) if not agent_id else tree
        run_case(f"{name}-on-{rid}", tree2, s2, "session", "POST", tpath(rid), toggle_body(True, **kw), harness.J, script)
        run_case(f"{name}-deloff-{rid}", tree2, s2, "fetch", "POST", dpath(rid.split("::")[-1]),
                 ("agent_id=" + agent_id) if agent_id else "", "application/x-www-form-urlencoded", script)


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
for v in FIXTURES:
    text = (ROOT / "contract" / "upgrade" / "fixtures" / v / "config" / "dynamic.yml").read_text()
    names = router_names(text)[:5]
    for layout in ("single", "multi", "dir"):
        ids = names + ([f"dynamic.yml::{names[0]}"] if names and layout != "single" else [])
        chain(f"fx-{v}-{layout}", files_for(layout, text, OTHER_B if layout != "single" else None), layout, ids)

for sname, text in shapes.CONFIGS.items():
    if sname == "template-literal":
        continue
    names = router_names(text)[:4]
    chain(f"shape-{sname}", files_for("single", text), "single", names)
    chain(f"shape-{sname}-multi", files_for("multi", text, OTHER_B), "multi", names[:2])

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
for sname, (text, other) in SHAPES.items():
    names = router_names(text) or ["web"]
    for layout in (("single", "multi", "dir") if other is not None else ("single", "dir")):
        ids = names[:8]
        chain(f"sh-{sname}-{layout}", files_for(layout, text, other), layout, ids)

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
DIS_PROTECT = ("disabled_routes:\n  other:\n    protocol: http\n    router: {service: other-service}\n"
               "    service: {loadBalancer: {serversTransport: app1-service-transport}}\n    configFile: dynamic.yml\n"
               "  t-other:\n    protocol: tcp\n    router: {service: x}\n    service: {loadBalancer: {serversTransport: ttp}}\n"
               "  user: {protocol: http, router: {service: app1-service}, service: {}}\n"
               "  h-ttp: {protocol: http, router: {service: y}, service: {loadBalancer: {serversTransport: ttp}}}\n")
for tp2 in ("app2-service-transport", "custom-tp", "app1-service-transport"):
    for ttp2 in ("ttp", "other"):
        text = OWNED.replace("{tp2}", tp2).replace("{ttp2}", ttp2)
        for lname, ledger in LEDGERS.items():
            for dname, dis in (("", ""), ("-dis", DIS_PROTECT)):
                if dis and lname not in ("tp", "tcp", "children"):
                    continue
                s = setting(ledger + dis, "single")
                tag = f"own-{tp2}-{ttp2}-{lname}{dname}"
                for rid in ("app1", "app2", "db", "db2", "user"):
                    run_case(f"{tag}-del-{rid}", files_for("single", text), s, "fetch", "POST", dpath(rid), "",
                             "application/x-www-form-urlencoded")
                run_case(f"{tag}-off-app1", files_for("single", text), s, "session", "POST", tpath("app1"), toggle_body(False), harness.J)
                if lname == "agent-keys":
                    run_case(f"{tag}-del-agentid", files_for("single", text), s, "fetch", "POST", dpath("app1"), "agent_id=zz",
                             "application/x-www-form-urlencoded")

BASE_T = ("http:\n  routers:\n    web: {rule: Host(`w`), service: web}\n  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n")
SNAPS = {
    "plain": "  web: {protocol: http, router: {rule: Host(`x`), service: back}, service: {loadBalancer: {servers: [{url: 'http://x'}]}}, configFile: '', serviceConfigFile: ''}\n",
    "nocf": "  web: {protocol: http, router: {rule: Host(`x`), service: back}, service: {loadBalancer: {servers: []}}}\n",
    "cf-b": "  b.yml::web2: {protocol: http, router: {rule: Host(`x`)}, service: {loadBalancer: {servers: []}}, configFile: b.yml, serviceConfigFile: b.yml}\n",
    "svc-elsewhere": "  web3: {protocol: http, router: {rule: Host(`x`), service: s3}, service: {loadBalancer: {servers: []}}, configFile: dynamic.yml, serviceConfigFile: b.yml}\n",
    "svc-exists": "  web4: {protocol: http, router: {rule: Host(`x`), service: web}, service: {loadBalancer: {servers: [{url: 'http://new'}]}}, configFile: dynamic.yml}\n",
    "fallback": "  web5: {protocol: http, router: {rule: Host(`x`), service: s5}, service: {loadBalancer: {servers: []}}, configFile: nope, serviceConfigFile: nope}\n",
    "fallback-yaml": "  web6: {protocol: tcp, router: {rule: HostSNI(`*`), service: s6}, service: {loadBalancer: {servers: []}}, configFile: new.yaml}\n",
    "traversal": "  web7: {protocol: http, router: {rule: Host(`x`)}, service: {}, configFile: ../manager.yml}\n",
    "abs": "  web8: {protocol: http, router: {rule: Host(`x`)}, service: {}, configFile: /etc/passwd}\n",
    "router-exists": "  web: {protocol: http, router: {rule: Host(`x`), service: web}, service: {}, configFile: dynamic.yml}\n",
    "empty-svc": "  web9: {protocol: udp, router: {entryPoints: [dns], service: d9}, service: '', configFile: dynamic.yml}\n",
    "str-svc": "  web10: {protocol: http, router: {rule: Host(`x`), service: s10}, service: text, configFile: dynamic.yml}\n",
    "null-router": "  web11: {protocol: http, router: null, service: {}}\n",
    "not-map": "  web12: just-text\n",
    "proto-odd": "  web13: {protocol: weird, router: {rule: Host(`x`)}, service: {a: 1}}\n",
    "proto-num": "  web14: {protocol: 5, router: {rule: Host(`x`)}}\n",
    "cf-num": "  web15: {protocol: http, router: {rule: Host(`x`)}, configFile: 5}\n",
    "svc-cf-empty": "  web18: {protocol: http, router: {rule: Host(`x`), service: s18}, service: {loadBalancer: {servers: []}}, configFile: b.yml, serviceConfigFile: ''}\n",
    "values": "  web16: {protocol: http, router: {rule: \"Host(`x`)\", priority: 0x1F, y: 1.50, list: [a, {b: c}], n: null, t: true}, service: {loadBalancer: {servers: [{url: 'http://x', weight: 2}]}}}\n",
    "dated": "  web17: {protocol: http, router: {rule: Host(`x`), when: 2024-01-02}}\n",
    "agent-snap": "  agent_a1::web: {protocol: http, router: {rule: Host(`x`)}, configFile: dynamic.yml}\n",
}
OTHER_E = "http:\n  routers:\n    keep: {rule: Host(`k`), service: s3}\n"
for sname, snap in SNAPS.items():
    rid = re.match(r"\s*([^:]+(?:::[^:]+)?):", snap).group(1)
    for layout in ("single", "multi", "dir"):
        s = setting("disabled_routes:\n" + snap, layout)
        tree = files_for(layout, BASE_T, OTHER_E if layout != "single" else None)
        run_case(f"snap-{sname}-on-{layout}", tree, s, "session", "POST", tpath(rid), toggle_body(True), harness.J)
        run_case(f"snap-{sname}-off-{layout}", tree, s, "session", "POST", tpath(rid), toggle_body(False), harness.J)
        run_case(f"snap-{sname}-del-{layout}", tree, s, "fetch", "POST", dpath(rid.split("::")[-1]), "",
                 "application/x-www-form-urlencoded")
        run_case(f"snap-{sname}-delfull-{layout}", tree, s, "fetch", "POST", dpath(rid), "", "application/x-www-form-urlencoded")

ts = setting("", "single")
tm = setting("", "multi")
TREE_S = files_for("single", BASE_T)
TREE_M = files_for("multi", BASE_T, OTHER_B)
BODIES = {
    "none": (None, None), "empty": ("", harness.J), "ws": ("  ", harness.J), "null": ("null", harness.J),
    "list": ("[1]", harness.J), "empty-list": ("[]", harness.J), "str": ('"x"', harness.J), "invalid": ("{x", harness.J),
    "enable-str": (json.dumps({"enable": "yes"}), harness.J), "enable-zero": (json.dumps({"enable": 0}), harness.J),
    "enable-null": (json.dumps({"enable": None}), harness.J), "enable-empty": (json.dumps({"enable": ""}), harness.J),
    "enable-list": (json.dumps({"enable": []}), harness.J), "enable-big": ('{"enable": 100000000000000000000000}', harness.J),
    "agent-empty": (toggle_body(False, agent_id=""), harness.J), "agent-space": (toggle_body(False, agent_id="  "), harness.J),
    "agent-int": (toggle_body(False, agent_id=5), harness.J), "agent-null": (toggle_body(False, agent_id=None), harness.J),
    "agent-unknown": (toggle_body(False, agent_id="zz"), harness.J), "server": (json.dumps({"enable": False, "server": "a1"}), harness.J),
    "server-empty": (json.dumps({"enable": False, "server": ""}), harness.J),
    "form": ("enable=false", "application/x-www-form-urlencoded"), "text": (toggle_body(False), "text/plain"),
    "nan": ('{"enable": NaN}', harness.J), "dup": ('{"enable": true, "enable": false}', harness.J),
    "bom": ("\ufeff" + toggle_body(False), harness.J), "trailing": (toggle_body(False) + " x", harness.J),
}
for bname, (body, ctype) in BODIES.items():
    run_case(f"body-{bname}", TREE_S, ts, "session", "POST", tpath("web"), body, ctype)
for p in ("/api/routes/web/toggle?agent_id=a1", "/api/routes/web/toggle?server=x", "/api/routes/web/toggle?x=1",
          "/api/routes//toggle", "/api/routes/web//toggle", "/api/routes/a%2Fb/toggle", "/api/routes/dynamic.yml::web/toggle",
          "/api/routes/b.yml::web/toggle", "/api/routes/nope::web/toggle", "/api/routes/..%2Fmanager.yml::web/toggle",
          "/api/routes/::web/toggle", "/api/routes/x/raw/toggle", "/de/api/routes/web/toggle"):
    for lname, (tr, st) in (("s", (TREE_S, ts)), ("m", (TREE_M, tm))):
        run_case(f"path-{lname}", tr, st, "session", "POST", p, toggle_body(False), harness.J)
for caller in ("session", "key", "anon", "badkey", "session-nocsrf", "german", "proxied"):
    run_case("callers-toggle", TREE_S, ts, caller, "POST", tpath("web"), toggle_body(False), harness.J)
for caller in ("fetch", "fetch-key", "anon", "fetch-nocsrf", "fetch-german", "session"):
    run_case("callers-delete", TREE_S, ts, caller, "POST", dpath("web"), "", "application/x-www-form-urlencoded")
DEL_BODIES = {
    "cf": ("configFile=dynamic.yml", None), "cf-b": ("configFile=b.yml", None), "cf-nope": ("configFile=nope", None),
    "cf-space": ("configFile=+dynamic.yml+", None), "cf-trav": ("configFile=..%2Fmanager.yml", None), "cf-empty": ("configFile=", None),
    "agent-unknown": ("agent_id=zz", None), "agent-space": ("agent_id=+", None), "csrf": ("csrf_token=" + CSRF, None),
    "semicolon": ("configFile=a;b", None), "badpct": ("configFile=%zz", None), "dupkeys": ("configFile=b.yml&configFile=dynamic.yml", None),
    "json": (json.dumps({"agent_id": "a1"}), harness.J), "json-plain": (json.dumps({"x": 1}), harness.J),
    "text": ("hello", "text/plain"), "none": (None, None), "multipart": ("--b\r\nContent-Disposition: form-data; name=\"x\"\r\n\r\n1\r\n--b--\r\n", "multipart/form-data; boundary=b"),
    "latin": ("configFile=%E9", None),
}
for bname, (body, ctype) in DEL_BODIES.items():
    for lname, (tr, st) in (("s", (TREE_S, ts)), ("m", (TREE_M, tm))):
        run_case(f"delbody-{bname}-{lname}", tr, st, "fetch", "POST", dpath("web"), body,
                 ctype or ("application/x-www-form-urlencoded" if body is not None else None))
for p in ("/delete/web?agent_id=a1", "/delete/web?server=x", "/delete/nope", "/delete/dynamic.yml::web", "/delete/b.yml::lan",
          "/delete/a%2Fb", "/de/delete/web", "/delete/%20web"):
    for lname, (tr, st) in (("s", (TREE_S, ts)), ("m", (TREE_M, tm))):
        run_case(f"delpath-{lname}", tr, st, "fetch", "POST", p, "", "application/x-www-form-urlencoded")
for sname, extra in (("git", "git_backup_enabled: true\ngit_backup_auto_push: true\ngit_backup_repo: https://git.example.test/r.git\n"),
                     ("git-manual", "git_backup_enabled: true\ngit_backup_auto_push: false\n"),
                     ("unreadable", "x: [\n"), ("keep1", "backup_keep_count: 1\n"), ("ledger-list", "managed_middlewares: [a]\n"),
                     ("disabled-list", "disabled_routes: [a]\n"), ("disabled-null", "disabled_routes: null\n"),
                     ("ledger-null", "managed_middlewares: null\n")):
    s = setting(extra, "single")
    tree = TREE_S + ([{"path": f"backups/dynamic.yml.2025010{i}_000000.bak", "file": f"old{i}"} for i in range(1, 4)] if sname == "keep1" else [])
    run_case(f"set-{sname}-off", tree, s, "session", "POST", tpath("web"), toggle_body(False), harness.J)
    run_case(f"set-{sname}-del", tree, s, "fetch", "POST", dpath("web"), "", "application/x-www-form-urlencoded")
FS = [("readonly-file", TREE_S + [{"path": "dynamic.yml", "mode": 0o444}]),
      ("readonly-dir", [{"path": "tree/dynamic.yml", "file": BASE_T}, {"path": "tree", "mode": 0o555}]),
      ("backups-file", TREE_S + [{"path": "backups", "file": "x"}]),
      ("is-dir", [{"path": "dynamic.yml", "dir": True}]), ("missing", [])]
for fname, tree in FS:
    lay = "dir" if fname == "readonly-dir" else "single"
    s = setting("", lay)
    run_case(f"fs-{fname}-off", tree, s, "session", "POST", tpath("web"), toggle_body(False), harness.J)
    run_case(f"fs-{fname}-del", tree, s, "fetch", "POST", dpath("web"), "", "application/x-www-form-urlencoded")
    s2 = setting("disabled_routes:\n" + SNAPS["plain"], lay)
    run_case(f"fs-{fname}-on", tree, s2, "session", "POST", tpath("web"), toggle_body(True), harness.J)

ODD_NAMES = {"q-space": "? x", "q": "?x", "colon": ":x", "nel": "a\x85b", "q-end": "x?", "colon-mid": "a :b", "hash": "#x",
             "dash": "- x", "bang": "!x", "amp": "&x", "ls": "a\u2028b", "plain": "okname"}
for oname, rname in ODD_NAMES.items():
    text = ("http:\n  routers:\n    " + json.dumps(rname) + ": {rule: Host(`o`), service: osvc}\n"
            "  services:\n    osvc: {loadBalancer: {servers: [{url: 'http://o'}]}}\n")
    s = setting("", "single")
    run_case(f"oddname-{oname}-del", files_for("single", text), s, "fetch", "POST", dpath(rname), "", "application/x-www-form-urlencoded")

AG_DYN = ("http:\n  routers:\n    web: {rule: Host(`w`), service: web}\n    api: {rule: Host(`a`), service: shared}\n"
          "  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n    shared: {loadBalancer: {servers: [{url: 'http://s'}]}}\n"
          "tcp:\n  routers:\n    db: {rule: HostSNI(`*`), service: db}\n  services:\n    db: {loadBalancer: {servers: [{address: 'a:1'}]}}\n")
AG_B = "http:\n  routers:\n    lan: {rule: Host(`l`), service: shared}\n"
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
}
AG_SNAP = ("disabled_routes:\n  agent_a1::web: {protocol: http, router: {rule: Host(`w`), service: web}, service: {loadBalancer: {servers: [{url: 'http://w'}]}}, configFile: dynamic.yml}\n"
           "  agent_a1::gone: {protocol: tcp, router: {rule: HostSNI(`*`), service: g}, service: {}, configFile: new.yml}\n"
           "  agent_a1::dynamic.yml::api: {protocol: http, router: {rule: Host(`a`), service: shared}, service: {loadBalancer: {servers: []}}}\n"
           "  web: {protocol: http, router: {rule: Host(`h`), service: web}, service: {}}\n"
           "  agent_zz::lan: {protocol: http, router: {rule: Host(`z`), service: z}, service: {}}\n")
for scname, script in AGENT_SCRIPTS.items():
    for dname, dis in (("", ""), ("-snap", AG_SNAP)):
        s = setting(dis, "single")
        tree = TREE_S + [{"path": "agents.yml", "file": AGENTS_YML}]
        for rid in ("web", "api", "db", "dynamic.yml::api", "nope", "gone", "b.yml::lan", "lan"):
            run_case(f"ag-{scname}{dname}-off-{rid}", tree, s, "session", "POST", tpath(rid), toggle_body(False, agent_id="a1"), harness.J, script)
            run_case(f"ag-{scname}{dname}-on-{rid}", tree, s, "session", "POST", tpath(rid), toggle_body(True, agent_id="a1"), harness.J, script)
            cf = "&configFile=dynamic.yml" if rid == "api" else ""
            run_case(f"ag-{scname}{dname}-del-{rid}", tree, s, "fetch", "POST", dpath(rid), "agent_id=a1" + cf,
                     "application/x-www-form-urlencoded", script)
        for q in ("a1", "%20a1%20", "nope", "a2", ""):
            run_case(f"ag-{scname}{dname}-names-{q}", tree, s, "session", "GET", "/api/manager/router-names?server=" + q, None, None, script)
s = setting("", "single")
for aname, agents in (("git", AGENTS_YML), ("legacy", None), ("broken", "agents: [\n"), ("enc", "agents:\n- {id: a1, name: e, url: 'http://agent.test:9000', api_key: gAAAAABnotreal==}\n"),
                      ("badurl", "agents:\n- {id: a1, name: e, url: 'ftp://agent.test', api_key: k}\n"),
                      ("intid", "agents:\n- {id: 1, name: e, url: 'http://agent.test:9000', api_key: k}\n")):
    tree = TREE_S + ([{"path": "agents.yml", "file": agents}] if agents else [])
    st = s if aname != "legacy" else setting("agents:\n- {id: a1, name: e, url: 'http://agent.test:9000', api_key: k}\n", "single")
    aid = "a2" if aname == "git" else "a1"
    if aname != "broken":
        run_case(f"agx-{aname}-off", tree, st, "session", "POST", tpath("web"), toggle_body(False, agent_id=aid), harness.J, AGENT_SCRIPTS["ok"])
        run_case(f"agx-{aname}-del", tree, st, "fetch", "POST", dpath("web"), "agent_id=" + aid, "application/x-www-form-urlencoded", AGENT_SCRIPTS["ok"])
    run_case(f"agx-{aname}-names", tree, st, "session", "GET", "/api/manager/router-names?server=" + aid, None, None, AGENT_SCRIPTS["ok"])

TOK = CSRF
B1 = "b"
FF_B = "----geckoformboundary4c1f2e9a8b7d6c5e4f3a2b1c0d9e8f7a"
CURL_B = "------------------------d74496d66958873e"
PAD = part("p", "", B1)
MP_ODD = {
    "browser": ("fetch-nocsrf", multipart([("csrf_token", TOK)]), MP_CT),
    "browser-cf": ("fetch-nocsrf", multipart([("csrf_token", TOK), ("configFile", "dynamic.yml")]), MP_CT),
    "browser-cf-other": ("fetch-nocsrf", multipart([("csrf_token", TOK), ("configFile", "b.yml")]), MP_CT),
    "browser-cf-missing": ("fetch-nocsrf", multipart([("csrf_token", TOK), ("configFile", "nope.yml")]), MP_CT),
    "firefox": ("fetch-nocsrf", multipart([("csrf_token", TOK), ("configFile", "dynamic.yml")], FF_B), "multipart/form-data; boundary=" + FF_B),
    "curl": ("fetch-nocsrf", multipart([("csrf_token", TOK)], CURL_B), "multipart/form-data; boundary=" + CURL_B),
    "no-boundary": ("fetch-nocsrf", multipart([("csrf_token", TOK)]), "multipart/form-data"),
    "empty-boundary": ("fetch-nocsrf", multipart([("csrf_token", TOK)]), "multipart/form-data; boundary="),
    "quoted-boundary": ("fetch-nocsrf", multipart([("csrf_token", TOK)]), f'multipart/form-data; boundary="{MP_B}"'),
    "upper-ctype": ("fetch-nocsrf", multipart([("csrf_token", TOK)]), "Multipart/Form-Data; Boundary=" + MP_B),
    "nospace-ctype": ("fetch-nocsrf", multipart([("csrf_token", TOK)]), "multipart/form-data;boundary=" + MP_B),
    "charset-ctype": ("fetch-nocsrf", multipart([("csrf_token", TOK)]), MP_CT + "; charset=iso-8859-1"),
    "space-boundary": ("fetch-nocsrf", multipart([("csrf_token", TOK)], "a b"), "multipart/form-data; boundary=a b"),
    "colon-boundary": ("fetch-nocsrf", multipart([("csrf_token", TOK)], "a:b"), 'multipart/form-data; boundary="a:b"'),
    "other-boundary": ("fetch-nocsrf", multipart([("csrf_token", TOK)]), "multipart/form-data; boundary=zzz"),
    "dup-token-wrong-first": ("fetch-nocsrf", multipart([("csrf_token", "bad"), ("csrf_token", TOK)]), MP_CT),
    "dup-token-right-first": ("fetch-nocsrf", multipart([("csrf_token", TOK), ("csrf_token", "bad")]), MP_CT),
    "dup-cf": ("fetch-nocsrf", multipart([("csrf_token", TOK), ("configFile", "b.yml"), ("configFile", "dynamic.yml")]), MP_CT),
    "dup-agent": ("fetch-nocsrf", multipart([("csrf_token", TOK), ("agent_id", ""), ("agent_id", "a1")]), MP_CT),
    "empty-token-header": ("fetch", multipart([("csrf_token", "")]), MP_CT),
    "wrong-token-header": ("fetch", multipart([("csrf_token", "bad")]), MP_CT),
    "no-token-header": ("fetch", multipart([("configFile", "dynamic.yml")]), MP_CT),
    "no-token": ("fetch-nocsrf", multipart([("configFile", "dynamic.yml")]), MP_CT),
    "spaced-token": ("fetch-nocsrf", multipart([("csrf_token", " " + TOK)]), MP_CT),
    "file-cf": ("fetch-nocsrf", part("csrf_token", TOK) + part("configFile", "b.yml", extra='; filename="c.txt"\r\nContent-Type: text/plain') + f"--{MP_B}--\r\n", MP_CT),
    "file-token": ("fetch-nocsrf", part("csrf_token", TOK, extra='; filename="t.txt"') + f"--{MP_B}--\r\n", MP_CT),
    "file-token-header": ("fetch", part("csrf_token", "bad", extra='; filename="t.txt"') + f"--{MP_B}--\r\n", MP_CT),
    "file-blob": ("fetch-nocsrf", part("csrf_token", TOK).encode() + f'--{MP_B}\r\nContent-Disposition: form-data; name="f"; filename="blob"\r\nContent-Type: application/octet-stream\r\n\r\n'.encode() + bytes(range(256)) + f"\r\n--{MP_B}--\r\n".encode(), MP_CT),
    "file-empty-name": ("fetch-nocsrf", part("csrf_token", TOK) + part("configFile", "", extra='; filename=""') + f"--{MP_B}--\r\n", MP_CT),
    "part-charset": ("fetch-nocsrf", part("csrf_token", TOK) + part("configFile", "b.yml", extra="\r\nContent-Type: text/plain; charset=iso-8859-1") + f"--{MP_B}--\r\n", MP_CT),
    "part-ctype-utf8": ("fetch-nocsrf", part("csrf_token", TOK, extra="\r\nContent-Type: text/plain; charset=utf-8") + f"--{MP_B}--\r\n", MP_CT),
    "latin1-value": ("fetch-nocsrf", part("csrf_token", TOK).encode() + part("configFile", "caf").encode()[:-2] + b"\xe9.yml\r\n" + f"--{MP_B}--\r\n".encode(), MP_CT),
    "latin1-token": ("fetch-nocsrf", part("csrf_token", "").encode()[:-2] + b"\xe9\r\n" + f"--{MP_B}--\r\n".encode(), MP_CT),
    "utf8-value": ("fetch-nocsrf", multipart([("csrf_token", TOK), ("configFile", "caf\u00e9.yml")]), MP_CT),
    "utf8-name": ("fetch-nocsrf", multipart([("csrf_token", TOK), ("\u00e9", "x")]), MP_CT),
    "huge-part": ("fetch-nocsrf", multipart([("csrf_token", TOK), ("pad", "x" * (70 << 10))]), MP_CT),
    "big-under": ("fetch-nocsrf", multipart([("csrf_token", TOK), ("pad", "x" * (60 << 10))]), MP_CT),
    "parts-1000": ("fetch-nocsrf", part("csrf_token", TOK, B1) + PAD * 999 + f"--{B1}--\r\n", "multipart/form-data; boundary=" + B1),
    "parts-1001": ("fetch-nocsrf", part("csrf_token", TOK, B1) + PAD * 1000 + f"--{B1}--\r\n", "multipart/form-data; boundary=" + B1),
    "preamble": ("fetch-nocsrf", "junk\r\n" + multipart([("csrf_token", TOK)]), MP_CT),
    "preamble-crlf": ("fetch-nocsrf", "\r\n" + multipart([("csrf_token", TOK)]), MP_CT),
    "epilogue": ("fetch-nocsrf", multipart([("csrf_token", TOK)]) + "junk", MP_CT),
    "no-final-crlf": ("fetch-nocsrf", multipart([("csrf_token", TOK)])[:-2], MP_CT),
    "final-space": ("fetch-nocsrf", multipart([("csrf_token", TOK)])[:-2] + "  \r\n", MP_CT),
    "lf-only": ("fetch-nocsrf", multipart([("csrf_token", TOK)]).replace("\r\n", "\n"), MP_CT),
    "cr-only": ("fetch-nocsrf", multipart([("csrf_token", TOK)]).replace("\r\n", "\r"), MP_CT),
    "lf-delimiter": ("fetch-nocsrf", part("csrf_token", TOK)[:-2] + "\n" + f"--{MP_B}--\r\n", MP_CT),
    "truncated": ("fetch-nocsrf", multipart([("csrf_token", TOK)])[: -len(MP_B) - 6], MP_CT),
    "no-parts": ("fetch-nocsrf", f"--{MP_B}--\r\n", MP_CT),
    "no-parts-header": ("fetch", f"--{MP_B}--\r\n", MP_CT),
    "empty-body": ("fetch", "", MP_CT),
    "continuation": ("fetch-nocsrf", f'--{MP_B}\r\nContent-Disposition: form-data;\r\n name="csrf_token"\r\n\r\n{TOK}\r\n--{MP_B}--\r\n', MP_CT),
    "extra-header": ("fetch-nocsrf", part("csrf_token", TOK, extra="\r\nContent-Length: 64") + f"--{MP_B}--\r\n", MP_CT),
    "no-disposition": ("fetch-nocsrf", part("csrf_token", TOK) + f"--{MP_B}\r\nContent-Type: text/plain\r\n\r\nx\r\n--{MP_B}--\r\n", MP_CT),
    "no-headers": ("fetch-nocsrf", part("csrf_token", TOK) + f"--{MP_B}\r\n\r\nx\r\n--{MP_B}--\r\n", MP_CT),
    "unquoted-name": ("fetch-nocsrf", f"--{MP_B}\r\nContent-Disposition: form-data; name=csrf_token\r\n\r\n{TOK}\r\n--{MP_B}--\r\n", MP_CT),
    "pct-name": ("fetch-nocsrf", multipart([("csrf%5Ftoken", TOK)]), MP_CT),
    "star-name": ("fetch-nocsrf", f"--{MP_B}\r\nContent-Disposition: form-data; name*=UTF-8''csrf_token\r\n\r\n{TOK}\r\n--{MP_B}--\r\n", MP_CT),
    "two-names": ("fetch-nocsrf", f'--{MP_B}\r\nContent-Disposition: form-data; name="x"; name="csrf_token"\r\n\r\n{TOK}\r\n--{MP_B}--\r\n', MP_CT),
    "attachment": ("fetch-nocsrf", f'--{MP_B}\r\nContent-Disposition: attachment; name="csrf_token"\r\n\r\n{TOK}\r\n--{MP_B}--\r\n', MP_CT),
    "upper-disposition": ("fetch-nocsrf", f'--{MP_B}\r\nCONTENT-DISPOSITION: FORM-DATA; name="csrf_token"\r\n\r\n{TOK}\r\n--{MP_B}--\r\n', MP_CT),
    "space-colon": ("fetch-nocsrf", f'--{MP_B}\r\nContent-Disposition : form-data ;  name="csrf_token"\r\n\r\n{TOK}\r\n--{MP_B}--\r\n', MP_CT),
    "boundary-in-value": ("fetch-nocsrf", multipart([("csrf_token", TOK), ("configFile", "x--" + MP_B)]), MP_CT),
    "boundary-line-in-value": ("fetch-nocsrf", multipart([("csrf_token", TOK), ("configFile", "x\r\n--" + MP_B + "x")]), MP_CT),
    "crlf-in-value": ("fetch-nocsrf", multipart([("csrf_token", TOK), ("configFile", "dynamic.yml\r\n")]), MP_CT),
    "cr-in-value": ("fetch-nocsrf", multipart([("csrf_token", TOK), ("configFile", "dynamic.yml\r")]), MP_CT),
    "blank-lines-in-value": ("fetch-nocsrf", multipart([("csrf_token", TOK), ("configFile", "\r\n\r\nb.yml")]), MP_CT),
    "nul-in-value": ("fetch-nocsrf", multipart([("csrf_token", TOK), ("configFile", "b.yml\x00")]), MP_CT),
    "agent": ("fetch-nocsrf", multipart([("csrf_token", TOK), ("agent_id", "a1")]), MP_CT),
    "agent-cf": ("fetch-nocsrf", multipart([("csrf_token", TOK), ("configFile", "dynamic.yml"), ("agent_id", " a1 ")]), MP_CT),
    "api-key": ("fetch-key", multipart([("configFile", "dynamic.yml")]), MP_CT),
    "api-key-bad-token": ("fetch-key", multipart([("csrf_token", "bad")]), MP_CT),
    "german": ("fetch-german", multipart([("csrf_token", "bad")]), MP_CT),
    "non-fetch": ("session", multipart([("csrf_token", TOK)]), MP_CT),
    "anon": ("anon", multipart([("csrf_token", TOK)]), MP_CT),
}
for mname, (caller, body, ctype) in MP_ODD.items():
    for lname, (tr, st) in (("s", (TREE_S, ts)), ("m", (TREE_M, tm))):
        script = AGENT_SCRIPTS["ok"] if mname.startswith("agent") else None
        tr2 = tr + ([{"path": "agents.yml", "file": AGENTS_YML}] if script else [])
        run_case(f"mpodd-{mname}-{lname}", tr2, st, caller, "POST", dpath("web"), body, ctype, script)
    if mname in ("browser", "api-key", "no-boundary"):
        run_case(f"mpodd-toggle-{mname}", TREE_S, ts, caller, "POST", tpath("web"), body, ctype)

TWIN_T = ("http:\n  routers:\n    twin: {rule: Host(`t`), service: twin}\n    web: {rule: Host(`w`), service: web}\n"
          "  services:\n    twin: {loadBalancer: {servers: [{url: 'http://t'}]}}\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n"
          "tcp:\n  routers:\n    twin: {rule: HostSNI(`*`), service: twin}\n  services:\n    twin: {loadBalancer: {servers: [{address: 'a:1'}]}}\n")
TWIN_HTTP, TWIN_TCP = TWIN_T.split("tcp:\n")[0], "tcp:\n" + TWIN_T.split("tcp:\n")[1]
TWINS = {"udp-both": ("udp", TWIN_T), "tcp-http": ("tcp", TWIN_HTTP), "http-tcp": ("http", TWIN_TCP), "http-both": ("http", TWIN_T),
         "none-tcp": (None, TWIN_TCP), "odd-both": ("smtp", TWIN_T), "list-both": ("[http]", TWIN_T)}
for tname, (proto, text) in TWINS.items():
    for layout, rid in (("single", "twin"), ("multi", "dynamic.yml::twin"), ("dir", "dynamic.yml::twin")):
        snap = (f"  {rid}: {{" + (f"protocol: {proto}, " if proto else "") +
                "router: {rule: Host(`s`), service: s}, service: {}, configFile: dynamic.yml}\n")
        s = setting("disabled_routes:\n" + snap, layout)
        tree = files_for(layout, text, OTHER_E if layout != "single" else None)
        for sent in ("", "protocol=http", "protocol=TCP+", "protocol=udp", "protocol=smtp"):
            run_case(f"twin-{tname}-{layout}-{sent}", tree, s, "fetch", "POST", dpath(rid),
                     "&".join(x for x in ("configFile=dynamic.yml", sent) if x), "application/x-www-form-urlencoded")
        if layout != "single":
            run_case(f"twin-{tname}-{layout}-plain", tree, s, "fetch", "POST", dpath("twin"), "protocol=tcp", "application/x-www-form-urlencoded")
for tname, proto, text, caller in (("tcp-http", "tcp", TWIN_HTTP, "session"), ("http-tcp", "http", TWIN_TCP, "session"), ("http-http", "http", TWIN_HTTP, "session"),
                                   ("udp-both", "udp", TWIN_T, "german"), ("none-tcp", None, TWIN_TCP, "key"), ("none-http", None, TWIN_HTTP, "session"),
                                   ("odd-http", "smtp", TWIN_HTTP, "session"), ("text-http", "text", TWIN_HTTP, "session")):
    for layout, rid in (("single", "twin"), ("multi", "dynamic.yml::twin"), ("dir", "dynamic.yml::twin")):
        snap = f"  {rid}: {{" + (f"protocol: {proto}, " if proto else "") + "router: {rule: Host(`s`), service: s}, service: {}, configFile: dynamic.yml}\n"
        s = setting("disabled_routes:\n" + (f"  {rid}: old\n" if proto == "text" else snap), layout)
        for on in (False, True):
            if proto == "text" and on:
                continue
            run_case(f"twin-off-{tname}-{layout}-{on}", files_for(layout, text, OTHER_E if layout != "single" else None), s, caller, "POST", tpath(rid), toggle_body(on), harness.J)
s = setting("", "single")
for sent in ("http", "tcp", "udp", "smtp"):
    run_case(f"twin-live-{sent}", files_for("single", TWIN_T), s, "fetch", "POST", dpath("twin"), "protocol=" + sent, "application/x-www-form-urlencoded")

problems = [p for p in harness.mark(cases, HERE, "views-toggle", "--draft" in sys.argv)
            if not (p.endswith("500 not listed") and re.search(r", '(mp-)?(ag-post-|ag-get-list-)", p))]
for c in cases:
    c["sent_any_order"] = False
    if harness.v2_reads_the_agent_files_before_a_switch(c):
        c["sent_posts"] = True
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
target = HERE / "views-toggle.json.gz"
shutil.rmtree(TMP, ignore_errors=True)
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.name} is out of date")
    print(f"{target.name}: {len(cases)} cases, up to date")
else:
    target.write_bytes(gzip.compress(blob, mtime=0))
    print(f"wrote {len(cases)} cases to {target.name}")
