import json
import os
import random
import sys
from pathlib import Path

os.environ["TM_EDIT_VIEWS"] = "middleware"
sys.path.insert(0, str(Path(__file__).resolve().parent))
sys.dont_write_bytecode = True
from editviews import AGENT, CSRF, FORM, MP, agent_script, answer, case, finish, fixtures, multipart, quote, section, setting, tree, urlencode  # noqa: E402

import shapes  # noqa: E402

RL = "rateLimit:\n  average: 100\n  burst: 50"
AUTH = "basicAuth:\n  users:\n    - \"admin:$2y$05$a/b.c\"\n"
ALLOW = "ipAllowList:\n  sourceRange: [10.0.0.0/8, \"::1/128\"]\n"
T = "http://traefik:8080"
HU, TU = f"{T}/api/http/middlewares?per_page=1000", f"{T}/api/tcp/middlewares?per_page=1000"
QUIET = {HU: answer([]), TU: answer([])}


def fields(name, content=RL, **kw):
    base = {"middlewareName": name, "middlewareContent": content, "isMwEdit": "false", "originalMwId": "", "originalMwProtocol": "", "mwProtocol": "http", "configFile": ""}
    base.update(kw)
    return base


def save(tag, st, files, form, caller="fetch", **kw):
    case(tag, st, files, "POST", "/save-middleware", urlencode(form), FORM, caller, **kw)


def edit(old, name=None, content=RL, proto="http", **kw):
    return fields(name or old, content, isMwEdit="true", originalMwId=old, originalMwProtocol=proto, **{"mwProtocol": proto, **kw})


def delete(tag, st, files, name, form=None, caller="fetch", script=None, **kw):
    case(tag, st, files, "POST", "/delete-middleware/" + quote(name, safe=""), urlencode(form or {}), FORM, caller, script=QUIET if script is None else script, **kw)


OTHER = ("http:\n  routers:\n    lan:\n      rule: Host(`lan`)\n      service: lan\n      middlewares: [\"compress\", 'lan-only', rate-limit]\n"
         "  services:\n    lan: {loadBalancer: {servers: [{url: 'http://lan'}]}}\n  middlewares:\n    lan-only: {ipAllowList: {sourceRange: [10.0.0.0/8]}}\n")
BODIES = {"rl": RL, "auth": AUTH, "allow": ALLOW, "types": "x:\n  a: 1e3\n  b: 010\n  c: 0x10\n  d: ~\n  e: true\n  f: 'it''s'\n  g: \"a: b\"\n  h: []\n  i: {}\n  j: [1, [2, {k: v}]]\n  k: ''\n  l: '5'\n  m: 1.50\n  n: -0.0\n",
          "text": "headers:\n  customResponseHeaders:\n    A: |\n      one\n      two\n    B: >-\n      x\n      y\n    C: \"tab\\there\"\n    D: caf\u00e9 \U0001f389\n    E: '{{ env \"X\" }}'\n    F: 'long " + "word " * 40 + "'\n",
          "block-http": "http:\n  middlewares:\n    other:\n      compress: {}\n", "block-tcp": "tcp:\n  middlewares:\n    other:\n      " + ALLOW.replace("\n", "\n      ").rstrip() + "\n"}


def walk(tag, layout, text, other=None):
    st, files = setting(layout), tree(layout, text, other)
    defs = [("http", n) for n in section(text, "http", "middlewares")][:4] + [("tcp", n) for n in section(text, "tcp", "middlewares")][:2]
    save(f"{tag}-new", st, files, fields("fresh"))
    save(f"{tag}-new-tcp", st, files, fields("fresh", ALLOW, mwProtocol="tcp"))
    if layout != "single":
        save(f"{tag}-new-b", st, files, fields("fresh", configFile="b.yml"))
    if layout == "dir":
        save(f"{tag}-new-file", st, files, fields("fresh", configFile="new"))
    for proto, name in defs:
        name = str(name)
        body = RL if proto == "http" else "inFlightConn: {amount: 5}"
        cf = {} if layout == "single" else {"configFile": "dynamic.yml"}
        save(f"{tag}-edit-{proto}-{name}", st, files, edit(name, content=body, proto=proto, **cf))
        save(f"{tag}-rename-{proto}-{name}", st, files, edit(name, "renamed", body, proto, **cf))
        if layout == "multi":
            save(f"{tag}-move-{proto}-{name}", st, files, edit(name, content=body, proto=proto, configFile="b.yml"))
        delete(f"{tag}-delete-{proto}-{name}", st, files, name, cf)
        delete(f"{tag}-force-{proto}-{name}", st, files, name, {**cf, "force": "true"}, script={})
        delete(f"{tag}-force-any-{proto}-{name}", st, files, name, {"force": "1"}, script={})


