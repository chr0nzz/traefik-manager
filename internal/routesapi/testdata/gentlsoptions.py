import json
import os
import random
import sys
from pathlib import Path

os.environ["TM_EDIT_VIEWS"] = "tlsoptions"
sys.path.insert(0, str(Path(__file__).resolve().parent))
sys.dont_write_bytecode = True
from editviews import AGENT, JSON, agent_script, case, finish, fixtures, quote, section, setting, tree, urlencode  # noqa: E402

import harness  # noqa: E402
import shapes  # noqa: E402

harness.RECORD["pushes"] = False

PATH = "/api/tls-options"
SHOWN = ("minVersion", "maxVersion", "sniStrict", "cipherSuites", "curvePreferences", "alpnProtocols")
CIPHER, CURVES = "TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384", ["X25519MLKEM768", "X25519"]


def rows(tag, st, files, caller="session", script=None, agent=False, query=""):
    case(tag, st, files, "GET", PATH + query, None, None, caller, script=script, agent=agent)


def save(tag, st, files, body, caller="session", script=None, agent=False, query="", raw=None):
    case(tag, st, files, "POST", PATH + query, raw if raw is not None else json.dumps(body, ensure_ascii=False), JSON, caller, script=script, agent=agent)


def delete(tag, st, files, name, caller="session", script=None, agent=False, **query):
    case(tag, st, files, "DELETE", f"{PATH}/{quote(name, safe='')}" + ("?" + urlencode(query) if query else ""), None, None, caller, script=script, agent=agent)


def texts(v):
    return [v] if isinstance(v, str) else v if isinstance(v, list) else []


def form(profile, name, new=None, **changes):
    p = profile if isinstance(profile, dict) else {}
    auth = p.get("clientAuth") if isinstance(p.get("clientAuth"), dict) else {}
    body = {"name": new or name, "originalName": name, "configFile": "", "minVersion": str(p.get("minVersion") or ""), "maxVersion": str(p.get("maxVersion") or ""), "sniStrict": bool(p.get("sniStrict")),
            "cipherSuites": texts(p.get("cipherSuites")), "curvePreferences": texts(p.get("curvePreferences")), "alpnProtocols": texts(p.get("alpnProtocols")), "clientAuthType": str(auth.get("clientAuthType") or ""), "clientAuthCAs": texts(auth.get("caFiles")), "server": ""}
    body.update(changes)
    return json.loads(json.dumps(body, default=str))


CHANGES = {"same": {}, "min": {"minVersion": "VersionTLS13", "maxVersion": ""}, "clear": {"minVersion": "", "cipherSuites": [], "sniStrict": False}, "sni": {"sniStrict": True}, "lists": {"cipherSuites": [CIPHER], "curvePreferences": CURVES, "alpnProtocols": ["h2", "http/1.1"]}, "auth": {"clientAuthType": "RequireAndVerifyClientCert", "clientAuthCAs": ["/certs/a.pem", " /certs/b.pem "]},
           "no-auth": {"clientAuthType": "NoClientCert"}, "auth-type": {"clientAuthType": "VerifyClientCertIfGiven"}, "no-files": {"clientAuthCAs": []}, "max": {"maxVersion": "VersionTLS12"}}
