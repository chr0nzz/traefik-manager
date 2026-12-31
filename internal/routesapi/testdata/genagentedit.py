import gzip
import json
import os
import random
import shutil
import sys
from pathlib import Path
from urllib.parse import quote, urlencode

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
os.environ["TM_VIEWS_PREFIX"] = "tm-agentedit-"
os.environ["TM_VIEWS_SECRET_KEY"] = "agentedit-corpus-secret-key-0123456789"
sys.path.insert(0, str(HERE.parents[1] / "viewtest"))

import harness  # noqa: E402
from harness import BASE, CALLERS, CFG, CSRF, NOW, OTP_KEY, OUTBOUND, SETTINGS, TMP, run  # noqa: E402

import requests  # noqa: E402
from requests.structures import CaseInsensitiveDict  # noqa: E402

from core import config as cfg_mod  # noqa: E402

harness.record_pushes()
AGENT = "http://agent.test:9000"
AGENTS = "agents:\n- {id: a1, name: edge, url: 'http://agent.test:9000/', api_key: agent-key-1}\n"
U = "application/x-www-form-urlencoded"
CALLERS["fetch"] = ("auth", {"X-CSRF-Token": CSRF, "X-Requested-With": "fetch"})
CALLERS["fetch-de"] = ("auth", {"X-CSRF-Token": CSRF, "X-Requested-With": "fetch", "Accept-Language": "de"})


def fake(method, url, **kw):
    kw.pop("allow_redirects", None)
    headers = {k.title(): (v.decode("latin-1") if isinstance(v, bytes) else v) for k, v in (kw.pop("headers", None) or {}).items()}
    body = None
    if kw.get("json") is not None:
        body = json.dumps(kw["json"])
        headers["Content-Type"] = "application/json"
    OUTBOUND["sent"].append({"method": method, "url": url, "body": body,
                             "headers": {k: v for k, v in headers.items() if k in ("X-Api-Key", "Content-Type")},
                             "verify": True, "timeout": float(kw.get("timeout"))})
    spec = OUTBOUND["script"].get(f"{method} {url}") or {"status": 404, "reason": "Not Found"}
    r = requests.models.Response()
    r.status_code, r.reason, r.url = spec["status"], spec.get("reason", "OK"), url
    r.headers = CaseInsensitiveDict(spec.get("headers", {}))
    r._content = spec.get("body", "").encode("utf-8")
    r.encoding = "utf-8"
    return r


from core import http_ua  # noqa: E402

http_ua.request = fake
cases, seen = [], set()


def setting(extra):
    for k, v in SETTINGS.items():
        if v["yaml"] == BASE + extra:
            return k
    name = f"e{len(SETTINGS)}"
    SETTINGS[name] = {"yaml": BASE + extra, "env": {}}
    return name


def listing(files, **more):
    body = {"files": [{"name": n, "content": c} for n, c in files], **more}
    return {"status": 200, "headers": {"Content-Type": "application/json"}, "body": json.dumps(body, ensure_ascii=False)}


def script(files, **more):
    return {f"GET {AGENT}/api/configs": listing(files, **more), f"POST {AGENT}/api/configs": {"status": 200, "body": "{\"ok\": true}"}}


ORIG_RESET = harness.reset


def _reset(spec, rates=None):
    ORIG_RESET(spec, rates)
    (CFG / "agents.yml").write_text(AGENTS)


harness.reset = _reset


def case(name, extra, method, path, body, ctype, files, caller="fetch", **more):
    key = name
    if key in seen:
        sys.exit(f"duplicate case {name}")
    seen.add(key)
    OUTBOUND["script"] = script(files, **more)
    OUTBOUND["sent"] = []
    c = run(setting(extra), caller, (name, method, path, body, ctype))
    c["tree"] = [{"path": "agents.yml", "file": AGENTS}]
    c["cfg"] = True
    cases.append(c)
    return c


