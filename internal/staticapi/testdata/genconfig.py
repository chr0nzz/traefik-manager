import gzip
import json
import os
import shutil
import sys
import time
from pathlib import Path

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
os.environ["TM_VIEWS_PREFIX"] = "tm-staticconfig-"
os.environ["TM_VIEWS_SECRET_KEY"] = "staticconfig-corpus-secret-key-0123456789"
sys.path.insert(0, str(HERE.parents[1] / "viewtest"))

import harness  # noqa: E402
from harness import BASE, CFG, J, NOW, OTP_KEY, OUTBOUND, SETTINGS, TMP, run  # noqa: E402

import requests  # noqa: E402
from requests.structures import CaseInsensitiveDict  # noqa: E402

from core import backups as backups_mod, env as env_mod, settings as settings_mod  # noqa: E402

C = str(CFG)
STATIC = "traefik.yml"
SKIP = {".secret_key", ".otp_key", "notifications.yml", ".rate_limits.json", "manager.yml"}
env_mod.BACKUP_DIR = str(CFG / "backups")
os.environ["BACKUP_DIR"] = env_mod.BACKUP_DIR
os.environ["CONFIG_PATHS"] = f"{C}/dynamic.yml,{C}/second.yml"
env_mod._apply_config_paths([f"{C}/dynamic.yml", f"{C}/second.yml"])
backups_mod._stamp = lambda: time.strftime("%Y%m%d_%H%M%S", time.localtime(NOW))
os.umask(0o022)
os.chdir(TMP)
TREE = []
_orig_reset = harness.reset


def _clear():
    for p in CFG.iterdir():
        if p.name in (".secret_key", ".otp_key"):
            continue
        if p.is_symlink() or p.is_file():
            p.unlink()
        else:
            shutil.rmtree(p)


def _reset(spec, rates=None):
    _clear()
    os.environ.pop("STATIC_CONFIG_PATH", None)
    _orig_reset(spec, rates)
    for e in TREE:
        p = CFG / e["path"]
        p.parent.mkdir(parents=True, exist_ok=True)
        if e.get("dir"):
            p.mkdir(exist_ok=True)
        elif e.get("link") is not None:
            os.symlink(e["link"].replace("<CFG>", C), p)
        elif "bytes" in e:
            p.write_bytes(e["bytes"].encode("latin-1"))
        else:
            p.write_bytes(e["file"].encode())
    for e in TREE:
        if e.get("mode"):
            os.chmod(CFG / e["path"], e["mode"])
    settings_mod._refused.clear()
    settings_mod._refused_logged.clear()


harness.reset = _reset


def _fake_send(self, request, **kw):
    body = request.body.decode() if isinstance(request.body, bytes) else request.body
    OUTBOUND["sent"].append({"method": request.method, "url": request.url, "body": body, "headers": {k: request.headers[k] for k in ("Content-Type", "X-Api-Key") if k in request.headers},
                             "verify": True, "timeout": kw.get("timeout")})
    spec = OUTBOUND["script"].get(request.url)
    if spec and spec.get("raise"):
        raise requests.exceptions.ConnectionError("refused")
    r = requests.Response()
    r.url, r.request = request.url, request
    if spec is None:
        r.status_code, r.reason, r._content, r.headers = 404, "Not Found", b"", CaseInsensitiveDict()
    else:
        r.status_code, r.reason, r.headers, r._content = spec["status"], "OK", CaseInsensitiveDict(spec.get("headers", {})), spec["body"].encode()
    r.encoding = requests.utils.get_encoding_from_headers(r.headers)
    return r


requests.sessions.Session.send = _fake_send
for k in ("REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE", "HTTP_PROXY", "HTTPS_PROXY", "http_proxy", "https_proxy", "ALL_PROXY"):
    os.environ.pop(k, None)
SETTINGS.clear()
cases = []


def setting(yaml="", **env):
    env.setdefault("STATIC_CONFIG_PATH", f"<CFG>/{STATIC}")
    key = json.dumps([yaml, sorted(env.items())])
    SETTINGS.setdefault(key, {"yaml": BASE + yaml.replace("<CFG>", C), "env": {k: v.replace("<CFG>", C) for k, v in env.items()}})
    return key