for v, text in fixtures().items():
    for layout in ("single", "multi", "dir"):
        walk(f"fx-{v}", layout, text, OTHER)
for sname, text in shapes.CONFIGS.items():
    walk(f"shape-{sname}", "single", text)

MAIN = ("http:\n  routers:\n    web:\n      rule: Host(`w`)\n      service: web\n      middlewares:\n        - gzip\n        - \"limit\"\n        - gzip@docker\n"
        "    quoted: {rule: Host(`q`), service: web, middlewares: ['gzip', limit@file, \"hdr\"]}\n    only: {rule: Host(`o`), service: web, middlewares: [gzip]}\n"
        "    none: {rule: Host(`n`), service: web}\n    empty: {rule: Host(`e`), service: web, middlewares: []}\n"
        "  services:\n    web: {loadBalancer: {servers: [{url: 'http://w'}]}}\n"
        "  middlewares:\n    gzip:\n      compress: {}\n    limit: {rateLimit: {average: 5}}\n    'hdr':\n      headers: {customRequestHeaders: {X-A: \"b\"}}\n    unused: {stripPrefix: {prefixes: [/x]}}\n    guard: {basicAuth: {users: ['a:b']}}\n"
        "tcp:\n  routers:\n    db: {rule: HostSNI(`*`), service: db, middlewares: [conns]}\n  services:\n    db: {loadBalancer: {servers: [{address: 'x:1'}]}}\n"
        "  middlewares:\n    conns: {inFlightConn: {amount: 3}}\n    allow: {ipAllowList: {sourceRange: [10.0.0.0/8]}}\n"
        "tls:\n  options:\n    modern: {minVersion: VersionTLS13}\n")
