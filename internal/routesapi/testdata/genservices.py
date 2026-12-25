import json
import os
import random
import sys
from pathlib import Path

os.environ["TM_EDIT_VIEWS"] = "services"
sys.path.insert(0, str(Path(__file__).resolve().parent))
sys.dont_write_bytecode = True
from editviews import AGENT, JSON, agent_script, answer, case, finish, fixtures, quote, section, setting, tree  # noqa: E402

import shapes  # noqa: E402

T = "http://traefik:8080"


def manual(address, **kw):
    return {"kind": "manual", "address": address, **kw}


def ref(name, **kw):
    return {"kind": "service", "name": name, **kw}


HC = {"enabled": True, "path": "/up", "interval": "10s", "timeout": 5, "port": "81", "headers": {"X-A": "b"}, "followRedirects": False}
ONE, TWO, MIX = [manual("10.0.0.1:80")], [manual("10.0.0.1:80", weight=3), manual("https://b", weight="2")], [manual("10.0.0.1:80", percent=10), ref("api", weight=4, percent="20")]


def save(tag, st, files, caller="session", script=None, agent=False, raw=None, query="", **body):
    body = {"name": "fresh", "type": "loadBalancer", "originalName": "", "configFile": "", "children": ONE, **body}
    case(tag, st, files, "POST", "/api/services" + query, raw if raw is not None else json.dumps(body, ensure_ascii=False), JSON, caller, script=script, agent=agent)


def edit(tag, st, files, name, new=None, **kw):
    save(tag, st, files, name=new or name, originalName=name, **kw)


def delete(tag, st, files, name, force=False, caller="session", script=None, agent=False, query=""):
    q = "?" + "&".join(x for x in ("force=1" if force else "", query) if x) if force or query else ""
    case(tag, st, files, "DELETE", "/api/services/" + quote(name, safe="/@") + q, None, None, caller, script=script, agent=agent)


def own(tag, st, files, name, adopt, caller="session", script=None, agent=False, **more):
    case(tag, st, files, "POST", f"/api/services/{quote(name, safe='/@')}/ownership", json.dumps({"adopt": adopt, **more}), JSON, caller, script=script, agent=agent)


def rows(**parents):
    out = {}
    for name, (kind, children, owned) in parents.items():
        out["svc::" + name] = {"kind": "composite-service", "type": kind, "children": children, "file": "dynamic.yml"}
        for c in owned:
            out["svc::" + c] = {"kind": "composite-service", "type": "loadBalancer", "child": True, "parent": name, "file": "dynamic.yml"}
    return out


def ledger(d, more=""):
    return "managed_middlewares: " + json.dumps(d) + "\n" + more