MAIN = """http:
  routers:
    web: {rule: a, service: s, tls: {options: strict}}
    api:
      rule: b
      service: s
      tls:
        certResolver: le
        options: "strict@file"
    plain: {rule: c, service: s, tls: {}}
    old: {rule: d, service: s, tls: {options: basic}}
tcp:
  routers:
    db: {rule: e, service: s, tls: {options: 'strict'}}
tls:
  options:
    strict:
      minVersion: "VersionTLS12"
      sniStrict: true
      cipherSuites:
        - TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384
        - 'TLS_AES_128_GCM_SHA256'
      curvePreferences: [X25519, "CurveP256"]
      disableSessionTickets: true
      clientAuth:
        caFiles:
          - /certs/ca.pem
      future: {a: [1, 1.50], b: 'x'}
    basic: {minVersion: VersionTLS10, maxVersion: VersionTLS12, alpnProtocols: [h2], clientAuth: {clientAuthType: RequestClientCert, caFiles: ['/a.pem'], more: 1}}
    empty: {}
    nothing:
    unused: {minVersion: VersionTLS13}
  certificates:
    - {certFile: /a, keyFile: /b}
"""
OTHER = "http:\n  routers:\n    far: {rule: x, service: s, tls: {options: strict}}\ntls:\n  options:\n    second: {minVersion: VersionTLS12, clientAuth: {caFiles: ['/c.pem']}}\n"
FILES = {"main": MAIN, "crlf": MAIN.replace("\n", "\r\n"), "notes": MAIN.replace("    strict:\n", "    # strong\n    strict:  # main\n").replace("      sniStrict: true\n", "      sniStrict: true  # why\n\n"), "templates": MAIN.replace("rule: a", "rule: '{{ x }}'").replace("/certs/ca.pem", "{{ env \"CA\" }}"), "empty": "", "text": "text\n", "broken": "tls: [\n", "dup": MAIN + "tls: {}\n",
         "null-tls": "tls:\n", "null-options": "tls:\n  options:\n", "no-options": "tls: {certificates: []}\n", "flow": "{tls: {options: {strict: {minVersion: VersionTLS12}, unused: {}}}, http: {routers: {r: {tls: {options: strict}}}}}\n", "types": "tls:\n  options:\n    strict: {minVersion: 1.2, maxVersion: null, sniStrict: 'yes', cipherSuites: abc, curvePreferences: [5, X25519], alpnProtocols: null, clientAuth: []}\n    unused: {clientAuth: {clientAuthType: 5, caFiles: /x.pem}}\n",
         "list-profile": "tls: {options: {strict: [a]}}\n", "anchors": MAIN.replace("future: {a", "future: &f {a")}
for fname, text in FILES.items():
    for layout in ("single", "multi", "dir"):
        st, fl, t = setting(layout), tree(layout, text, OTHER), f"f-{fname}"
        profiles = section(text, "tls", "options")
        rows(f"{t}-list", st, fl)
        save(f"{t}-new", st, fl, form({}, "", "fresh", **CHANGES["auth"], minVersion="VersionTLS12"))
        save(f"{t}-new-lists", st, fl, form({}, "", "fresh", **CHANGES["lists"]))
        if layout != "single":
            save(f"{t}-new-b", st, fl, form({}, "", "fresh", sniStrict=True, configFile="b.yml"))
        for name in ("strict", "basic", "empty", "nothing", "unused"):
            cf = {} if layout == "single" else {"configFile": "dynamic.yml"}
            for ctag, change in CHANGES.items() if layout == "single" else (("same", {}), ("min", CHANGES["min"])):
                save(f"{t}-edit-{name}-{ctag}", st, fl, form(profiles.get(name), name, **cf, **change))
            save(f"{t}-rename-{name}", st, fl, form(profiles.get(name), name, "renamed", **cf))
            save(f"{t}-rename-min-{name}", st, fl, form(profiles.get(name), name, "renamed", **cf, **CHANGES["min"]))
            delete(f"{t}-del-{name}", st, fl, name, **cf)
        if layout == "multi":
            save(f"{t}-move", st, fl, form(profiles.get("strict"), "strict", configFile="b.yml"))
            save(f"{t}-move-back", st, fl, form({"minVersion": "VersionTLS12", "clientAuth": {"caFiles": ["/c.pem"]}}, "second", configFile="dynamic.yml"))
            delete(f"{t}-del-second", st, fl, "second", configFile="b.yml")