FILES = {
    "main": MAIN, "crlf": MAIN.replace("\n", "\r\n"), "note-below": MAIN + "# end\n", "note-above": "# top\n" + MAIN, "note-tls": MAIN.replace("tls:\n", "tls:\n  # keep\n"),
    "note-inside": MAIN.replace("compress: {}\n", "compress: {} # why\n"), "templates": MAIN.replace("Host(`w`)", "Host(`{{ env \"D\" }}`)").replace("X-A: \"b\"", "X-A: \"{{ env `A` }}\""),
    "template-name": MAIN.replace("    unused:", "    '{{ env \"N\" }}-mw':"), "empty": "", "braces": "{}\n", "null-http": "http:\n", "null-mws": "http:\n  middlewares:\ntcp:\n", "text": "just text\n", "list": "- a\n",
    "flow": "{http: {routers: {web: {rule: a, service: s, middlewares: [gzip, limit]}}, middlewares: {gzip: {compress: {}}, limit: {rateLimit: {average: 1}}}}}\n",
    "json": json.dumps({"http": {"routers": {"web": {"rule": "a", "middlewares": ["gzip", "x"]}}, "middlewares": {"gzip": {"compress": {}}}}}, indent=2), "anchors": "x: &l [gzip, limit]\n" + MAIN.replace("[gzip]", "*l"),
    "dup": MAIN + "http: {}\n", "broken": "http: [\n", "only-mw": "http:\n  middlewares:\n    gzip: {compress: {}}\n", "indent": MAIN.replace("      middlewares:\n        - gzip\n        - \"limit\"\n        - gzip@docker\n", "      middlewares:\n      - gzip\n      - \"limit\"\n"),
    "chain": MAIN.replace("    guard:", "    both: {chain: {middlewares: [gzip, 'limit']}}\n    guard:"), "bool-ref": MAIN.replace("[gzip]", "[true, 5]"),
}
for fname, text in FILES.items():
    for layout in ("single", "multi"):
        st, files = setting(layout), tree(layout, text, OTHER)
        t = f"f-{fname}"
        for bname, body in BODIES.items():
            save(f"{t}-new-{bname}", st, files, fields("fresh", body))
            if bname != "block-tcp":
                save(f"{t}-edit-{bname}", st, files, edit("gzip", content=body))
        save(f"{t}-edit-quoted-key", st, files, edit("hdr"))
        save(f"{t}-rename", st, files, edit("gzip", "zip"))
        save(f"{t}-rename-limit", st, files, edit("limit", "slow", "rateLimit: {average: 9}"))
        save(f"{t}-rename-unused", st, files, edit("unused", "still"))
        save(f"{t}-rename-odd", st, files, edit("limit", "5"))
        save(f"{t}-rename-space", st, files, edit("limit", "a b # c"))
        save(f"{t}-edit-gone", st, files, edit("nothere"))
        save(f"{t}-rename-gone", st, files, edit("nothere", "there"))
        save(f"{t}-taken", st, files, fields("gzip"))
        save(f"{t}-rename-taken", st, files, edit("limit", "gzip"))
        save(f"{t}-edit-tcp", st, files, edit("conns", content="inFlightConn: {amount: 9}", proto="tcp"))
        save(f"{t}-rename-tcp", st, files, edit("conns", "conns2", "inFlightConn: {amount: 9}", "tcp"))
        save(f"{t}-to-tcp", st, files, edit("unused", content=ALLOW, mwProtocol="tcp"))
        save(f"{t}-to-http", st, files, edit("allow", content=ALLOW, proto="tcp", mwProtocol="http"))
        save(f"{t}-to-tcp-block", st, files, edit("unused", content=BODIES["block-tcp"]))
        save(f"{t}-to-tcp-used", st, files, edit("gzip", content=ALLOW, mwProtocol="tcp"))
        for cf in ("dynamic.yml", "b.yml", "nope.yml", "../x.yml", "manager.yml", "<CFG>/dynamic.yml"):
            save(f"{t}-cf-new-{cf}", st, files, fields("fresh", configFile=cf))
            save(f"{t}-cf-edit-{cf}", st, files, edit("gzip", configFile=cf))
        for name in ("gzip", "limit", "hdr", "unused", "guard", "conns", "allow", "nothere", "gzip@file", "gzip@docker", "both", "{{ env \"N\" }}-mw"):
            delete(f"{t}-del-{name}", st, files, name)
            delete(f"{t}-del-force-{name}", st, files, name, {"force": "true"}, script={})
        for cf in ("dynamic.yml", "b.yml", "nope.yml"):
            delete(f"{t}-del-cf-{cf}", st, files, "unused", {"configFile": cf})
            delete(f"{t}-del-cf-force-{cf}", st, files, "limit", {"configFile": cf, "force": "yes"}, script={})

ST, FL = setting(), tree("single", MAIN)
for caller in ("fetch", "fetch-key", "fetch-nocsrf", "fetch-german", "fetch-anon", "session", "key", "anon", "stale", "badkey"):
    save("as-new", ST, FL, fields("fresh"), caller)
    save("as-bad", ST, FL, fields(""), caller)
    save("as-rename", ST, FL, edit("gzip", "zip"), caller)
    delete("as-del", ST, FL, "unused", caller=caller)
    delete("as-used", ST, FL, "gzip", caller=caller)
    delete("as-force", ST, FL, "gzip", {"force": "true"}, caller, script={})
for name in ("", " ", ".", "..", "a/b", "a@b", "a,b", "a:b", "{x}", "x" * 100, "x" * 101, "caf\u00e9", " pad ", "a\tb", "a\x7f", "<b>", "null", "true", "5", "1e3", "~", "- a", "# x", "'q'", "*a", "a\u00a0b", "\U0001f389", "=", "<<", "2026-01-02", "0x10"):
    save(f"name-{name!r}", ST, FL, fields(name))
    save(f"rename-{name!r}", ST, FL, edit("gzip", name))
    if name.strip(" ./"):
        delete(f"del-{name!r}", ST, FL, name)