def snapshot():
    out = {}
    for root, dirs, names in os.walk(C):
        rel = os.path.relpath(root, C)
        rel = "" if rel == "." else rel + "/"
        dirs[:] = [d for d in dirs if rel or d != ".locks"]
        for d in dirs:
            out[rel + d + "/"] = "dir:%o" % (os.lstat(os.path.join(root, d)).st_mode & 0o777)
        for n in names:
            p = os.path.join(root, n)
            if (rel == "" and n in SKIP) or n.endswith(".lock"):
                continue
            if os.path.islink(p):
                out[rel + n] = "link:" + os.readlink(p).replace(C, "<CFG>")
                continue
            text = Path(p).read_bytes().decode("utf-8", "replace")
            out[rel + n] = "%o:" % (os.lstat(p).st_mode & 0o777) + text.replace(C, "<CFG>")
    return out


DYN = [{"path": "dynamic.yml", "file": "http:\n  routers: {}\n"}]


def static(text, **kw):
    return {"path": STATIC, "file": text, **kw}


def add(name, path, tree, st=None, method="GET", caller="session", script=None, body=None, ctype=J):
    TREE[:] = tree if any(e["path"] == "dynamic.yml" for e in tree) else DYN + tree
    OUTBOUND["script"], OUTBOUND["sent"] = script or {}, []
    if body is not None and not isinstance(body, str):
        body = json.dumps(body, ensure_ascii=False)
    got = run(st or setting(), caller, (name, method, path, body, ctype if body is not None else None))
    got.update(tree=[dict(e) for e in TREE], cfg=True, after_tree=snapshot(), resp_body=got["resp_body"].replace(C, "<CFG>"),
               logs=[[lv, m.replace(C, "<CFG>")] for lv, m in got["logs"]])
    cases.append(got)
    return got


GET, SAVE, SECTION, PREVIEW = "/api/static/config", "/api/static/config", "/api/static/section", "/api/static/trusted-ips/preview"
FILE = "entryPoints:\n  web:\n    address: \":80\"   # plain\nexperimental:\n  plugins:\n    bouncer:\n      moduleName: github.com/a/bouncer\n      version: v1\n    geo:\n      moduleName: github.com/a/geo\n"
NEW = "entryPoints:\n  web:\n    address: \":81\"\n"
TEXTS = {"plain": FILE, "empty": "", "comment": "# x\n", "types": "a: 1\nb: 1.50\nc: yes\nd: true\ne: ~\nf: 0x1F\ng: 0o17\nh: 010\ni: 1e3\nj: -5\nk: +3\nl: 1_000\nm: '1'\nn: .5\no: 12345678901234567890\n",
         "date": "a: 2026-01-02\nb: '2026-01-02'\n", "nested": "a: [1, [2, {b: c}]]\nd: {e: {f: []}}\n", "text": "just text\n", "list": "- a\n- 1\n", "number": "0\n", "crlf": "a: 1\r\nb: x\r\n", "unicode": "\u00e4: \"\u2603 \\u00e9 \U0001f680\"\nz: 1\nA: 2\n",
         "aliases": "a: &x {b: 1}\nc: *x\n", "block": "a: |\n  x\n  y\nb: >-\n  p\n  q\n", "quoted-template": "a: \"{{ .Name }}\"\n"}
for name, text in TEXTS.items():
    add(f"get-{name}", GET, [static(text)])
for name, text in {"broken": "a: [\n", "toml": "[entryPoints]\n  [entryPoints.web]\n    address = \":80\"\n", "dup": "a: 1\na: 2\n", "tab": "a:\t1\n", "tag": "a: !!str 1\n", "merge": "a: &x {b: 1}\nc:\n  <<: *x\n", "int-key": "1: a\n",
                   "stamp": "a: 2026-01-02T03:04:05Z\n", "inf": "a: .inf\n", "docs": "a: 1\n---\nb: 2\n", "directive": "%YAML 1.1\n---\na: 1\n", "template": "a: {{ .Name }}\n"}.items():
    add(f"get-left-{name}", GET, [static(text)])
