import gzip
import json
import os
import shutil
import sys
from pathlib import Path

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
os.environ["TM_VIEWS_PREFIX"] = "tm-mwsnippet-"
os.environ["TM_VIEWS_SECRET_KEY"] = "mwsnippet-corpus-secret-key-0123456789"
sys.path.insert(0, str(HERE.parents[1] / "viewtest"))

import harness  # noqa: E402
from harness import CFG, CSRF, NOW, TMP  # noqa: E402

from core import config, env  # noqa: E402

sys.path.insert(0, str(HERE.parents[1] / "ownfile" / "testdata"))

import ownform as ownfile  # noqa: E402

tm = harness.tm
tm.ACTIVE_CONFIG_DIR = env.ACTIVE_CONFIG_DIR = str(CFG)
tm._git_push_if_enabled = lambda *a, **k: None
tm.add_notification = lambda *a, **k: None
tm.create_backup = lambda *a, **k: None
harness.reset(harness.SETTINGS["normal"])
client = tm.app.test_client()
client.set_cookie("session", harness.cookie(harness.SESSIONS["auth"]))
HEADERS = {"X-CSRF-Token": CSRF, "X-Requested-With": "fetch"}
DYN, STATIC, OWN = CFG / "dynamic.yml", CFG / "traefik.yml", CFG / "plugin-middlewares.yml"


def stored(path, *keys):
    v = config.yaml_safe.load(path.read_text()) if path.exists() else None
    for k in keys:
        v = (v or {}).get(k)
    return None if v is None else ownfile.dumps(v)


FORMS = [t for t, _ in json.loads(gzip.decompress((HERE.parents[1] / "ownfile/testdata/load.json.gz").read_bytes()))]
KNOWN = set(FORMS)
SCALARS = [t for t in FORMS if t and "\n" not in t and f"- a: {t}\n  b: {t}\n" in KNOWN]
RL, AL = "rateLimit:\n  average: 10\n", "ipAllowList:\n  sourceRange: [10.0.0.0/8]\n"
SAVES = ["", "null", "{}", "[]", "[a]", "text", "5", "0", "false", "# x", "---", RL, AL, RL + AL, "compress: {}", "compress:", "a: 1\nb: 2", "rateLimit: [unclosed", "a: 1\na: 2", "a: 1\n---\nb: 2", "a: &x 1\nb: *x", "a: !!str 5",
         "a: 1e3\nb: 010\nc: 0x10\nd: 1.50\ne: 1_000\nf: -0\ng: ~", "# note\nrateLimit: # x\n  average: 1 # y\n", "5: a", "a:\n- 1\n- - 2\n  - b: c\n", "headers:\n  customResponseHeaders:\n    X-A: \"\"\n    X-B: 'it''s'\n", "a: |\n  one\n  two\nb: >-\n  x\n  y\n",
         "a: \"{{ env \\\"X\\\" }}\"", "a: caf\u00e9 \U0001f389", "\ta: 1", "a: \"\\u2028\"", "basicAuth: {users: [\"u:$2y$05$a/b.c\"]}", "inFlightConn: {amount: 1}", "ipWhiteList: {sourceRange: []}", "ipAllowList: {}\nother: 1", "http: 5", "a: 1\r\nb: 2\r\n"]
for w in ("http", "tcp", "udp"):
    SAVES += [f"{w}:\n  middlewares:\n    x:\n      ipAllowList: {{sourceRange: [a]}}\n", f"{w}:\n  middlewares:\n    x: {{rateLimit: {{average: 1}}}}\n", f"{w}:\n  middlewares:\n    x: {{compress: {{}}}}\n    y: {{compress: {{}}}}\n", f"{w}:\n  middlewares: {{}}\n",
              f"{w}:\n  middlewares:\n", f"{w}: {{}}", f"{w}: text", f"{w}:\n  middlewares: [a]\n", f"{w}:\n  middlewares: {{x: }}\n", f"{w}:\n  middlewares: {{x: text}}\n", f"{w}:\n  middlewares: {{x: {{}}}}\n", f"{w}:\n  middlewares: {{x: [1]}}\n",
              f"{w}:\n  middlewares: {{x: {{compress: {{}}}}}}\nother: 1\n", f"{w}:\n  middlewares: {{x: {{compress: {{}}}}}}\n  routers: {{}}\n", f"{w}:\n  routers: {{}}\n"]
SAVES += ["http: {middlewares: {x: {compress: {}}}}\ntcp: {middlewares: {x: {ipAllowList: {}}}}\n"]
SAVES += [f"m:\n  a: {t}\n  b: [{t}, z]\n" for t in SCALARS] + [f"{t}: v\n" for t in SCALARS]
saves = []
for text in dict.fromkeys(SAVES):
    for proto in ("http", "tcp"):
        if proto == "tcp" and text.startswith("m:"):
            continue
        DYN.write_text("{}\n")
        r = client.post("/save-middleware", data={"middlewareName": "m", "middlewareContent": text, "mwProtocol": proto, "configFile": "dynamic.yml"}, headers=HEADERS)
        got = {p: v for p in ("http", "tcp") if (v := stored(DYN, p, "middlewares", "m")) is not None} if r.status_code == 200 else {}
        saves.append({"text": text.strip(), "proto": proto, "status": r.status_code, "message": r.get_json()["message"], "stored": got})