def manager_extra():
    text = (CFG / "manager.yml").read_text()
    data = cfg_mod.yaml_safe.load(text)
    keep = {k: data[k] for k in ("disabled_routes", "managed_middlewares") if data.get(k)}
    return "".join(json.dumps(k) + ": " + json.dumps(v, ensure_ascii=False) + "\n" for k, v in keep.items())


BE = json.dumps({"servers": [{"host": "10.0.0.5", "port": "8080", "scheme": "http"}]})


def form(name, **kw):
    base = {"serviceName": name, "protocol": "http", "isEdit": "false", "originalId": "", "originalName": "", "configFile": "",
            "entryPoints": "https", "targetIp": "10.0.0.5", "targetPort": "8080", "certResolver": "le", "scheme": "http",
            "passHostHeader": "true", "middlewares": "", "httpRule": "", "domains": "example.com", "insecureSkipVerify": "false",
            "headersPresetPresent": "true", "headersPresetEnabled": "false", "headersPresetCustom": "false",
            "backendsJsonHttp": BE, "agent_id": "a1"}
    base.update(kw)
    return urlencode(base)


def edit(rid, name=None, **kw):
    cf, _, plain = rid.partition("::")
    return form(name or plain, **{"isEdit": "true", "originalId": rid, "originalName": plain, "configFile": cf, **kw})


def toggle(name, extra, rid, on, files, caller="session", **more):
    return case(name, extra, "POST", "/api/routes/" + quote(rid, safe=":") + "/toggle",
                json.dumps({"enable": on, "agent_id": "a1"}), None, files, caller, **more)


def ops(tag, files, rid, other="b.yml", full=True, **more):
    cf, _, plain = rid.partition("::")
    c = toggle(f"{tag}-off", "", rid, False, files, **more)
    if c and c["status"] == 200:
        posts = [json.loads(s["body"]) for s in c["sent"] if s["method"] == "POST"]
        now = [(n, next((p["content"] for p in posts if p["name"] == n), t)) for n, t in files]
        extra = manager_extra()
        toggle(f"{tag}-on", extra, rid, True, now, **more)
        case(f"{tag}-edit-off", extra, "POST", "/save", edit(rid, httpRule="Host(`{{ env \"N\" }}`)"), U, now, **more)
    case(f"{tag}-del", "", "POST", "/delete/" + quote(rid, safe=":"), "agent_id=a1&configFile=" + quote(cf), U, files, **more)
    if not full:
        return
    case(f"{tag}-new", "", "POST", "/save", form("fresh", configFile=cf), U, files, **more)
    case(f"{tag}-new-tpl", "", "POST", "/save", form("fresh", configFile=cf, httpRule="Host(`{{ env \"N\" }}`)", middlewares="{{ mw }}"), U, files, **more)
    case(f"{tag}-edit", "", "POST", "/save", edit(rid), U, files, **more)
    case(f"{tag}-rename", "", "POST", "/save", edit(rid, "renamed", insecureSkipVerify="true"), U, files, **more)
    case(f"{tag}-move", "", "POST", "/save", edit(rid, configFile=other), U, files, **more)
    case(f"{tag}-ref", "", "POST", "/save", edit(rid, serviceRef="shared"), U, files, **more)
    case(f"{tag}-clone", "", "POST", "/save", form("fresh", configFile=other, cloneOf=rid, tlsWildcardMain="q.com"), U, files, **more)


B = "http:\n  routers:\n    lan: {rule: 'Host(`l`)', service: \"shared\"}\n  services:\n    shared: {loadBalancer: {servers: [{url: '{{ b }}'}]}}\n"
WEB = ("http:\n  routers:\n    web:\n      rule: \"Host(`{{ env \"HOST\" }}`)\"\n      service: web-service\n      entryPoints: ['https', {{ ep }}]\n"
       "      tls:\n        certResolver: '{{ res }}'\n        domains:\n          - main: old.com\n          - main: \"{{ d }}\"\n            sans: ['{{ s }}', x]\n"
       "    {{ other }}:\n      rule: {{ r }}\n      service: keep\n"
       "  services:\n    web-service:\n      loadBalancer:\n        servers:\n          - url: http://{{ .Host }}:80\n        passHostHeader: {{ p }}\n"
       "    keep: {loadBalancer: {servers: [{url: \"{{ k }}\"}]}}\n")
