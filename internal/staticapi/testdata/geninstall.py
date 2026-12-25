import json
import os
import sys
from pathlib import Path

HERE = Path(__file__).resolve().parent
os.environ["TM_EDIT_VIEWS"], os.environ["TM_EDIT_OUT"] = "install", str(HERE)
sys.dont_write_bytecode = True
sys.path[:0] = [str(HERE.parents[1] / "routesapi" / "testdata"), str(HERE.parents[1] / "staticedit" / "testdata")]
from editviews import AGENT, JSON, agent_script, answer, case, finish, setting, tree  # noqa: E402

import docs  # noqa: E402
import harness  # noqa: E402

harness.RECORD["pushes"] = False

E = "experimental:\n  plugins:\n    bouncer: {moduleName: github.com/a/bouncer, version: v1.4.2}\n"
TWO = "plugins:\n  one: {moduleName: m/one, version: v1, settings: {envs: [A, 'B'], mounts: [], useUnsafe: true}}\n  two: {moduleName: m/two, version: 1.5, hash: abc}\n"
MW = "http:\n  middlewares:\n    crowdsec:\n      plugin:\n        bouncer:\n          enabled: true\n          list: [1, 2.50, null, 'x: y']\n          text: |\n            a\n            b\n"
DYN = "http:\n  routers:\n    web: {rule: a, service: web, middlewares: [auth]}\n  services: {web: {loadBalancer: {servers: [{url: 'http://w'}]}}}\n  middlewares:\n    # the login\n    auth: {basicAuth: {users: ['a:b']}}\n"


def install(tag, st, files, static, mw="", caller="session", script=None, agent=False, **more):
    body = {"static_yaml": static, "middleware_yaml": mw, **more}
    case(tag, st, files, "POST", "/api/plugins/install", json.dumps(body), JSON, caller, script=script, agent=agent)


def on(layout, static, dyn=DYN):
    return tree(layout, dyn, "http: {}\n") + ([] if static is None else [{"path": "traefik.yml", "file": static}])


ONE, DIR = setting("single"), setting("dir")
KNOWN = "log: {level: INFO}\nexperimental:\n  plugins:\n    bouncer:  # the bouncer\n      moduleName: github.com/a/bouncer\n      version: v1.0.0\n      hash: old\n      settings: {envs: [K]}\n    other: {moduleName: x, version: v1}\n  localPlugins:\n    mine: {moduleName: y}\n"
STATICS = docs.load() | {"known": KNOWN, "same": KNOWN.replace("v1.0.0", "v1.4.2"), "none": None, "null-experimental": "experimental:\nlog: {}\n", "null-plugins": "experimental:\n  plugins:\n", "text": "text\n", "broken": "a: [\n", "crlf": KNOWN.replace("\n", "\r\n"), "empty": ""}
for name, text in STATICS.items():
    install(f"st-{name}", ONE, on("single", text), E)
    install(f"st-{name}-two", ONE, on("single", text), TWO)
    install(f"st-{name}-mw", DIR, on("dir", text), E, MW)
for tag, dyn in {"note": DYN, "empty": "", "text": "text\n", "broken": "http: [\n", "flow": "{http: {middlewares: {a: {compress: {}}}}}\n", "tcp": "tcp: {routers: {}}\n", "null": "http:\n  middlewares:\n", "templates": DYN.replace("rule: a", "rule: '{{ env \"R\" }}'")}.items():
    for file in ("", "dynamic.yml", "new", "b.yml", "nope/x.yml", "../x.yml", "/etc/x.yml", "manager.yml"):
        install(f"mw-{tag}-{file}", DIR, on("dir", KNOWN, dyn), E, MW, middleware_file=file)
SNIPPETS = {"auth-taken": MW.replace("crowdsec", "auth"), "auth-same": "http: {middlewares: {auth: {basicAuth: {users: ['a:b']}}}}\n", "bare": "middlewares:\n  m: {plugin: {bouncer: {}}}\n  n: {plugin: {bouncer: {k: 5}}}\n", "template": MW.replace("true", "'{{ x }}'"), "escaped": MW.replace("true", "\"\\x7b\\x7b x }}\""), "broken": "http: [",
            "tcp": "tcp: {middlewares: {t: {ipAllowList: {}}}}\n", "none": "http: {}\n", "list": "- a\n", "name": MW.replace("crowdsec", "a@b"), "many": MW + "    second: {plugin: {bouncer: {a: 1}}}\n"}