add("get-left-latin1", GET, [{"path": STATIC, "bytes": "a: \u00e9\n"}])
add("get-left-bom", GET, [static("\ufeffa: 1\n")])
add("get-left-dir", GET, [{"path": STATIC, "dir": True}])
OTHER = [{"path": "st/t.yml", "file": "a: 1\n"}]
PATHS = {"env-missing": (setting(), []), "env-empty": (setting(STATIC_CONFIG_PATH=""), []), "saved": (setting("static_config_path: <CFG>/st/t.yml\n"), OTHER), "saved-only": (setting("static_config_path: <CFG>/st/t.yml\n", STATIC_CONFIG_PATH=""), OTHER),
         "saved-own": (setting("static_config_path: <CFG>/manager.yml\n"), []), "saved-kernel": (setting("static_config_path: /proc/self/x.yml\n"), []), "saved-ext": (setting("static_config_path: <CFG>/st/t.txt\n"), [{"path": "st/t.txt", "file": ""}]),
         "saved-gone": (setting("static_config_path: <CFG>/gone.yml\n"), []), "link": (setting(), [{"path": STATIC, "link": "<CFG>/st/t.yml"}] + OTHER), "dangling": (setting(), [{"path": STATIC, "link": "<CFG>/gone.yml"}]),
         "saved-link": (setting("static_config_path: <CFG>/l.yml\n"), [{"path": "l.yml", "link": "<CFG>/st/t.yml"}] + OTHER)}
for name, (st, tree) in PATHS.items():
    for caller in ("session", "german"):
        add(f"path-get-{name}", GET, tree, st, caller=caller)
        if name not in ("env-missing", "dangling"):
            add(f"path-save-{name}", SAVE, tree, st, "POST", caller, body={"content": NEW})
        add(f"path-section-{name}", SECTION, tree, st, "POST", caller, body={"action": "set", "section": "api", "data": {}})
        add(f"path-preview-{name}", PREVIEW, tree, st, "POST", caller, body={"entrypoint": "web"})
add("path-save-env-missing", SAVE, [], method="POST", body={"content": NEW})
for path, method, body in ((GET, "GET", None), (SAVE, "POST", {"content": NEW}), (SECTION, "POST", {"action": "set", "section": "api", "data": {}}), (PREVIEW, "POST", {})):
    for name, st in (("relative", setting(STATIC_CONFIG_PATH="traefik.yml")), ("settings", setting("x: [\n"))):
        add(f"left-{name}", path, [static(FILE)], st, method, body=body)
    for caller in ("anon", "key", "badkey", "session", "session-nocsrf", "stale", "german", "proxied", "permanent"):
        add("caller", path, [static(FILE)], None, method, caller, body=body)

AG = "http://agent.test:9000"
AGENTS = [{"path": "agents.yml", "file": f"agents:\n- {{id: a1, name: edge, url: '{AG}', api_key: k1}}\n"}, static(FILE)]
A = AG + "/api/static"


def reply(body, status=200, ctype=J):
    return {A: {"status": status, "body": body if isinstance(body, str) else json.dumps(body), "headers": {"Content-Type": ctype}}}


ANSWERS = {"ok": reply({"content": FILE, "path": "/etc/traefik/traefik.yml"}), "no-path": reply({"content": "a: 1\n"}), "empty": reply({}), "null": reply("null"), "odd-path": reply({"content": "", "path": [1]}),
           "e404": reply({"error": "STATIC_CONFIG_PATH not configured"}, 404), "e404-code": reply({"error": "x", "code": "static_config_missing"}, 404), "e500": reply("oops", 500, "text/plain"), "e401": reply({"error": ""}, 401),
           "e400-list": reply([1], 400), "e503-empty": reply("", 503), "moved": reply("", 302), "e201": reply({"content": "a: 1"}, 201)}
for name, script in ANSWERS.items():
    for caller in ("session", "german"):
        add(f"agent-{name}", GET + "?server=a1", AGENTS, caller=caller, script=script)