SHAPES = {
    "templates": WEB,
    "comments-below": WEB + "tls:\n  # keep me\n  options:\n    modern: {minVersion: '{{ v }}'} # and me\n",
    "comments-above": "tls: # one\n  options:\n    m: {minVersion: \"VersionTLS12\"}\n" + WEB,
    "comment-template": WEB + "tls:\n  # see {{ x }}\n  options: {m: {minVersion: y}}\n",
    "comments-inside": WEB.replace("      service: web-service\n", "      service: web-service # why\n"),
    "markers": WEB.replace("old.com", "__TM_TPL_00__").replace("keep}", "keep}").replace("service: keep", "service: __TM_TEMPLATE_0__"),
    "crlf": WEB.replace("\n", "\r\n"),
    "flow": "http: {routers: {web: {rule: {{ r }}, service: 'web'}}, services: {web: {loadBalancer: {servers: [{url: \"{{ u }}\"}]}}}}\n",
    "implicit-service": "http:\n  routers:\n    web: {rule: '{{ x }}'}\n  services:\n    web: {loadBalancer: {servers: []}}\n",
    "shared": "http:\n  routers:\n    web: {rule: a, service: '{{ s }}'}\n    two: {rule: b, service: \"{{ s }}\"}\n  services:\n    '{{ s }}': {loadBalancer: {servers: [{url: 'http://{{ h }}'}]}}\n",
    "at-in-template": "http:\n  routers:\n    web: {rule: a, service: '{{ \"a@b\" }}'}\n  services:\n    '{{ \"a@b\" }}': {loadBalancer: {servers: []}}\n",
    "folded": WEB.replace("rule: {{ r }}", "rule: >-\n        Host(`a`) ||\n        Host(`{{ b }}`)"),
    "literal": WEB + "  middlewares:\n    m:\n      x: |\n        one {{ two }}\n        three\n",
    "tcp": "tcp:\n  routers:\n    web: {rule: 'HostSNI(`{{ h }}`)', service: web}\n  services:\n    web: {loadBalancer: {servers: [{address: '{{ a }}'}]}}\n",
    "udp": "udp:\n  routers:\n    web: {entryPoints: [\"{{ e }}\"], service: web}\n  services:\n    web: {loadBalancer: {servers: [{address: x:1}]}}\n",
    "last-router": "http:\n  routers:\n    web: {rule: '{{ r }}', service: web}\n  services:\n    web: {loadBalancer: {servers: []}}\n",
    "null-blocks": WEB + "tcp:\nudp:\n  routers:\n",
    "unicode": WEB.replace("keep", "caf\u00e9"),
    "numbers": WEB.replace("old.com", "5"),
    "broken": "http: [\n", "list": "- http\n", "scalar": "text\n", "empty": "", "braces": "{}\n",
    "dup": "http:\n  routers:\n    web: {rule: x}\n    web: {rule: y}\n",
    "no-router": "http:\n  routers: {}\n",
    "control": "http:\n  routers:\n{{ range . }}\n    web: 1\n{{ end }}\n",
}
for sname, text in SHAPES.items():
    ops(f"{sname}", [("dynamic.yml", text), ("b.yml", B)], "dynamic.yml::web")
    ops(f"{sname}-dir", [("dynamic.yml", text), ("b.yml", B)], "dynamic.yml::web", full=False, single=False)
    ops(f"{sname}-one", [("dynamic.yml", text)], "dynamic.yml::web", other="dynamic.yml", single=True)
    ops(f"{sname}-second", [("dynamic.yml", B), ("b.yml", text)], "b.yml::web", other="dynamic.yml", full=False)
    case(f"{sname}-names", "", "GET", "/api/manager/router-names?server=a1", None, None, [("dynamic.yml", text), ("b.yml", B)], "session")
    case(f"{sname}-into", "", "POST", "/save", edit("b.yml::lan", configFile="dynamic.yml"), U, [("dynamic.yml", text), ("b.yml", B)], "fetch-de")
    snap = {"agent_a1::x": {"protocol": "http", "router": {"rule": "Host(`{{ s }}`)", "service": "x"},
                            "service": {"loadBalancer": {"servers": [{"url": "{{ u }}"}]}}, "configFile": "dynamic.yml"}}
    toggle(f"{sname}-back", "disabled_routes: " + json.dumps(snap) + "\n", "x", True, [("dynamic.yml", text), ("b.yml", B)])