MAIN = """http:
  routers:
    web:
      rule: Host(`w`)
      service: "web"
    api: {rule: Host(`a`), service: api}
    mix: {rule: Host(`m`), service: mix@file}
    dash: {rule: Host(`d`), service: dashboard@internal}
  services:
    web:
      loadBalancer:
        servers:
          - url: http://w
          - url: "http://w2"
        passHostHeader: false
        sticky: {cookie: {name: s}}
        serversTransport: web-transport
        healthCheck: {path: /old, interval: 5s, future: kept}
    api: {loadBalancer: {servers: [{url: 'http://a'}]}}
    mix:
      weighted:
        services:
          - {name: mix-backend-1, weight: 2}
          - name: api
            weight: 1
        sticky: {cookie: {}}
    mix-backend-1: {loadBalancer: {servers: [{url: 'http://m1'}], passHostHeader: false}}
    mirror:
      mirroring:
        service: api
        maxBodySize: 5
        mirrors:
          - {name: "web", percent: 10}
    fall: {failover: {service: 'web', fallback: api}}
    hrw: {highestRandomWeight: {services: [{name: api}]}}
    loose: {loadBalancer: {servers: [{url: 'http://l'}]}}
  middlewares:
    err: {errors: {status: ['500'], service: loose, query: /}}
  serversTransports:
    web-transport: {insecureSkipVerify: true}
tcp:
  services:
    db: {loadBalancer: {servers: [{address: 'd:1'}]}}
udp:
  services:
    dns: {loadBalancer: {servers: [{address: 'd:53'}]}}
"""
NEXT = "http:\n  routers:\n    lan: {rule: x, service: lan}\n    lan2: {rule: y, service: \"api\"}\n  services:\n    lan: {loadBalancer: {servers: [{url: 'http://lan'}]}}\n    far: {weighted: {services: [{name: web}, {name: lan}]}}\n"
LEDGER = rows(mix=("weighted", ["mix-backend-1", "api"], ["mix-backend-1"]), mirror=("mirroring", ["api", "web"], []), fall=("failover", ["web", "api"], []), hrw=("highestRandomWeight", ["api"], [])) | {"tp::web-transport": {"kind": "route-transport", "route": "web"}, "web-headers": {"kind": "route-headers", "route": "web"}}
FILES = {
    "main": MAIN, "crlf": MAIN.replace("\n", "\r\n"), "notes": MAIN.replace("  services:\n    web:", "  services:\n    # the site\n    web:  # main").replace("          - url: http://w\n", "          - url: http://w  # first\n"), "templates": MAIN.replace("'http://a'", "'http://{{ env \"A\" }}'").replace("name: api\n", "name: {{ x }}\n"),
    "empty": "", "text": "text\n", "broken": "http: [\n", "dup": MAIN + "http: {}\n", "null": "http:\n  services:\n", "flow": "{http: {routers: {web: {rule: a, service: web}}, services: {web: {loadBalancer: {servers: [{url: x}]}}, api: {loadBalancer: {servers: []}}}}}\n",
    "tap": MAIN.replace("err: {errors: {status: ['500'], service: loose, query: /}}", "err: {tap: {request: {service: loose@file}, response: {service: \" api \"}}}"), "anchors": MAIN.replace("{cookie: {name: s}}", "&s {cookie: {name: s}}"),
}
NAMES = ("web", "api", "mix", "mirror", "fall", "hrw", "loose", "mix-backend-1", "db", "nothere")
for fname, text in FILES.items():
    for layout in ("single", "multi"):
        st, fl, t = setting(layout, ledger(LEDGER)), tree(layout, text, NEXT), f"f-{fname}"
        save(f"{t}-new", st, fl)
        save(f"{t}-new-b", st, fl, configFile="b.yml")
        save(f"{t}-new-hc", st, fl, healthCheck=HC)
        for kind in ("weighted", "mirroring", "failover"):
            save(f"{t}-new-{kind}", st, fl, type=kind, children=MIX)
        for name in NAMES:
            edit(f"{t}-edit-{name}", st, fl, name, children=TWO)
            edit(f"{t}-edit-hc-{name}", st, fl, name, children=TWO, healthCheck=HC)
            edit(f"{t}-rename-{name}", st, fl, name, "renamed")
            for kind in ("weighted", "mirroring", "failover"):
                edit(f"{t}-{kind}-{name}", st, fl, name, type=kind, children=MIX)
            delete(f"{t}-del-{name}", st, fl, name)
            delete(f"{t}-force-{name}", st, fl, name, True)
            own(f"{t}-adopt-{name}", st, fl, name, True)
            own(f"{t}-release-{name}", st, fl, name, False)

for v, text in fixtures().items():
    for layout in ("single", "multi", "dir"):
        st, fl = setting(layout), tree(layout, text, NEXT)
        for name in list(section(text, "http", "services"))[:3]:
            edit(f"fx-{v}-edit-{name}", st, fl, name, children=TWO)
            edit(f"fx-{v}-rename-{name}", st, fl, name, "renamed")
            edit(f"fx-{v}-weighted-{name}", st, fl, name, type="weighted", children=TWO)
            delete(f"fx-{v}-del-{name}", st, fl, name)
            delete(f"fx-{v}-force-{name}", st, fl, name, True)
        save(f"fx-{v}-new", st, fl)
        if layout == "dir":
            save(f"fx-{v}-new-file", st, fl, configFile="new")
for sname, text in shapes.CONFIGS.items():
    st, fl = setting("single"), tree("single", text)
    save(f"shape-{sname}-new", st, fl)
    for name in list(section(text, "http", "services"))[:2]:
        edit(f"shape-{sname}-edit-{name}", st, fl, str(name))
        delete(f"shape-{sname}-force-{name}", st, fl, str(name), True)
        own(f"shape-{sname}-own-{name}", st, fl, str(name), True)

ST, FL = setting("single", ledger(LEDGER)), tree("single", MAIN)
for caller in ("anon", "key", "badkey", "session", "session-nocsrf", "stale", "german"):
    save("as", ST, FL, caller)
    save("as-bad", ST, FL, caller, name="a/b")
    edit("as-rename", ST, FL, "loose", "renamed", caller=caller)
    delete("as-del", ST, FL, "web", caller=caller)
    delete("as-force", ST, FL, "web", True, caller=caller)
    own("as-own", ST, FL, "mix", False, caller=caller)
    case("as-live", ST, FL, "GET", "/api/traefik/services", caller=caller, script={})