for name, script in {"broken": reply({"content": "a: [", "path": "/x"}), "down": {A: {"raise": "refused"}}, "text": reply("<html>"), "list": reply([1]), "number": reply({"content": 5}), "crlf": reply({"content": "a: 1\r\n"})}.items():
    add(f"agent-left-{name}", GET + "?server=a1", AGENTS, script=script)
for q in ("nope", "%20nope%20", "%20", ""):
    add("agent-unknown", GET + f"?server={q}", AGENTS)
add("agent-left-registry", GET + "?server=a1", [{"path": "agents.yml", "file": "agents: [\n"}])


def save(name, tree, body, **kw):
    return add(f"save-{name}", SAVE, tree, method="POST", body=body, **kw)


for name, body in {"content": {"content": NEW}, "raw": {"raw": NEW}, "both": {"content": NEW, "raw": "a: 1"}, "empty-content": {"content": "", "raw": NEW}, "spaces": {"content": "\n\n  " + NEW.strip() + " \n\n"}, "nbsp": {"content": "\u00a0a: 1\u2003"},
                   "blank": {"content": "  \n"}, "none": {}, "null": {"content": None}, "comment": {"content": "# only"}, "tilde": {"content": "~"}, "unicode": {"content": "a: \u00e4\U0001f680"}, "list-body": [], "zero": {"content": 0},
                   "clash": {"content": "entryPoints:\n  web:\n    address: :443\n    http3: {}\n  dns:\n    address: :443/udp\n  b:\n    address: 1.2.3.4:443/udp"},
                   "clash-lower": {"content": "entrypoints:\n  web:\n    address: '[::]:443'\n    http3: {advertisedPort: 1}\n  dns:\n    address: 10.0.0.1:443/udp"}, "eps-list": {"content": "entryPoints: [a]"}, "eps-null": {"content": "entryPoints:"}}.items():
    for caller in ("session", "german"):
        save(name, [static(FILE.split("experimental")[0])], body, caller=caller)
for name, body in {"broken": {"content": "a: ["}, "dup": {"content": "a: 1\na: 2"}, "docs": {"content": "a: 1\n---\nb: 1"}, "number": {"content": 5}, "list": {"content": ["a"]}, "text-body": "\"x\"", "cr": {"content": "a: 1\r\nb: 2"}, "surrogate": '{"content": "a: \\ud83d"}'}.items():
    save(f"left-{name}", [static(FILE)], body)
save("not-json", [static(FILE)], "{", )
save("form", [static(FILE)], "content=a", ctype="application/x-www-form-urlencoded")
save("mode", [static("a: 1\n", mode=0o600)], {"content": "a: 2"})
save("mode-group", [static("a: 1\n", mode=0o664)], {"content": "a: 2"})
save("old-broken", [static("a: [\n")], {"content": "a: 2"})
save("no-backup-folder", [static("a: 1\n")], {"content": "a: 2"})
OLD = [{"path": f"backups/{STATIC}.2025010{i}_000000.bak", "file": str(i)} for i in range(1, 6)] + [{"path": "backups/other.yml.20250101_000000.bak", "file": "o"}]
for keep in ("0", "3", "'2'", "x"):
    save("keep", [static("a: 1\n")] + OLD, {"content": "a: 2"}, st=setting(f"backup_keep_count: {keep}\n"))
save("keep-env", [static("a: 1\n")] + OLD, {"content": "a: 2"}, st=setting(BACKUP_KEEP_COUNT="2"))


def mw(name, plugin, proto="http", tail=""):
    return f"{proto}:\n  middlewares:\n    {name}:\n      plugin:\n        {plugin}:   # why\n          enabled: \"true\"{tail}\n"


def dyn(first, second=None):
    return [{"path": "dynamic.yml", "file": first}] + ([{"path": "second.yml", "file": second}] if second is not None else [])