for kname, more in (("absent", {}), ("false", {"single": False}), ("null", {"single": None}), ("text", {"single": "yes"})):
    case(f"single-{kname}-new", "", "POST", "/save", form("fresh", configFile="new.yml"), U, [("only.yml", B)], **more)
    case(f"single-{kname}-default", "", "POST", "/save", form("fresh"), U, [("only.yml", B)], **more)

T = ['{{ env "H" }}', "{{ x }}", "{{.p}}", "'{{ q }}'", '"{{ d }}"', "plain", "'sq'", '"dq"', "a{{ m }}b", '"a {{ m }} b"', "5", "true", "10s"]


def rnd_router(r, svc):
    keys = {"rule": lambda: r.choice(["Host(`a`)", "'Host(`{{ h }}`)'", '"Host(`{{ h }}`) && x"', "Host(`{{ h }}`)", "{{ whole }}"]),
            "service": lambda: r.choice([svc, f"'{svc}'", f'"{svc}"']), "entryPoints": lambda: "[" + ", ".join(r.sample(T[:9], 2)) + "]",
            "priority": lambda: r.choice(["5", "'5'", "{{ prio }}"]), "middlewares": lambda: "[" + r.choice(T[:9]) + "]",
            "tls": lambda: r.choice(["{}", "{certResolver: " + r.choice(T[:9]) + "}", "{options: 'modern'}"])}
    picked = ["rule", "service"] + r.sample(["entryPoints", "priority", "middlewares", "tls"], r.randint(0, 4))
    r.shuffle(picked)
    if r.random() < 0.3:
        return " {" + ", ".join(f"{k}: {keys[k]()}" for k in picked if k != "rule" or True) + "}\n"
    return "\n" + "".join(f"      {k}: {keys[k]()}\n" for k in picked)


def rnd_file(r):
    names = ["web"] + r.sample(["two", "'{{ n }}'", "three", "{{ m }}"], r.randint(0, 3))
    svcs = ["web-service", "shared", "'{{ sv }}'"]
    r.shuffle(names)
    out = ["http:\n"]
    routers = "  routers:\n" + "".join(f"    {n}:" + rnd_router(r, r.choice(["web-service", "shared", "{{ sv }}"])) for n in names)
    services = "  services:\n" + "".join(f"    {s}:\n      loadBalancer:\n        servers:\n          - url: {r.choice(T[:10])}\n" for s in svcs)
    extra = "  middlewares:\n    m: {headers: {x: " + r.choice(T) + "}}\n" if r.random() < 0.4 else ""
    parts = [routers, services] + ([extra] if extra else [])
    r.shuffle(parts)
    out += parts
    tail = r.choice(["", "tls:\n  options:\n    modern: {minVersion: " + r.choice(T) + "}\n", "# end\n", "tcp:\n  routers: {t: {rule: " + r.choice(T[:3]) + ", service: s}}\n",
                     "tls:\n  # note\n  options:\n    m:\n      minVersion: x # why\n"])
    return "".join(out) + tail