for v, text in fixtures().items():
    for layout in ("single", "multi", "dir"):
        st, fl = setting(layout), tree(layout, text, OTHER)
        rows(f"fx-{v}-list", st, fl)
        save(f"fx-{v}-new", st, fl, form({}, "", "fresh", **CHANGES["lists"]))
        for name, p in list(section(text, "tls", "options").items())[:2]:
            save(f"fx-{v}-edit-{name}", st, fl, form(p, name))
            save(f"fx-{v}-rename-{name}", st, fl, form(p, name, "renamed", **CHANGES["min"]))
            delete(f"fx-{v}-del-{name}", st, fl, name)
for sname, text in shapes.CONFIGS.items():
    st, fl = setting("single"), tree("single", text)
    rows(f"shape-{sname}-list", st, fl)
    save(f"shape-{sname}-new", st, fl, form({}, "", "fresh", minVersion="VersionTLS12"))

ST, FL = setting("single"), tree("single", MAIN)
for caller in ("anon", "key", "badkey", "session", "session-nocsrf", "stale", "german"):
    rows("as-list", ST, FL, caller)
    save("as-new", ST, FL, form({}, "", "fresh", minVersion="VersionTLS12"), caller)
    save("as-bad", ST, FL, form({}, "", "fresh", minVersion="x"), caller)
    delete("as-del", ST, FL, "unused", caller)
    delete("as-used", ST, FL, "basic", caller)
for tag, body in {"empty": {}, "no-name": {"name": " "}, "only-name": {"name": "fresh"}, "number": {"name": 5}, "cipher-text": {"name": "a", "cipherSuites": f"{CIPHER}, {CIPHER}\nTLS_AES_128_GCM_SHA256"}, "cipher-bad": {"name": "a", "cipherSuites": ["x" * 100]}, "cipher-map": {"name": "a", "cipherSuites": {"a": 1}}, "cipher-numbers": {"name": "a", "cipherSuites": [1]}, "version-number": {"name": "a", "minVersion": 1.2}, "above": {"name": "a", "minVersion": "VersionTLS13", "maxVersion": "VersionTLS12"},
                  "stored-above": {"name": "basic", "originalName": "basic", "minVersion": "VersionTLS13"}, "auth-bad": {"name": "a", "clientAuthType": "y" * 100}, "auth-number": {"name": "a", "clientAuthType": 5}, "alpn-text": {"name": "a", "alpnProtocols": "h2"}, "alpn-odd": {"name": "a", "alpnProtocols": ["h2", " ", 5, "h2", None]}, "alpn-map": {"name": "a", "alpnProtocols": {"h2": 1}}, "cas-text": {"name": "a", "clientAuthType": "RequestClientCert", "clientAuthCAs": "/x.pem"}, "cas-only": {"name": "a", "clientAuthCAs": ["/x.pem"]},
                  "taken": {"name": "unused", "originalName": "", "minVersion": "VersionTLS12"}, "no-original": {"name": "strict", "minVersion": "VersionTLS13"}, "rename-taken": {"name": "unused", "originalName": "basic"}, "gone": {"name": "new", "originalName": "nothere", "sniStrict": True}, "hostile": {"name": "<b>x</b>"}, "name-at": {"name": "a@file"}, "name-yaml": {"name": "a: b # c"}, "name-null": {"name": "null"}, "marker": {"name": "a", "alpnProtocols": ["__TM_TEMPLATE_0__"]}, "template": {"name": "a", "alpnProtocols": ["{{ x }}"]},
                  "cf-bad": {"name": "a", "configFile": "../x.yml"}, "cf-own": {"name": "a", "configFile": "manager.yml"}, "cf-list": {"name": "a", "configFile": ["x"]}, "sni-text": {"name": "a", "sniStrict": "false"}, "sni-zero": {"name": "strict", "originalName": "strict", "sniStrict": 0}, "partial": {"name": "strict", "originalName": "strict", "maxVersion": "VersionTLS13"}, "unknown-server": {"name": "a", "server": "zz"}, "unicode": {"name": "caf\u00e9"}, "break": {"name": "a\nb"}}.items():
    save(f"b-{tag}", ST, FL, body)