for tag, body in {"empty": "", "blank": " \n ", "null": "null", "list": "[a]", "text": "text", "udp": "udp:\n  middlewares: {a: {b: 1}}", "two": "http:\n  middlewares: {a: {b: 1}, c: {d: 1}}", "both": "http:\n  middlewares: {a: {b: 1}}\ntcp: {}",
                  "none": "http:\n  middlewares: {a: }", "no-mws": "http: {}", "tcp-bad": "tcp:\n  middlewares: {a: {compress: {}}}", "broken": "a: [", "dup": "a: 1\na: 2", "anchor": "a: &x 1\nb: *x", "tag": "a: !!str 5", "date": "a: 2026-01-02", "marker": "a: __TM_TEMPLATE_0__", "note": "# x\nrateLimit: # y\n  average: 1\n",
                  "cr": "a: 1\r\nb: 2\r\n", "nel": "a: \"x\\x85y\"", "ls": "a: \"x\\u2028y\"", "nul": "a: \"\\0\"", "int-key": "5: a", "deep": "a: " + "[" * 40 + "]" * 40, "wide": "a: " + "w" * 5000}.items():
    save(f"body-{tag}", ST, FL, fields("fresh", body))
    save(f"body-tcp-{tag}", ST, FL, fields("fresh", body, mwProtocol="tcp"))
for tag, kw in {"proto-upper": {"mwProtocol": " HTTP "}, "proto-udp": {"mwProtocol": "udp"}, "proto-empty": {"mwProtocol": ""}, "orig-udp": {"originalMwProtocol": "udp"}, "orig-upper": {"originalMwProtocol": "Http"}, "orig-wrong": {"originalMwProtocol": "tcp"}, "edit-True": {"isMwEdit": "True"}, "edit-1": {"isMwEdit": "1"}, "orig-empty": {"originalMwId": ""}, "orig-pad": {"originalMwId": " gzip "}, "cf-pad": {"configFile": " dynamic.yml "}}.items():
    save(f"form-{tag}", ST, FL, {**edit("gzip"), **kw})
    save(f"form-new-{tag}", ST, FL, {**fields("fresh"), **kw})
save("form-minimal", ST, FL, {"middlewareName": "fresh", "middlewareContent": RL})
save("form-edit-minimal", ST, FL, {"middlewareName": "gzip", "middlewareContent": RL, "isMwEdit": "true", "originalMwId": "gzip"})
save("form-edit-tcp-minimal", ST, FL, {"middlewareName": "allow", "middlewareContent": ALLOW, "isMwEdit": "true", "originalMwId": "allow"})
for tag, form in {"new": fields("fresh"), "new-text": fields("fresh", BODIES["text"]), "edit": edit("gzip"), "rename": edit("gzip", "zip")}.items():
    case(f"mp-{tag}", ST, FL, "POST", "/save-middleware", multipart([("csrf_token", CSRF)] + list(form.items())), MP, "fetch-nocsrf")
    case(f"mp-notoken-{tag}", ST, FL, "POST", "/save-middleware", multipart(list(form.items())), MP, "fetch-nocsrf")
    case(f"query-{tag}", ST, FL, "POST", "/save-middleware?agent_id=a1", urlencode(form), FORM)
    case(f"json-{tag}", ST, FL, "POST", "/save-middleware", json.dumps(form), "application/json")
for tag, form in {"plain": {}, "cf": {"configFile": "dynamic.yml"}, "force": {"force": "true"}, "force-no": {"force": "0"}, "force-pad": {"force": " YES "}}.items():
    for name in ("unused", "gzip"):
        case(f"mpdel-{tag}-{name}", ST, FL, "POST", f"/delete-middleware/{name}", multipart([("csrf_token", CSRF)] + list(form.items())), MP, "fetch-nocsrf", script=QUIET)

LIVE = [{"name": "unused@file", "usedBy": ["web@docker", "web@file", "z@docker", "web@docker"]}, {"name": "gzip@file", "usedBy": ["c@docker"]}, {"name": "limit@docker", "usedBy": ["d@docker"]}]
for tag, script in {"up": {HU: answer(LIVE), TU: answer([])}, "tcp": {HU: answer([]), TU: answer(LIVE)}, "none": QUIET, "down": {HU: {"raise": "refused"}, TU: {"raise": "refused"}}, "s500": {HU: {"status": 500}, TU: answer([])}, "object": {HU: answer({"a": 1}), TU: answer(None)},
                    "odd": {HU: answer([1, None, {"name": 5}, {"name": "unused@file"}, {"name": "unused@file", "usedBy": None}]), TU: answer([])}, "nan": {HU: answer([]) | {"body": "[NaN]"}, TU: answer([])}}.items():
    for name in ("unused", "gzip", "allow", "limit", "nothere"):
        delete(f"live-{tag}-{name}", ST, FL, name, script=script)