RENAMED = {"content": FILE.replace("bouncer:", "guard:")}
GONE = {"content": FILE.split("    geo:")[0]}
save("plugin-rename-unused", [static(FILE)], RENAMED)
save("plugin-rename", dyn(mw("sec", "bouncer")) + [static(FILE)], RENAMED)
save("plugin-rename-second", dyn("http: {}\n", mw("sec", "bouncer")) + [static(FILE)], RENAMED)
save("plugin-rename-both", dyn(mw("sec", "bouncer"), "# second\n" + mw("t", "bouncer", "tcp")) + [static(FILE)], RENAMED)
save("plugin-rename-template", dyn(mw("sec", "bouncer", tail="\n          key: \"{{ env `K` }}\"")) + [static(FILE)], RENAMED)
save("plugin-rename-strips", dyn(mw("sec", "bouncer").replace("   # why", "") + "  routers: {}\n  services:\ntcp: {}\n") + [static(FILE)], RENAMED)
save("left-plugin-rename-strips-comments", dyn(mw("sec", "bouncer") + "  routers: {}\n") + [static(FILE)], RENAMED)
save("plugin-rename-order", dyn("http:\n  middlewares:\n    a:\n      plugin:\n        bouncer: {x: 1}\n        other: {y: 2}\n    b: {plugin: {geo: {}}}\n    c: text\n    d:\n      plugin: text\n") + [static(FILE)], RENAMED)
save("plugin-rename-two", dyn(mw("sec", "bouncer"), mw("loc", "geo")) + [static(FILE)], {"content": FILE.replace("bouncer:", "guard:").replace("geo:", "world:")})
save("plugin-rename-same-file", dyn(mw("sec", "bouncer") + "    loc:\n      plugin:\n        geo: {}\n") + [static(FILE)], {"content": FILE.replace("bouncer:", "guard:").replace("geo:", "world:")})
NOTED = """# top

http:  # h
  # before middlewares
  middlewares:  # list

    sec:   # sec
      # before plugin
      plugin:   # p
        # before bouncer
        bouncer:     # why
          # inside
          enabled: "true"   # on
          list:
            - a  # a
            # after a

        # before other
        other: {x: 1}   # o
      # after plugin
    # between
    flow: {plugin: {bouncer: {a: 'b'}}}  # flow
    text:
      plugin:
        bouncer: x   # scalar

    last:
      plugin:
        first: {}
        bouncer:   # tail
          k: |
            text
          # end of last

# end
"""
save("plugin-rename-comments", dyn(NOTED, NOTED.replace("http:", "tcp:")) + [static(FILE)], RENAMED)
save("plugin-rename-comments-longer", dyn(NOTED) + [static(FILE)], {"content": FILE.replace("bouncer:", "a-much-longer-plugin-name-than-before:")})
save("left-plugin-rename-both-names", dyn("http:\n  middlewares:\n    a: {plugin: {bouncer: {x: 1}, guard: {y: 2}}}\n") + [static(FILE)], RENAMED)
save("plugin-gone-unused", dyn(mw("sec", "bouncer")) + [static(FILE)], GONE)
for caller in ("session", "german"):
    save("plugin-gone", dyn(mw("loc", "geo"), mw("abc", "geo", "tcp")) + [static(FILE)], GONE, caller=caller)
save("plugin-gone-many", dyn("http:\n  middlewares:\n" + "".join(f"    m{i}: {{plugin: {{geo: {{}}}}}}\n" for i in range(8))) + [static(FILE)], GONE)
save("plugin-all-gone", dyn(mw("sec", "bouncer"), mw("loc", "geo")) + [static(FILE)], {"content": "log: {}"})
save("plugin-old-missing", dyn(mw("loc", "geo")), {"content": "log: {}"})
for name, text in {"dyn-broken": "http: [\n", "dyn-dup": "http: {}\nhttp: {}\n"}.items():
    save(f"left-{name}", dyn(text) + [static(FILE)], {"content": NEW})
save("dyn-list", dyn("- a\n") + [static(FILE)], {"content": FILE})
for q in ("server=a1", "agent_id=a1", "server=%20nope", "x=1&server=a1"):
    for body in ({"content": NEW}, "{", {}):
        add("save-agent", SAVE + "?" + q, AGENTS, method="POST", body=body)
for body in ({"content": NEW, "server": "a1"}, {"content": NEW, "agent_id": 5}):
    add("save-agent-body", SAVE, AGENTS, method="POST", body=body)
for q in ("server=", "server=%20", "agent_id="):
    add("save-agent-blank", SAVE + "?" + q, [static("a: 1\n")], method="POST", body={"content": "a: 2"})