E = "experimental:\n  plugins:\n    p: {moduleName: github.com/a/b, version: v1.0.0}\n"
STATICS = ["", " \n", E, "plugins:\n  p: {moduleName: m, version: v1}\n", "experimental:\n  plugins:\n    settings: {moduleName: m, version: v1, settings: {envs: [A], useUnsafe: true}}\n    hash: {moduleName: n, version: v2, hash: abc}\n",
           "experimental: {}\nplugins: {p: {moduleName: m}}\n", "experimental:\n  plugins: {}\n", "experimental:\n", "plugins: [a]\n", "plugins: text\n", "other: 1\n", "null\n", "a: [\n", "plugins:\n  p: {}\n", "plugins:\n  p: {moduleName: 5, version: 1.50, settings: {}, hash: ''}\n",
           "plugins: {p: {moduleName: m, version: v1, other: x}, q: {version: v2}}\n", "# note\nplugins:\n  p: # x\n    moduleName: 'm' # y\n    version: \"v1\"\n", "a: 1\na: 2\nplugins: {p: {}}\n"]
MW = "http:\n  middlewares:\n    m:\n      plugin:\n        p: {enabled: true}\n"
MIDDLES = ["", "  ", MW, "middlewares:\n  m:\n    plugin: {p: {a: 1}}\n  n: {plugin: {p: {b: [1, 1.50, null, 'x']}}}\n", "http:\n  routers: {r: {rule: Host(`x`)}}\n  services: {s: {}}\n  middlewares: {m: {plugin: {p: {}}}}\n", "a: [\n",
           "http:\n  middlewares: {m: {plugin: {p: {a: {b: {c: d}}}}}}\n", "http: {middlewares: {m: {plugin: {p: {k: \"{{ x }}\"}}}}}\n", MW + "# {{ x }}\n", MW + "# __TM_TEMPLATE_0__\n", "http: {middlewares: {m: {plugin: {p: {k: __TM_TPL_x}}}}}\n", "a: 1\na: 2\n"]
CHANGED = ["http: {middlewares: {m: {plugin: {p: {k: \"\\x7b\\x7b env \\\"X\\\" \\x7d\\x7d\"}}}}}\n", "http: {middlewares: {m: {plugin: {p: {\"\\u007b\\u007bk\": v}}}}}\n", "http:\n  middlewares:\n    m:\n      plugin:\n        p:\n          k: \"{\\\n            { env }\\\n            }\"\n",
           "http: {middlewares: {m: {plugin: {p: {k: [[\"\\x7d}\"]]}}}}}\n", "http: {middlewares: {m: {plugin: {p: {k: \"_\\x5fTM_TPL_x\"}}}}}\n", "tcp:\n  middlewares: {m: {ipAllowList: {sourceRange: [a]}}}\n", MW + "tcp:\n  middlewares: {t: {ipAllowList: {sourceRange: [a]}}}\n",
           "other: 1\n", "http: {}\n", "http: {middlewares: {}}\n", "middlewares: [a]\n", "http: {middlewares: {m: text}}\n", "http: {middlewares: {m: }}\n", "http: {middlewares: {'a@b': {plugin: {p: {}}}}}\n", "http: {middlewares: {'a/b': {plugin: {p: {}}}}}\n", "http: {middlewares: {" + "x" * 101 + ": {plugin: {p: {}}}}}\n"]
BADNAMES = ["plugins: {'a@b': {moduleName: m}}\n", "plugins: {'a,b': {moduleName: m}}\n", "plugins: {'..': {moduleName: m}}\n", "plugins: {'': {moduleName: m}}\n"]
installs = []


def install(static, mw, changed=False):
    STATIC.write_text("entryPoints: {}\n")
    OWN.unlink(missing_ok=True)
    r = client.post("/api/plugins/install", json={"static_yaml": static, "middleware_yaml": mw}, headers=HEADERS)
    body = r.get_json()
    installs.append({"static": static, "middleware": mw, "status": r.status_code, "error": body.get("error") or body.get("warning") or "", "plugins": stored(STATIC, "experimental", "plugins"), "middlewares": stored(OWN, "http", "middlewares"), "changed": changed})


for t in STATICS:
    install(t, "")
    install(t, MW)
for t in MIDDLES:
    install(E, t)
for t in SCALARS:
    install(f"plugins:\n  p: {{moduleName: m, version: {t}}}\n", f"middlewares:\n  m:\n    plugin:\n      p:\n        k: {t}\n        l: [{t}, z]\n")
for t in CHANGED:
    install(E, t, True)
for t in BADNAMES:
    install(t, "", True)

blob = json.dumps({"saves": saves, "installs": installs}, ensure_ascii=False, indent=0).encode() + b"\n"
target = HERE / "snippets.json.gz"
shutil.rmtree(TMP, ignore_errors=True)
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.name} is out of date")
    print(f"{target.name}: {len(saves)} saves, {len(installs)} installs, up to date")
else:
    target.write_bytes(gzip.compress(blob, mtime=0))
    print(f"wrote {len(saves)} saves ({sum(1 for s in saves if s['status'] == 200)} stored), {len(installs)} installs ({sum(1 for s in installs if s['status'] == 200)} stored), {target.stat().st_size} bytes")