OFF = {"off": {"protocol": "http", "router": {"rule": "x", "service": "web", "middlewares": ["hdr"]}, "service": {}}, "agent_a1::far": {"protocol": "http", "router": {"middlewares": ["unused"]}}}
OFF_ST = setting(extra="disabled_routes: " + json.dumps(OFF) + "\n")
for name in ("unused", "gzip", "hdr"):
    save(f"off-rename-{name}", OFF_ST, FL, edit(name, "zip"))
    delete(f"off-del-{name}", OFF_ST, FL, name)
    delete(f"off-force-{name}", OFF_ST, FL, name, {"force": "true"}, script={})
save("push-new", setting(extra="git_backup_enabled: true\ngit_backup_auto_push: true\ngit_backup_repo: https://x/y.git\n"), FL, fields("fresh"))

A_FILES = {"two": [("dynamic.yml", MAIN), ("b.yml", OTHER)], "templates": [("dynamic.yml", FILES["templates"]), ("b.yml", OTHER.replace("Host(`lan`)", "Host({{ x }})"))], "one": [("dynamic.yml", MAIN)], "other-name": [("only.yml", MAIN)],
           "broken-b": [("dynamic.yml", MAIN), ("b.yml", "http: [\n")], "list-b": [("dynamic.yml", MAIN), ("b.yml", "- a\n")], "broken": [("dynamic.yml", "a: [\n"), ("b.yml", OTHER)], "list": [("dynamic.yml", "- a\n"), ("b.yml", OTHER)], "none": [],
           "crlf": [("dynamic.yml", FILES["crlf"]), ("b.yml", OTHER)], "notes": [("dynamic.yml", FILES["note-tls"]), ("b.yml", "# x\n" + OTHER)]}
A_LIVE = {f"GET {AGENT}/api/traefik/middlewares": answer({"http": LIVE, "tcp": []})}
A = {"agent_id": "a1"}
for tag, files in A_FILES.items():
    for single in ((False, None, True) if len(files) == 1 else (False,)):
        t = f"ag-{tag}-{single}"
        script = agent_script(files, {f"GET {AGENT}/api/traefik/middlewares": answer({"http": [], "tcp": []})}, **({"single": single}))
        if single is None:
            body = json.loads(script[f"GET {AGENT}/api/configs"]["body"])
            del body["single"]
            script[f"GET {AGENT}/api/configs"]["body"] = json.dumps(body)
        kw = {"script": script, "agent": True}
        save(f"{t}-new", ST, FL, {**fields("fresh"), **A}, **kw)
        save(f"{t}-new-cf", ST, FL, {**fields("fresh", BODIES["text"], configFile="new.yml"), **A}, **kw)
        save(f"{t}-edit", ST, FL, {**edit("gzip", configFile="dynamic.yml"), **A}, **kw)
        save(f"{t}-rename", ST, FL, {**edit("gzip", "zip", configFile="dynamic.yml"), **A}, **kw)
        save(f"{t}-rename-unused", ST, FL, {**edit("unused", "zip", configFile="dynamic.yml"), **A}, "fetch-german", **kw)
        save(f"{t}-to-tcp", ST, FL, {**edit("unused", content=ALLOW, mwProtocol="tcp", configFile="dynamic.yml"), **A}, **kw)
        save(f"{t}-taken", ST, FL, {**fields("gzip"), **A}, **kw)
        for name in ("unused", "gzip", "limit", "conns", "nothere"):
            delete(f"{t}-del-{name}", ST, FL, name, A, **kw)
            delete(f"{t}-force-{name}", ST, FL, name, {**A, "configFile": "dynamic.yml", "force": "true"}, **kw)