for caller in ("anon", "session-nocsrf", "badkey"):
    add("save-agent-caller", SAVE + "?server=a1", AGENTS, method="POST", body={"content": NEW}, caller=caller)

EP = {"section": "entrypoints", "action": "edit", "name": "web", "data": {"address": ":90"}}
for name, body in {"file": EP, "raw": {**EP, "current_raw": NEW}, "raw-empty": {**EP, "current_raw": ""}, "missing": {}, "missing-name": {"section": "resolvers", "action": "add"}, "unknown": {"section": "x", "action": "set"},
                   "bad": {**EP, "data": {"address": "x"}}, "date": {**EP, "current_raw": "a: 2026-01-02\n"}, "list-body": []}.items():
    for caller in ("session", "german"):
        add(f"section-{name}", SECTION, [static(FILE)], method="POST", body=body, caller=caller)
for name, body in {"file": {"entrypoint": "web", "cloudflare": True}, "raw": {"entrypoint": "web", "private": True, "current_raw": NEW}, "none": {}, "gone": {"entrypoint": "nope"}, "text": {"current_raw": "x"}}.items():
    for caller in ("session", "german"):
        add(f"preview-{name}", PREVIEW, [static(FILE)], method="POST", body=body, caller=caller)
for path, body in ((SECTION, EP), (PREVIEW, {})):
    add("left-raw-list", path, [static(FILE)], method="POST", body={**body, "current_raw": ["a"]})
    add("left-raw-cr", path, [static(FILE)], method="POST", body={**body, "current_raw": "a: 1\r\n"})
    add("left-raw-broken", path, [static(FILE)], method="POST", body={**body, "current_raw": "a: ["})
    add("left-file-broken", path, [static("a: [")], method="POST", body=body)
    add("left-body", path, [static(FILE)], method="POST", body="[1]")
LONG = "# " + "x" * 90 + "\n"
add("large-section", SECTION, [static(FILE)], method="POST", body={**EP, "current_raw": NEW + LONG * 2000})
add("large-save", SAVE, [static("a: 1\n")], method="POST", body={"content": LONG * 2000 + NEW})
add("large-save-agent", SAVE + "?server=a1", AGENTS, method="POST", body={"content": LONG * 2000 + NEW})
add("large-anon", SAVE, [static("a: 1\n")], method="POST", body={"content": LONG * 2000 + NEW}, caller="anon")
add("too-large-save", SAVE, [static("a: 1\n")], method="POST", body={"content": LONG * 13000 + NEW})

OUTBOUND.clear()
names = {k: f"s{i}" for i, k in enumerate(SETTINGS)}
for c in cases:
    c["setting"] = names[c["setting"]]
meta = {"dns": {"agent.test": ["10.9.8.7"]}, "new_password": "", "env": {"BACKUP_DIR": "<CFG>/backups", "CONFIG_PATHS": "<CFG>/dynamic.yml,<CFG>/second.yml"}, "now": NOW, "secret_key": os.environ["SECRET_KEY"],
        "otp_key": OTP_KEY, "inactivity_minutes": 30, "trusted_proxies": os.environ["TRUSTED_PROXIES"],
        "settings": {names[k]: {"yaml": v["yaml"].replace(C, "<CFG>"), "env": {a: b.replace(C, "<CFG>") for a, b in v["env"].items()}} for k, v in SETTINGS.items()}}
if problems := harness.mark(cases, HERE, "config", draft=True):
    sys.exit("\n".join(problems[:20]))
blob = json.dumps({"meta": meta, "cases": cases}, sort_keys=True, ensure_ascii=False, indent=0).encode() + b"\n"
blob = blob.replace(str(TMP).encode(), b"<TMP>")
target = HERE / "config.json.gz"
os.chdir(HERE)
shutil.rmtree(TMP, ignore_errors=True)
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.name} is out of date")
    print(f"{target.name}: {len(cases)} cases, up to date")
else:
    target.write_bytes(gzip.compress(blob, mtime=0))
    print(f"wrote {len(cases)} cases to {target.name}")