for n in range(int(os.environ.get("TM_AGENTEDIT_RANDOM", "220"))):
    r = random.Random(n)
    ops(f"rnd-{n}", [("dynamic.yml", rnd_file(r)), ("b.yml", B)], "dynamic.yml::web", full=n % 2 == 0)

TWIN = "http:\n  routers:\n    twin: {rule: Host(`t`), service: s}\n    keep: {rule: Host(`k`), service: s}\n  services:\n    s: {loadBalancer: {servers: [{url: 'http://s'}]}}\n"
TWO = [("b.yml", B), ("routes.yml", TWIN)]


def snapshot_of(cf, proto, rid=None):
    return "disabled_routes: " + json.dumps({f"agent_a1::{rid or cf + '::twin'}": {
        "protocol": proto, "router": {"rule": "x", "service": "d"}, "service": {}, "configFile": cf}}) + "\n"


for kname, files, cf, more in (("two", TWO, "routes.yml", {"single": False}), ("one", TWO[1:], "routes.yml", {"single": True}),
                               ("old", TWO[1:], "old.yml", {"single": True}), ("oldagent", TWO[1:], "old.yml", {}),
                               ("folder", TWO[1:], "old.yml", {"single": False})):
    for proto in (None, "http", "tcp"):
        extra = snapshot_of(cf, proto) if proto else ""
        for sent in ("", "&protocol=http", "&protocol=tcp"):
            for send_cf in (True, False):
                case(f"twin-{kname}-{proto}-{sent}-{send_cf}", extra, "POST", f"/delete/{cf}::twin",
                     "agent_id=a1" + ("&configFile=" + cf if send_cf else "") + sent, U, files, **more)
        if proto:
            toggle(f"twin-{kname}-{proto}-on", extra, cf + "::twin", True, files, **more)
            toggle(f"twin-{kname}-{proto}-off", extra, cf + "::twin", False, files, **more)
    case(f"twin-{kname}-edit", "", "POST", "/save", edit(cf + "::twin", httpRule="Host(`moved`)", configFile="new.yml"), U, files, **more)
    case(f"twin-{kname}-clone", "", "POST", "/save", form("copy", cloneOf=cf + "::twin", configFile="new.yml"), U, files, **more)

if problems := harness.mark(cases, HERE, "views-agentedit", True):
    shutil.rmtree(TMP, ignore_errors=True)
    sys.exit("\n".join(problems[:20]))
for c in cases:
    c["sent_any_order"] = False
    if harness.v2_reads_the_agent_files_before_a_switch(c):
        c["sent_posts"] = True
    if c["request"].endswith("-names"):
        c["unordered"] = True
        if c["status"] == 200:
            c["resp_body"] = json.dumps(sorted(json.loads(c["resp_body"])), separators=(",", ":"), ensure_ascii=True) + "\n"
meta = {"dns": {}, "new_password": "", "env": {"BACKUP_DIR": "<CFG>/backups", "TRAEFIK_API_URL": os.environ["TRAEFIK_API_URL"]}, "now": NOW,
        "secret_key": os.environ["SECRET_KEY"], "otp_key": OTP_KEY, "settings": SETTINGS, "inactivity_minutes": 30,
        "trusted_proxies": os.environ["TRUSTED_PROXIES"]}
blob = json.dumps({"meta": meta, "cases": cases}, sort_keys=True, ensure_ascii=False, indent=0).encode() + b"\n"
blob = blob.replace(str(TMP).encode(), b"<TMP>")
target = HERE / "views-agentedit.json.gz"
shutil.rmtree(TMP, ignore_errors=True)
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.name} is out of date")
    print(f"{target.name}: {len(cases)} cases, up to date")
else:
    target.write_bytes(gzip.compress(blob, mtime=0))
    print(f"wrote {len(cases)} cases to {target.name}")