for tag, more in {"live": A_LIVE, "live-down": {f"GET {AGENT}/api/traefik/middlewares": {"raise": "refused"}}, "live-502": {f"GET {AGENT}/api/traefik/middlewares": {"status": 502, "body": "{}"}}, "live-text": {f"GET {AGENT}/api/traefik/middlewares": {"status": 200, "body": "<html>"}},
                  "get-down": {f"GET {AGENT}/api/configs": {"raise": "refused"}}, "get-403": {f"GET {AGENT}/api/configs": {"status": 403, "reason": "Forbidden"}}, "post-500": {f"POST {AGENT}/api/configs": {"status": 500, "reason": "x"}}, "post-302": {f"POST {AGENT}/api/configs": {"status": 302}}, "post-down": {f"POST {AGENT}/api/configs": {"raise": "refused"}}}.items():
    kw = {"script": agent_script(A_FILES["two"], more), "agent": True}
    save(f"ag-{tag}-new", ST, FL, {**fields("fresh"), **A}, **kw)
    delete(f"ag-{tag}-del", ST, FL, "unused", A, **kw)
    delete(f"ag-{tag}-used", ST, FL, "gzip", A, **kw)
save("ag-unknown-new", ST, FL, {**fields("fresh"), "agent_id": "zz"}, script={}, agent=True)
delete("ag-unknown-del", ST, FL, "unused", {"agent_id": "zz"}, script={}, agent=True)

NOTES = ["", "# note", "  # deeper", "      # far", "\t"]


def noisy(r, lines, chance):
    out = []
    for line in lines:
        while r.random() < chance / 2:
            out.append(r.choice(NOTES[:4]))
        out.append(line + (r.choice(["  # why", " # a: b"]) if r.random() < chance and not line.rstrip().endswith(("|", ">-")) else ""))
    return out


def rnd_mws(r, names):
    out = []
    for n in names:
        body = r.choice(["compress: {}", "rateLimit: {average: 5, burst: 2}", "stripPrefix:\n        prefixes:\n          - /a\n          - '/b'", "headers:\n        customRequestHeaders:\n          X-A: \"b\"\n        frameDeny: true",
                         "forwardAuth:\n        address: http://a\n        trustForwardHeader: true\n      other: 1", "headers:\n        text: |\n          one\n          two"])
        key = r.choice([n, n, f"'{n}'"])
        if r.random() < 0.25 and "\n" not in body:
            out.append(f"    {key}: {{{body}}}")
        else:
            out += [f"    {key}:"] + ("      " + body).split("\n")
    return out


def rnd_config(r):
    names = r.sample(["alpha", "beta", "gamma", "delta"], r.randint(1, 4))
    routers = []
    for n in r.sample(["web", "app", "api"], r.randint(1, 3)):
        mws = r.sample(names + ["zed"], r.randint(0, min(3, len(names) + 1)))
        rows = ["      rule: Host(`x`)", "      service: web"]
        if mws:
            style = r.choice(["block", "flow", "indent"])
            rows.insert(r.randint(0, 2), "      middlewares: [" + ", ".join(mws) + "]" if style == "flow" else "\n".join(["      middlewares:"] + [("        - " if style == "block" else "      - ") + r.choice([m, f'"{m}"', m + "@file"]) for m in mws]))
        routers += [f"    {n}:"] + "\n".join(rows).split("\n")
    parts = [["  routers:"] + routers, ["  middlewares:"] + rnd_mws(r, names), ["  services:", "    web:", "      loadBalancer:", "        servers:", "          - url: http://w"]]
    r.shuffle(parts)
    lines = ["http:"] + [x for p in parts for x in p]
    extra = [["tls:", "  options:", "    modern: {minVersion: VersionTLS12}"], ["tcp:", "  routers:", "    db: {rule: x, service: db}"]][: r.randint(0, 2)]
    for e in extra:
        lines = e + lines if r.random() < 0.5 else lines + e
    return "\n".join(noisy(r, lines, r.choice([0, 0.05, 0.15, 0.3]))) + "\n", names


for n in range(400):
    r = random.Random(n)
    text, names = rnd_config(r)
    fl, t, name = tree("single", text), f"rnd-{n}", r.choice(names)
    save(f"{t}-new", ST, fl, fields("fresh", r.choice(list(BODIES.values())[:3])))
    save(f"{t}-tcp", ST, fl, fields("fresh", ALLOW, mwProtocol="tcp"))
    save(f"{t}-edit", ST, fl, edit(name, content=r.choice([RL, "compress: {}", AUTH])))
    save(f"{t}-rename", ST, fl, edit(name, "renamed", RL))
    delete(f"{t}-force", ST, fl, name, {"force": "true"}, script={})
    delete(f"{t}-del", ST, fl, name)

finish()