for tag, raw in {"list": "[]", "list1": "[1]", "text": '"x"', "null": "null", "blank": "", "broken": "{"}.items():
    save(f"raw-{tag}", ST, FL, None, raw=raw)
delete("del-gone", ST, FL, "nope")
delete("del-bad-file", ST, FL, "unused", configFile="../x")
delete("del-traversal", ST, FL, "../unused")
delete("del-unknown-server", ST, FL, "unused", server="zz")
rows("list-unknown-server", ST, FL, query="?server=zz")
OFF = {"off": {"protocol": "http", "router": {"rule": "x", "service": "s", "tls": {"options": "unused"}}, "service": {}}}
OST = setting("single", "disabled_routes: " + json.dumps(OFF) + "\n")
save("off-rename", OST, FL, form({"minVersion": "VersionTLS13"}, "unused", "renamed"))
delete("off-del", OST, FL, "unused")
A_FILES = {"two": [("dynamic.yml", MAIN), ("b.yml", OTHER)], "one": [("only.yml", MAIN)], "templates": [("dynamic.yml", FILES["templates"]), ("b.yml", OTHER)], "notes": [("dynamic.yml", FILES["notes"])], "broken-b": [("dynamic.yml", MAIN), ("b.yml", "tls: [\n")], "broken": [("dynamic.yml", "tls: [\n")], "none": []}
S = {"server": "a1"}
P = section(MAIN, "tls", "options")
for tag, files in A_FILES.items():
    for single in ((True, False) if len(files) == 1 else (False,)):
        t, kw = f"ag-{tag}-{single}", {"script": agent_script(files, single=single), "agent": True}
        rows(f"{t}-list", ST, FL, query="?server=a1", **kw)
        save(f"{t}-new", ST, FL, form({}, "", "fresh", minVersion="VersionTLS12", **S), **kw)
        save(f"{t}-new-query", ST, FL, {"name": "fresh", "sniStrict": True}, query="?server=a1", **kw)
        save(f"{t}-new-cf", ST, FL, form({}, "", "fresh", minVersion="VersionTLS12", configFile="new.yml", **S), **kw)
        for name in ("strict", "unused"):
            save(f"{t}-edit-{name}", ST, FL, form(P[name], name, **CHANGES["max"] if name == "strict" else {}, **S), **kw)
            save(f"{t}-same-{name}", ST, FL, form(P[name], name, **S), **kw)
            save(f"{t}-rename-{name}", ST, FL, form(P[name], name, "renamed", **S), **kw)
            delete(f"{t}-del-{name}", ST, FL, name, **S, **kw)
rows("ag-down", ST, FL, query="?server=a1", script={}, agent=True)

NOTES = ["", "# note", "  # deeper", "      # far"]
for n in range(250):
    r = random.Random(n)
    out, chance = [], r.choice([0.03, 0.1, 0.25])
    for line in MAIN.rstrip("\n").split("\n"):
        while r.random() < chance / 2:
            out.append(r.choice(NOTES))
        out.append(line + (r.choice(["  # why", " # a: b"]) if r.random() < chance else ""))
    fl, t, name = tree("single", "\n".join(out) + "\n"), f"rnd-{n}", r.choice(["strict", "basic", "unused"])
    save(f"{t}-edit", ST, fl, form(P[name], name, **CHANGES[r.choice(list(CHANGES))]))
    save(f"{t}-rename", ST, fl, form(P[name], name, "renamed", **CHANGES[r.choice(["same", "lists", "auth"])]))
    save(f"{t}-new", ST, fl, form({}, "", "fresh", **CHANGES["auth"]))
    delete(f"{t}-del", ST, fl, "unused")
    rows(f"{t}-list", ST, fl)

finish()