for tag, kw in {"no-name": {"name": ""}, "dots": {"name": ".."}, "at": {"name": "a@file"}, "long": {"name": "x" * 101}, "html": {"name": "<b>"}, "number": {"name": 5}, "unicode": {"name": "caf\u00e9"}, "yes": {"name": "yes"}, "no-type": {"type": ""}, "bad-type": {"type": "highestRandomWeight"}, "no-children": {"children": []}, "blank-child": {"children": [manual(" ")]}, "only-refs": {"children": [ref("api")]}, "odd-children": {"children": ["x", 5, None, manual("a:1")]}, "text-children": {"children": "abc"},
                "fail3": {"type": "failover", "children": TWO + ONE}, "fail1": {"type": "failover"}, "mirror1": {"type": "mirroring"}, "stream": {"type": "mirroring", "children": MIX, "streamBody": True}, "stream-off": {"type": "mirroring", "children": MIX, "streamBody": False}, "self": {"name": "api", "originalName": "api", "type": "weighted", "children": [ref("api")]}, "loop": {"name": "api", "originalName": "api", "type": "weighted", "children": [ref("mix")]},
                "self-new": {"type": "weighted", "children": [ref("fresh@file")]}, "gone-ref": {"type": "weighted", "children": [ref("nothere"), ref("x@docker")]}, "tcp-name": {"name": "db"}, "udp-original": {"originalName": "dns"}, "cf-bad": {"configFile": "../x.yml"}, "cf-own": {"configFile": "manager.yml"}, "cf-dynamic": {"configFile": "dynamic.yml"}, "weights": {"type": "weighted", "children": [manual("a", weight="x"), manual("b", weight=0), manual("c", weight=None), manual("d", weight=1.5), manual("e", weight=True)]},
                "hc-off": {"healthCheck": {"enabled": False}}, "hc-null": {"healthCheck": None}, "hc-text": {"healthCheck": "x"}, "marker": {"children": [manual("__TM_TEMPLATE_0__")]}, "template": {"children": [manual("{{ env \"X\" }}:80")]}, "claim": {"name": "other", "type": "weighted", "children": TWO}, "over": {"name": "loose"}, "over-kind": {"name": "loose", "type": "weighted"}, "over-owned": {"name": "mirror", "type": "mirroring", "children": MIX}, "scheme": {"children": [manual("a:1", scheme="https"), manual("b", scheme=" h2c ")]},
                "hc-odd": {"healthCheck": {"enabled": 1, "path": " ", "interval": "bad", "port": "x", "status": 200, "headers": {" ": "x", "A": 5}, "mode": "grpc"}}}.items():
    save(f"b-{tag}", ST, FL, **kw)
CLAIM = LEDGER | {"svc::other-backend-1": {"kind": "composite-service", "type": "loadBalancer", "child": True, "parent": "else", "file": ""}}
save("claimed", setting("single", ledger(CLAIM)), FL, name="other", type="weighted", children=TWO)
for tag, raw in {"list": "[]", "list1": "[1]", "text": '"x"', "null": "null", "blank": "", "broken": "{", "dup": '{"name": "a", "name": "b"}'}.items():
    save(f"raw-{tag}", ST, FL, raw=raw)
for tag, name in {"at-file": "web@file", "at-docker": "web@docker", "slash": "a/b", "space": "a b", "marker": "__TM_TEMPLATE_0__"}.items():
    delete(f"name-{tag}", ST, FL, name, True)
    own(f"name-own-{tag}", ST, FL, name, True)
for q in ("force=true", "force=YES", "force=0", "force=", "agent_id=", "server=a1"):
    delete(f"q-{q}", ST, FL, "api", query=q)
edit("bare-owned", ST, FL, "mix", type="weighted", children=[ref("web")])
OFFS = {"off": {"protocol": "http", "router": {"rule": "x", "service": "loose"}, "service": {}}}
for name in ("loose", "api"):
    edit(f"off-rename-{name}", setting("single", ledger(LEDGER, "disabled_routes: " + json.dumps(OFFS) + "\n")), FL, name, "renamed")
    delete(f"off-del-{name}", setting("single", ledger(LEDGER, "disabled_routes: " + json.dumps(OFFS) + "\n")), FL, name)


def live(kind, body, **kw):
    return {f"{T}/api/{p}/services?per_page=1000": answer(body.get(p, []), **kw) for p in ("http", "tcp", "udp")}