for tag, mw in SNIPPETS.items():
    install(f"sn-{tag}", DIR, on("dir", KNOWN), E, mw)
    install(f"sn-single-{tag}", ONE, on("single", KNOWN), E, mw)
for tag, static in {"empty": "", "broken": "a: [", "list": "- a", "none": "log: {}", "no-map": "plugins: {a: b}", "name": "plugins: {'a@b': {moduleName: x}}", "bare": TWO, "no-module": "plugins: {a: {}}", "numbers": "plugins: {a: {moduleName: 5, version: 1.50}}", "empty-settings": "plugins: {bouncer: {moduleName: github.com/a/bouncer, version: v1.0.0, settings: {}, hash: ''}}", "local": "experimental: {localPlugins: {a: {moduleName: x}}}"}.items():
    install(f"in-{tag}", ONE, on("single", KNOWN), static)
for caller in ("anon", "key", "badkey", "session", "session-nocsrf", "stale", "german"):
    install("as", DIR, on("dir", KNOWN), E, MW, caller)
    install("as-bad", DIR, on("dir", KNOWN), "", MW, caller)
for tag, body in {"list": "[]", "text": '"x"', "null": "null", "blank": "", "number": '{"static_yaml": 5}', "mw-list": '{"static_yaml": "plugins: {a: {}}", "middleware_yaml": [1]}', "form": "static_yaml=x"}.items():
    case(f"body-{tag}", ONE, on("single", KNOWN), "POST", "/api/plugins/install", body, "application/x-www-form-urlencoded" if tag == "form" else JSON, "session")
A = {"server": "a1"}
GS, PS = f"GET {AGENT}/api/static", f"POST {AGENT}/api/static"
OK = {"status": 200, "headers": {"Content-Type": JSON}, "body": "{\"ok\": true}"}
AFILES = [("dynamic.yml", DYN), ("b.yml", "http: {}\n")]
for tag, (more, files) in {"ok": ({}, AFILES), "no-static": ({GS: {"status": 404, "body": "{}"}}, AFILES), "refused": ({PS: {"status": 403, "body": "{}"}}, AFILES), "down": ({GS: {"raise": "refused"}}, AFILES), "broken-b": ({}, [("dynamic.yml", DYN), ("b.yml", "http: [\n")]), "templates": ({}, [("dynamic.yml", DYN.replace("rule: a", "rule: '{{ r }}'"))]),
                           "empty": ({}, []), "post-down": ({f"POST {AGENT}/api/configs": {"status": 500}}, AFILES)}.items():
    script = agent_script(files, {GS: answer({"content": KNOWN}), PS: OK} | more)
    for mtag, mw in {"static": "", "mw": MW, "taken": SNIPPETS["auth-taken"]}.items():
        install(f"ag-{tag}-{mtag}", ONE, on("single", KNOWN), E, mw, script=script, agent=True, **A)
        install(f"ag-{tag}-{mtag}-file", ONE, on("single", KNOWN), E, mw, script=script, agent=True, middleware_file="dynamic.yml", **A)
ONLY = [("routes.yml", DYN)]
for tag, single in {"one": True, "one-old": None, "one-folder": False}.items():
    script = agent_script(ONLY, {GS: answer({"content": KNOWN}), PS: OK}, single=single)
    for mtag, mw in {"mw": MW, "taken": SNIPPETS["auth-taken"]}.items():
        for ftag, file in {"": {}, "-new": {"middleware_file": "new.yml"}, "-real": {"middleware_file": "routes.yml"}}.items():
            install(f"ag-{tag}-{mtag}{ftag}", ONE, on("single", KNOWN), E, mw, script=script, agent=True, **file, **A)
script = agent_script([("dynamic.yml", DYN), ("b.yml", "http: {}\n")], {GS: answer({"content": KNOWN}), PS: OK} | {f"POST {AGENT}/api/configs": {"status": 500}})
install("ag-dots", ONE, on("single", KNOWN), E, MW, script=script, agent=True, middleware_file="..", **A)
install("ag-path", ONE, on("single", KNOWN), E, MW, script=script, agent=True, middleware_file="/etc/x", **A)
install("ag-unknown", ONE, on("single", KNOWN), E, MW, script={}, agent=True, server="zz")

finish()