UP = {"http": [{"name": "web@file", "type": "loadbalancer"}], "tcp": [{"name": "db@file"}]}
for tag, script in {"up": live("s", UP), "down": {}, "refused": {k: {"raise": "refused"} for k in live("s", UP)}, "part": live("s", UP) | {f"{T}/api/udp/services?per_page=1000": {"status": 500}}, "null": live("s", {"http": None, "tcp": {"a": 1}}),
                    "pages": live("s", UP) | {f"{T}/api/http/services?per_page=1000": answer([{"name": "a"}], headers={"Content-Type": JSON, "X-Next-Page": "2"}), f"{T}/api/http/services?per_page=1000&page=2": {"status": 500}}}.items():
    stale = LEDGER | rows(gone=("weighted", [], ["gone-backend-1"])) | {"agent_a1::svc::x": {"kind": "composite-service"}, "svc::odd": 5, "svc::kind": {"kind": "x"}}
    for ltag, rowset in {"none": {}, "good": LEDGER, "stale": stale}.items():
        for layout in ("single", "multi"):
            case(f"live-{tag}-{ltag}", setting(layout, ledger(rowset) if rowset else ""), tree(layout, MAIN, NEXT), "GET", "/api/traefik/services", script=script, caller="session")
    for ftag in ("broken", "text", "empty", "dup"):
        case(f"live-{tag}-file-{ftag}", setting("multi", ledger(stale)), tree("multi", MAIN, FILES[ftag]), "GET", "/api/traefik/services", script=script, caller="session")
        case(f"live-{tag}-only-{ftag}", setting("single", ledger(stale)), tree("single", FILES[ftag]), "GET", "/api/traefik/services", script=script, caller="session")

AL = {("agent_a1::" + k if k.startswith(("svc::", "tp::")) else k): v for k, v in LEDGER.items()}
AST = setting("single", ledger(AL))
A_FILES = {"two": [("dynamic.yml", MAIN), ("b.yml", NEXT)], "one": [("only.yml", MAIN)], "templates": [("dynamic.yml", FILES["templates"]), ("b.yml", NEXT)], "broken-b": [("dynamic.yml", MAIN), ("b.yml", "http: [\n")], "broken": [("dynamic.yml", "a: [\n")], "none": [], "notes": [("dynamic.yml", FILES["notes"])]}
for tag, files in A_FILES.items():
    for single in ((True, False) if len(files) == 1 else (False,)):
        t, kw = f"ag-{tag}-{single}", {"script": agent_script(files, single=single), "agent": True}
        save(f"{t}-new", AST, FL, agent_id="a1", **kw)
        save(f"{t}-new-cf", AST, FL, agent_id="a1", configFile="b.yml", type="weighted", children=MIX, **kw)
        save(f"{t}-query", AST, FL, query="?agent_id=a1", **kw)
        for name in ("web", "mix", "loose", "nothere"):
            edit(f"{t}-edit-{name}", AST, FL, name, children=TWO, agent_id="a1", **kw)
            edit(f"{t}-rename-{name}", AST, FL, name, "renamed", agent_id="a1", **kw)
            delete(f"{t}-del-{name}", AST, FL, name, query="agent_id=a1", **kw)
            delete(f"{t}-force-{name}", AST, FL, name, True, query="agent_id=a1", **kw)
            own(f"{t}-own-{name}", AST, FL, name, True, agent_id="a1", **kw)
LIVE_A = f"GET {AGENT}/api/traefik/services"
for tag, spec in {"ok": answer({"http": [{"name": "a"}], "tcp": [], "udp": [], "reachable": True, "z": {"b": 1.5}}), "500": {"status": 500}, "list": answer([]), "text": {"status": 200, "body": "x"}, "down": {"raise": "refused"}, "302": {"status": 302}}.items():
    case(f"ag-live-{tag}", AST, FL, "GET", "/api/traefik/services?agent_id=a1", script={LIVE_A: spec}, caller="session", agent=True)
save("ag-unknown", AST, FL, agent_id="zz", script={}, agent=True)
delete("ag-unknown-del", AST, FL, "web", query="agent_id=zz", script={}, agent=True)
case("ag-unknown-live", AST, FL, "GET", "/api/traefik/services?agent_id=zz", script={}, caller="session", agent=True)

NOTES = ["", "# note", "  # deeper", "      # far"]


def noisy(r, text, chance):
    out = []
    for line in text.rstrip("\n").split("\n"):
        while r.random() < chance / 2:
            out.append(r.choice(NOTES))
        out.append(line + (r.choice(["  # why", " # a: b"]) if r.random() < chance else ""))
    return "\n".join(out) + "\n"


for n in range(250):
    r = random.Random(n)
    fl, t = tree("single", noisy(r, MAIN, r.choice([0.02, 0.08, 0.2]))), f"rnd-{n}"
    name = r.choice(["web", "loose", "mix", "mirror", "fall", "api"])
    edit(f"{t}-edit", ST, fl, name, children=r.choice([ONE, TWO]), **({"healthCheck": HC} if r.random() < 0.5 else {}))
    edit(f"{t}-kind", ST, fl, name, type=r.choice(["weighted", "mirroring", "failover"]), children=r.choice([TWO, [ref("loose", weight=2, percent=3), manual("x:1")]]))
    delete(f"{t}-force", ST, fl, name, True)
    save(f"{t}-new", ST, fl, type=r.choice(["weighted", "loadBalancer"]))

finish()
