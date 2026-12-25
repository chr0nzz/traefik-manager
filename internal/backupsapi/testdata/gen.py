import gzip
import json
import os
import re
import shutil
import socket
import subprocess
import sys
from pathlib import Path
from urllib.parse import quote

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
os.environ["TM_VIEWS_PREFIX"] = "tm-backups-"
os.environ["TM_VIEWS_SECRET_KEY"] = "backups-corpus-secret-key-0123456789abcdef"
sys.path.insert(0, str(HERE.parents[1] / "viewtest"))
for k in list(os.environ):
    if k.startswith("GIT_") or k.lower().endswith("_proxy"):
        os.environ.pop(k)

import harness  # noqa: E402
from harness import BASE, CALLERS, CFG, CSRF, KEY, NOW, OTP_KEY, OUTBOUND, ROOT, SETTINGS, TMP, V1, run  # noqa: E402

import requests  # noqa: E402
from requests.structures import CaseInsensitiveDict  # noqa: E402

import time as _time  # noqa: E402
import types  # noqa: E402
from core import acme_store as acme_mod  # noqa: E402
from core import backups as _backups  # noqa: E402
from core import config as cfg_mod  # noqa: E402
from core import env as env_mod  # noqa: E402
from core import git as git_mod  # noqa: E402

tm = harness.tm
C = str(CFG)
GITENV = {"PATH": os.environ["PATH"], "HOME": "/nonexistent", "GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_NOSYSTEM": "1"}
ENV_SRC = (V1 / "core" / "env.py").read_text()
ENV_BLOCK = ENV_SRC[ENV_SRC.index("_config_dir = os.environ.get('CONFIG_DIR', '').strip()"):
                    ENV_SRC.index("MULTI_CONFIG = len(CONFIG_PATHS) > 1") + len("MULTI_CONFIG = len(CONFIG_PATHS) > 1")]
env_mod.BACKUP_DIR = tm.BACKUP_DIR = str(CFG / "backups")
_backups._stamp = lambda: _time.strftime("%Y%m%d_%H%M%S", _time.gmtime(NOW))
git_mod.time = types.SimpleNamespace(strftime=lambda f: _time.strftime(f, _time.gmtime(NOW)))
acme_mod.time = types.SimpleNamespace(strftime=lambda f, *a: _time.strftime(f, _time.gmtime(NOW)), sleep=_time.sleep, time=lambda: NOW)
TREE, CLONES, SCRIPT = [], {}, {}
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
    os.chmod(CFG / "manager.yml", 0o600)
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
            p.write_text(e["file"], newline="")
    for path, stream in CLONES.items():
        p = CFG / path
        p.mkdir(parents=True, exist_ok=True)
        subprocess.run(["git", "init", "--quiet", "-b", "main"], cwd=p, env=GITENV, check=True, stdin=subprocess.DEVNULL)
        subprocess.run(["git", "fast-import", "--quiet"], cwd=p, env=GITENV, check=True, input=stream.encode())
    for e in TREE:
        if e.get("mtime"):
            os.utime(CFG / e["path"], ns=(e["mtime"], e["mtime"]))
    for e in reversed(TREE):
        if e.get("mode"):
            os.chmod(CFG / e["path"], e["mode"])
    exec(ENV_BLOCK, env_mod.__dict__)
    tm.ACTIVE_CONFIG_DIR = env_mod.ACTIVE_CONFIG_DIR
    env_mod._config_scan_at = 0.0
    env_mod._config_scan_mtime = 0
    cfg_mod.forget_parse()


harness.reset = _reset

DNS = {"git.example.test": ["203.0.113.5"], "other.example.test": ["203.0.113.6"], "meta.example.test": ["169.254.169.254"], "agent.test": ["10.0.0.9"]}
_real_dns = socket.getaddrinfo


def fake_dns(host, port, *a, **k):
    try:
        socket.inet_aton(host)
        ips = [host]
    except OSError:
        ips = DNS.get(host)
    if not ips:
        raise socket.gaierror(socket.EAI_NONAME, "Name or service not known")
    return [(socket.AF_INET, socket.SOCK_STREAM, 6, "", (ip, port or 0)) for ip in ips]


socket.getaddrinfo = fake_dns
SENT_HEADERS = ("Content-Type", "Authorization", "X-Title", "X-Priority", "X-Tags", "X-Api-Key")


def _fake_send(self, request, **kw):
    OUTBOUND["sent"].append({"method": request.method, "url": request.url, "body": request.body.decode() if isinstance(request.body, bytes) else request.body,
                             "headers": {k: request.headers[k] for k in SENT_HEADERS if k in request.headers},
                             "verify": kw.get("verify", True) is not False, "timeout": 0 if "docker-proxy" in request.url else kw.get("timeout")})
    spec = OUTBOUND["script"].get(request.method + " " + request.url, OUTBOUND["script"].get(request.url))
    r = requests.Response()
    r.url, r.request = request.url, request
    if spec is None:
        r.status_code, r.reason, r._content, r.headers = 404, "Not Found", b"", CaseInsensitiveDict()
    else:
        r.status_code, r.reason = spec["status"], spec.get("reason", "OK")
        r.headers = CaseInsensitiveDict(spec.get("headers", {"Content-Type": "application/json"}))
        r._content = spec.get("body", "").encode()
    r.encoding = "utf-8"
    return r


requests.sessions.Session.send = _fake_send


def note(name, value):
    (CFG / name).write_text(json.dumps(value, sort_keys=True, ensure_ascii=False, separators=(",", ":")))


_real_run = git_mod._git_run
PUSH = {}


def fake_git(args, cwd=None, credentials=None, extra_config=None, pin_url=None, env_extra=None):
    if args[0] == "ls-remote":
        if pin_url is not None and git_mod._git_pin(pin_url, cwd) is None:
            return "", "", git_mod.PIN_REFUSED
        note("asked.json", {"url": args[-1], "username": (credentials or {}).get("username", ""), "token": (credentials or {}).get("token", "")})
        return "", SCRIPT.get("err", ""), SCRIPT.get("rc", 0)
    if args[0] in ("log", "show", "diff-tree", "ls-tree"):
        return _real_run(args, cwd=cwd)
    repo = Path(cwd or git_mod._git_repo_dir())
    if args[0] in ("clone", "remote") and args[-2 if args[0] == "clone" else -1] not in ("origin",):
        PUSH["url"] = args[-2 if args[0] == "clone" else -1]
    if credentials:
        PUSH["username"], PUSH["token"] = credentials["username"], credentials["token"]
    if args[0] == "fetch":
        PUSH["branch"] = args[-1]
    if args[0] == "commit":
        PUSH["message"] = args[-1]
        note(f"push-{repo.name}.json", PUSH)
        return "", SCRIPT.get("commit", ""), 1 if "commit" in SCRIPT else 0
    if args[0] == "diff":
        PUSH["files"] = {str(p.relative_to(repo)): p.read_bytes().decode() for d in ("dynamic", "static") for p in sorted((repo / d).rglob("*")) if p.is_file()}
        PUSH["message"] = None
        note(f"push-{repo.name}.json", PUSH)
        return "", "", 0 if SCRIPT.get("same") else 1
    if args[0] == "push" and "push" in SCRIPT:
        return "", SCRIPT["push"], 1
    return "", "", 0


git_mod._git_run = tm._git_run = fake_git
for k in ("REQUESTS_CA_BUNDLE", "CURL_CA_BUNDLE", "CONFIG_DIR", "CONFIG_PATH", "BACKUP_KEEP_COUNT", "ACME_JSON_PATH"):
    os.environ.pop(k, None)
CALLERS["german-key"] = ("none", {"X-Api-Key": KEY, "Accept-Language": "de"})

SKIP = {".secret_key", ".otp_key", "notifications.yml", ".rate_limits.json", "manager.yml"}


def snapshot():
    out = {}
    for root, dirs, files in os.walk(CFG):
        rel = os.path.relpath(root, CFG)
        parts = [] if rel == "." else rel.split(os.sep)
        dirs[:] = [d for d in dirs if d not in (".git", ".locks")]
        for d in list(dirs):
            p = os.path.join(root, d)
            key = "/".join(parts + [d])
            if os.path.islink(p):
                out[key] = "link:" + os.readlink(p).replace(C, "<CFG>")
            else:
                out[key + "/"] = "dir:%o" % (os.lstat(p).st_mode & 0o777)
        for f in files:
            p = os.path.join(root, f)
            key = "/".join(parts + [f])
            if (not parts and f in SKIP) or f.endswith(".lock"):
                continue
            if os.path.islink(p):
                out[key] = "link:" + os.readlink(p).replace(C, "<CFG>")
                continue
            try:
                data = open(p, "rb").read().decode("utf-8", "replace")
            except OSError:
                data = "<unreadable>"
            out[key] = "%o:" % (os.lstat(p).st_mode & 0o777) + data.replace(C, "<CFG>")
    return out


os.environ["DOCKER_HOST"] = "tcp://docker-proxy:2375"
RETRY = {"after": ""}


@tm.app.after_request
def _keep_retry(resp):
    RETRY["after"] = resp.headers.get("Retry-After") or ""
    return resp


SETTINGS.clear()
LAYOUTS = {
    "single": {"CONFIG_PATHS": "<CFG>/dynamic.yml"},
    "multi": {"CONFIG_PATHS": "<CFG>/dynamic.yml,<CFG>/b.yml"},
    "dir": {"CONFIG_DIR": "<CFG>/tree"},
    "root": {"CONFIG_DIR": "<CFG>"},
    "twins": {"CONFIG_PATHS": "<CFG>/one/routes.yml,<CFG>/two/routes.yml,<CFG>/dynamic.yml"},
    "same": {"CONFIG_PATHS": "<CFG>/dynamic.yml,<CFG>/dynamic.yml"},
    "missing": {"CONFIG_PATHS": "<CFG>/none.yml"},
    "own": {"CONFIG_PATHS": "<CFG>/dynamic.yml,<CFG>/manager.yml"},
}
VARS = ("CONFIG_DIR", "CONFIG_PATHS", "CONFIG_PATH", "STATIC_CONFIG_PATH", "ACME_JSON_PATH", "BACKUP_KEEP_COUNT", "RESTART_METHOD", "SIGNAL_FILE_PATH", "TRAEFIK_CONTAINER")
STATIC = {"STATIC_CONFIG_PATH": "<CFG>/traefik.yml"}
TS = BASE + "traefik_api_url: http://traefik:8080\n"


def setting(extra="", layout="single", env=None, full=None):
    text = full if full is not None else TS + extra
    e = {**LAYOUTS[layout], **(env or {})}
    e = {k: v.replace("<CFG>", C) for k, v in e.items()}
    for k in VARS:
        e.setdefault(k, None)
    for name, v in SETTINGS.items():
        if v["yaml"] == text and v["full"] == e:
            return name
    name = f"s{len(SETTINGS)}@{layout}"
    SETTINGS[name] = {"yaml": text.replace("<CFG>", C), "env": {k: v for k, v in e.items() if v is not None}, "full": e}
    return name


SETTINGS["_pop"] = {"yaml": TS, "full": {}, "env": {k: "" for k in VARS}}

cases = []
names = {}


def case(name, tree, st, method, path, caller="session", body=None, ctype=None, clones=None, script=None, outbound=None, rates=None):
    names[(name, st, path, caller)] = nth = names.get((name, st, path, caller), 0) + 1
    if nth > 1:
        name = f"{name}#{nth}"
    TREE[:] = list(tree)
    RETRY["after"] = ""
    CLONES.clear()
    CLONES.update(clones or {})
    SCRIPT.clear()
    SCRIPT.update(script or {})
    PUSH.clear()
    PUSH.update(url="", username="", token="")
    if script is not None:
        TREE.append({"path": "git-script.json", "file": json.dumps(script)})
    OUTBOUND["script"] = outbound or {}
    OUTBOUND["sent"] = []
    if isinstance(body, dict):
        body = json.dumps(body)
    if body is not None and ctype is None:
        ctype = harness.J
    c = run(st, caller, (name, method, path, body, ctype), rates)
    if "/git/push" in path or "/git/test" in path:
        for d in (CFG / "backups").glob("git-*") if (CFG / "backups").exists() else []:
            shutil.rmtree(d)
        if (CFG / "backups").exists() and not any((CFG / "backups").iterdir()):
            (CFG / "backups").rmdir()
        for junk in (".git-push.lock",):
            if (CFG / "backups" / junk).exists():
                (CFG / "backups" / junk).unlink()
                if not any((CFG / "backups").iterdir()):
                    (CFG / "backups").rmdir()
    c["after_tree"] = snapshot()
    c["tree"] = [dict(e) for e in TREE]
    if clones:
        c["clones"] = dict(clones)
    c["cfg"] = True
    c["retry_after"] = RETRY["after"]
    c["resp_body"] = c["resp_body"].replace(C, "<CFG>")
    c["logs"] = [[lvl, re.sub(r"^(Docker restart failed|Signal file write failed): .*", r"\1", msg.replace(C, "<CFG>"))] for lvl, msg in c["logs"]]
    if not OUTBOUND["sent"]:
        c.pop("sent", None)
    elif "/git/restore/" in path:
        c["sent_posts"] = True
    cases.append(c)
    return c


D = "http:\n  routers:\n    web: {rule: Host(`w`), service: web}\n"
B = "http:\n  routers:\n    b: {rule: Host(`b`), service: b}\n"
S = "entryPoints:\n  web:\n    address: ':80'\n"
F1, FB, FS = {"path": "dynamic.yml", "file": D}, {"path": "b.yml", "file": B}, {"path": "traefik.yml", "file": S}
TWINS = [{"path": "one/routes.yml", "file": "one: 1\n"}, {"path": "two/routes.yml", "file": "two: 2\n"}, F1]
DIRT = [{"path": "tree/dynamic.yml", "file": D}, {"path": "tree/a/x.yml", "file": "a: 1\n"}, {"path": "tree/b/x.yml", "file": "b: 1\n"}, {"path": "tree/b/y.yaml", "file": "y: 1\n"},
        {"path": "tree/note.txt", "file": "n"}]
NS = 1_000_000_000


def bak(name, body="restored: 1\n", at=1766000000, ns=0, **kw):
    return {"path": "backups/" + name, "file": body, "mtime": at * NS + ns, **kw}


def with_settings(base):
    return {"tree": base}


LIST = [bak("dynamic.yml.20260101_000000.bak"), bak("b.yml.20260102_000000.bak", "b" * 3000, 1766000100), bak("traefik.yml.20251231_235959.bak", S),
        bak("acme.json.20260103_010101.bak", "{}"), bak("store-acme.json.20260104_010101.bak", "{}"), bak("odd.bak", "x", 1765000000, 500_000_000), bak("early.bak", "x", 1700000000),
        bak("x.toml.20260105_010101.bak", "t"), bak("a+b.yml.20260106_010101.bak", "p"), bak("caf\u00e9.yml.20260107_010101.bak", "p"), bak("dynamic.yml.2026_1.bak", "p", 1765000001),
        {"path": "backups/readme.txt", "file": "x"}, {"path": "backups/.hidden.bak", "file": "x", "mtime": 1765000002 * NS}, bak("one__routes.yml.20260108_010101.bak"),
        {"path": "backups/folder.yml.20260109_010101.bak", "dir": True, "mtime": 1765000003 * NS}]
ACME = {"ACME_JSON_PATH": "<CFG>/acme.json"}
for lay, tree in (("single", [F1]), ("multi", [F1, FB]), ("dir", DIRT), ("twins", TWINS), ("missing", [])):
    for env in ({}, STATIC, {**STATIC, **ACME}, {"ACME_JSON_PATH": "<CFG>/certs/store-acme.json,<CFG>/acme.json"}):
        trees = [e for e in LIST if not e.get("dir")]
        case("list", tree + [FS] + trees, setting(layout=lay, env=env), "GET", "/api/backups")
case("list-none", [F1], setting(), "GET", "/api/backups")
case("list-empty-dir", [F1, {"path": "backups", "dir": True}], setting(), "GET", "/api/backups")
case("list-acme-dir", [F1, *LIST[:-1], {"path": "certs/acme.json", "file": "{}"}, {"path": "certs/b.yml", "file": "x"}, {"path": "certs/odd.json", "dir": True}],
     setting(env={"ACME_JSON_PATH": "<CFG>/certs"}), "GET", "/api/backups")
case("list-acme-twins", [F1, *LIST[:-1], {"path": "le/acme.json", "file": "{}"}, {"path": "zs/acme.json", "file": "{}"}],
     setting(env={"ACME_JSON_PATH": "<CFG>/le/acme.json,<CFG>/zs/acme.json"}), "GET", "/api/backups")
case("list-static-saved", [F1, FS, *LIST[:-1]], setting("static_config_path: <CFG>/traefik.yml\n"), "GET", "/api/backups")
case("list-static-refused", [F1, FS, *LIST[:-1]], setting("static_config_path: <CFG>/manager.yml\n"), "GET", "/api/backups")
for caller in ("anon", "key", "badkey", "stale", "german"):
    case("list-caller", [F1, *LIST[:3]], setting(), "GET", "/api/backups", caller)
case("list-authoff", [F1, *LIST[:3]], setting(full=TS.replace("auth_enabled: true", "auth_enabled: false")), "GET", "/api/backups", "anon")
case("list-unreadable", [F1, *LIST[:3]], setting(full="x: [\n"), "GET", "/api/backups")

CREATE = {"dyn": "/api/backup/create", "st": "/api/static/backup/create", "alias": "/api/backup/static/create"}
for lay, tree in (("single", [F1]), ("multi", [F1, FB]), ("dir", DIRT), ("root", [F1, FB]), ("twins", TWINS), ("missing", []), ("own", [F1]), ("multi", [F1])):
    for kind, path in CREATE.items():
        for env in ({}, STATIC):
            case(f"create-{kind}-{len(tree)}", tree + [FS], setting(layout=lay, env=env), "POST", path)
for extra in ("backup_keep_count: 1\n", "backup_keep_count: '2'\n", "backup_keep_count: 0\n"):
    old = [bak(f"dynamic.yml.2025010{i}_000000.bak", str(i)) for i in range(1, 5)] + [bak("dynamic.yml.old.bak", "x"), bak("xdynamic.yml.20250101_000000.bak", "x")]
    case("create-prune", [F1, *old], setting(extra), "POST", CREATE["dyn"])
    case("create-prune-env", [F1, *old], setting(env={"BACKUP_KEEP_COUNT": "3"}), "POST", CREATE["dyn"]) if "1" in extra else None
case("create-static-gone", [F1], setting(env=STATIC), "POST", CREATE["st"])
case("create-link", [{"path": "real.yml", "file": D}, {"path": "dynamic.yml", "link": "<CFG>/real.yml"}], setting(), "POST", CREATE["dyn"])
case("create-mode", [{**F1, "mode": 0o600}], setting(), "POST", CREATE["dyn"])
case("create-unreadable", [{**F1, "mode": 0o200}], setting(), "POST", CREATE["dyn"])
case("create-is-dir", [{"path": "dynamic.yml", "dir": True}], setting(), "POST", CREATE["dyn"])
case("create-crlf", [{"path": "dynamic.yml", "file": "a: 1\r\n\r\nb: \u00e9"}], setting(), "POST", CREATE["dyn"])
for caller in ("anon", "key", "badkey", "session-nocsrf", "stale", "german", "german-key"):
    for kind, path in CREATE.items():
        case(f"create-caller-{kind}", [F1, FS], setting(env=STATIC), "POST", path, caller)
        case(f"create-caller-none-{kind}", [], setting(layout="missing"), "POST", path, caller)


def rp(name):
    return "/api/restore/" + quote(name, safe="")


def dp(name):
    return "/api/backup/delete/" + quote(name, safe="")


T = "20260101_000000"
NAMES = [f"dynamic.yml.{T}.bak", f"b.yml.{T}.bak", f"traefik.yml.{T}.bak", f"routes.yml.{T}.bak", f"one__routes.yml.{T}.bak", f"two__routes.yml.{T}.bak", f"x.yml.{T}.bak",
         f"a__x.yml.{T}.bak", f"b__y.yaml.{T}.bak", f"y.yaml.{T}.bak", f"nothing.yml.{T}.bak", f"nothing.json.{T}.bak", f"manager.yml.{T}.bak"]
for lay, tree in (("single", [F1]), ("multi", [F1, FB]), ("dir", DIRT), ("twins", TWINS), ("same", [F1]), ("missing", [])):
    for env in ({}, STATIC):
        for n in NAMES:
            case(f"restore-{n}", tree + [FS] + [bak(x, f"# {x}\nrestored: 1\n") for x in NAMES], setting(layout=lay, env=env), "POST", rp(n))
BODIES = {"crlf": "a: 1\r\nb: 2", "empty": "", "comment": "# only\n", "null": "null\n", "utf8": "a: '\u00e9\U0001f600'\n", "template": "http:\n  routers:\n    a: {rule: \"{{ .X }}\"}\n",
          "big": "".join(f"a{i}: 1\n" for i in range(20000))}
for bname, text in BODIES.items():
    case(f"restore-body-{bname}", [F1, bak(NAMES[0], text)], setting(), "POST", rp(NAMES[0]))
case("restore-missing-target", [bak(NAMES[0])], setting(), "POST", rp(NAMES[0]))
case("restore-link-target", [{"path": "real/real.yml", "file": D}, {"path": "dynamic.yml", "link": "<CFG>/real/real.yml"}, bak(NAMES[0])], setting(), "POST", rp(NAMES[0]))
case("restore-dangling-target", [{"path": "real", "dir": True}, {"path": "dynamic.yml", "link": "<CFG>/real/real.yml"}, bak(NAMES[0])], setting(), "POST", rp(NAMES[0]))
case("restore-mode", [{**F1, "mode": 0o640}, bak(NAMES[0])], setting(), "POST", rp(NAMES[0]))
case("restore-readonly", [{**F1, "mode": 0o400}, bak(NAMES[0])], setting(), "POST", rp(NAMES[0]))
case("restore-locked-folder", [{"path": "tree/dynamic.yml", "file": D}, {"path": "tree", "mode": 0o555}, bak(NAMES[0])], setting(layout="dir"), "POST", rp(NAMES[0]))
case("restore-unreadable-backup", [F1, bak(NAMES[0], mode=0o200)], setting(), "POST", rp(NAMES[0]))
case("restore-keep", [F1, *[bak(f"dynamic.yml.2025010{i}_000000.bak", f"n: {i}\n") for i in range(1, 5)]], setting("backup_keep_count: 1\n"), "POST", rp("dynamic.yml.20250101_000000.bak"))
case("restore-acme", [F1, {"path": "acme.json", "file": "{}"}, bak(f"acme.json.{T}.bak", "{}")], setting(env=ACME), "POST", rp(f"acme.json.{T}.bak"))
DOCKER = "http://docker-proxy:2375"


def docker(status, body=""):
    return {DOCKER + "/version": {"status": 200, "body": "{\"ApiVersion\": \"1.44\"}"}, DOCKER + "/v1.44/containers/traefik/restart?t=10": {"status": status, "body": body}}


SIGNAL = {"RESTART_METHOD": "poison-pill", "SIGNAL_FILE_PATH": "<CFG>/signals/r.sig"}
STORE_OLD = json.dumps({"le": {"Account": {"Email": "a@x.test"}, "Certificates": [{"domain": {"main": "old.test"}, "certificate": "b2xk", "key": "b2xk"}]}}, indent=2)
STORE_NEW = json.dumps({"le": {"Account": {"Email": "a@x.test"}, "Certificates": [{"domain": {"main": "new.test"}, "certificate": "bmV3", "key": "bmV3"}] * 3}}, indent=2)
ACME_BAK = f"acme.json.{T}.bak"


def store(path="acme.json", text=STORE_OLD, mode=0o600):
    return {"path": path, "file": text, "mode": mode}


for body_name, body in (("longer", STORE_NEW), ("shorter", "{}"), ("empty", ""), ("same", STORE_OLD)):
    for caller in ("session", "key", "german", "anon", "session-nocsrf"):
        case(f"store-{body_name}", [F1, store(), bak(ACME_BAK, body)], setting(env={**ACME, **SIGNAL}), "POST", rp(ACME_BAK), caller)
for mode in (0o600, 0o644, 0o400):
    case(f"store-mode-{mode:o}", [F1, store(mode=mode), bak(ACME_BAK, STORE_NEW)], setting(env={**ACME, **SIGNAL}), "POST", rp(ACME_BAK), "german")
for sname, status, text in (("done", 204, ""), ("refused", 403, "no"), ("missing", 404, "{\"message\": \"no such container\"}"), ("error", 500, "x")):
    for caller in ("session", "german"):
        case(f"store-docker-{sname}", [F1, store(), bak(ACME_BAK, STORE_NEW)], setting(env=ACME), "POST", rp(ACME_BAK), caller, outbound=docker(status, text))
case("store-no-method", [F1, store(), bak(ACME_BAK, STORE_NEW)], setting(env={**ACME, "RESTART_METHOD": "none"}), "POST", rp(ACME_BAK))
case("store-signal-fails", [F1, store(), {"path": "signals", "file": "x"}, bak(ACME_BAK, STORE_NEW)], setting(env={**ACME, **SIGNAL}), "POST", rp(ACME_BAK))
case("store-gone", [F1, bak(ACME_BAK, STORE_NEW)], setting(env={**ACME, **SIGNAL}), "POST", rp(ACME_BAK))
case("store-same-second", [F1, store(), bak("acme.json.20251218_232000.bak", STORE_NEW)], setting(env={**ACME, **SIGNAL}), "POST", rp("acme.json.20251218_232000.bak"))
case("store-is-a-config-name", [F1, store("le/dynamic.yml"), bak(NAMES[0])], setting(env={**SIGNAL, "ACME_JSON_PATH": "<CFG>/le/dynamic.yml"}), "POST", rp(NAMES[0]))
STORES = {
    "folder": ({"ACME_JSON_PATH": "<CFG>/le"}, [store("le/acme.json"), store("le/b.json", "{}")], ["acme.json", "b.json", "le-acme.json", "c.json"]),
    "two": ({"ACME_JSON_PATH": "<CFG>/le/acme.json,<CFG>/zs/acme.json"}, [store("le/acme.json"), store("zs/acme.json", "{}")], ["acme.json", "le-acme.json", "zs-acme.json"]),
    "clash": ({"ACME_JSON_PATH": "<CFG>/a/le/acme.json,<CFG>/b/le/acme.json"}, [store("a/le/acme.json"), store("b/le/acme.json", "{}")], ["acme.json", "le-acme.json"]),
    "one-gone": ({"ACME_JSON_PATH": "<CFG>/le/acme.json,<CFG>/zs/acme.json"}, [store("le/acme.json")], ["acme.json", "le-acme.json"]),
    "read-only": ({"ACME_JSON_PATH": "<CFG>/le/acme.json,<CFG>/zs/b.json"}, [store("le/acme.json"), store("zs/b.json", "{}", 0o400)], ["acme.json"]),
}
for sname, (env, files, origs) in STORES.items():
    st = setting(env={**env, **SIGNAL})
    baks = [bak(f"{o}.{T}.bak", STORE_NEW) for o in origs]
    case(f"stores-list-{sname}", [F1, *files, *[bak(f"{o}.2026010{i + 1}_000000.bak", STORE_NEW) for i, o in enumerate(origs)]], st, "GET", "/api/backups")
    for o in origs:
        case(f"stores-{sname}", [F1, *files, *baks], st, "POST", rp(f"{o}.{T}.bak"), "german")
STORE_LIMIT = {}
for i in range(5):
    last = STORE_LIMIT[i - 1] if i else None
    STORE_LIMIT[i] = case(f"store-limit-{i}", [F1, store(), bak(ACME_BAK, STORE_NEW)], setting(env={**ACME, **SIGNAL}), "POST", rp(ACME_BAK), rates=(last["files"].get(".rate_limits.json") or last["before"][".rate_limits.json"]) if i else None)
case("restore-acme-unset", [F1, bak(f"acme.json.{T}.bak", "{}")], setting(env={"ACME_JSON_PATH": "<CFG>/other.json"}), "POST", rp(f"acme.json.{T}.bak"))
BAD = ["manager.yml", "..", ".", f"../dynamic.yml.{T}.bak", f"..dynamic.yml.{T}.bak", f"dynamic.yml.{T}.bak\n", f"dynamic.yml.{T}.bak.x", f"dynamic.yml.{T}", "dynamic.yml", "x'y\".yml", "caf\u00e9",
       f"dynamic.yml.{T}.BAK", f"no.toml.{T}.bak", f"a+b.yml.{T}.bak", "x.bak", f"dynamic.yml.2026_1.bak", f" dynamic.yml.{T}.bak", f"dynamic.yml.{T}.bak ", ".git-push.lock", "git-repo", "%2e%2e"]
for n in BAD:
    case("restore-bad", [F1, bak(NAMES[0])], setting(), "POST", rp(n))
    case("delete-bad", [F1, bak(NAMES[0])], setting(), "POST", dp(n))
for what, p in (("restore", rp), ("delete", dp)):
    for link in ("<CFG>/dynamic.yml", "<CFG>/backups/dynamic.yml.20250101_000000.bak", "<CFG>/none", "/etc/passwd"):
        case(f"{what}-link", [F1, bak("dynamic.yml.20250101_000000.bak"), {"path": f"backups/{NAMES[0]}", "link": link}], setting(), "POST", p(NAMES[0]))
    case(f"{what}-folder", [F1, {"path": f"backups/{NAMES[0]}", "dir": True}], setting(), "POST", p(NAMES[0]))
    case(f"{what}-no-folder", [F1], setting(), "POST", p(NAMES[0]))
    for caller in ("anon", "key", "badkey", "session-nocsrf", "stale", "german", "german-key"):
        case(f"{what}-caller", [F1, bak(NAMES[0])], setting(), "POST", p(NAMES[0]), caller)
        case(f"{what}-caller-none", [F1], setting(), "POST", p(NAMES[0]), caller)
        case(f"{what}-caller-odd", [F1, bak(NAMES[10])], setting(), "POST", p(NAMES[10]), caller)
    case(f"{what}-json-body", [F1, bak(NAMES[0])], setting(), "POST", p(NAMES[0]), body={"x": 1})
    case(f"{what}-get", [F1, bak(NAMES[0])], setting(), "GET", p(NAMES[0]))
for n in NAMES[:3]:
    case("delete", [F1, *[bak(x) for x in NAMES]], setting(), "POST", dp(n))
case("delete-mode", [F1, bak(NAMES[0], mode=0o400)], setting(), "POST", dp(NAMES[0]))

ME = "Traefik Manager <traefik-manager@localhost>"


def stream(commits, start=1765000000, tz="+0000"):
    out, mark = [], 0
    for i, (msg, files) in enumerate(commits):
        blobs = []
        for path, body in files.items():
            if body is None:
                blobs.append(f"D {json.dumps(path, ensure_ascii=False) if chr(34) in path or chr(10) in path else path}\n")
                continue
            mode, text = body if isinstance(body, tuple) else ("100644", body)
            blobs.append(f"M {mode} inline {path}\ndata {len(text.encode())}\n{text}\n")
        out.append(f"commit refs/heads/main\nmark :{i + 1}\nauthor {ME} {start + i * 60} {tz}\ncommitter {ME} {start + i * 61} {tz}\ndata {len(msg.encode())}\n{msg}\n"
                   + (f"from :{i}\n" if i else "") + "".join(blobs) + "\n")
    return "".join(out)


HIST = [("first", {"dynamic/dynamic.yml": D, "static/traefik.yml": S}), ("change web | pipe", {"dynamic/dynamic.yml": B}),
        ("add and delete", {"dynamic/new.yml": "  a: 1\n\n", "dynamic/dynamic.yml": None}), ("rename", {"dynamic/new.yml": None, "dynamic/renamed.yml": "  a: 1\n\n"}),
        ("crlf and spaces\n\nbody text", {"dynamic/crlf.yml": "a: 1\r\nb: 2\r\n\r\n", "README.md": "hello\n"}), ("  spaces  ", {"dynamic/link.yml": ("120000", "/etc/passwd")}),
        ("mode", {"dynamic/crlf.yml": ("100755", "a: 1\r\nb: 2\r\n\r\n")}), ("unicode \u00e9 \u4e2d", {"dynamic/u.yml": "\u00e9\u3000"}), ("empty", {"dynamic/empty.yml": ""}), ("nothing", {})]
MANY = [(f"commit {i}", {"dynamic/dynamic.yml": f"n: {i}\n"}) for i in range(60)]
WIDE = [("base", {f"dynamic/f{i:03d}.yml": f"{i}\n" for i in range(40)}), ("all", {f"dynamic/f{i:03d}.yml": f"{i}\n{i}\n" for i in range(40)})]
HOSTREPO, AGENTREPO = "backups/git-repo", "backups/git-agent-a1"
GIT = "git_backup_enabled: true\ngit_backup_repo: https://git.example.test/r.git\n"
AGENTS = {"path": "agents.yml", "file": "agents:\n- {id: a1, name: Edge One, url: 'http://agent.test:9000/', api_key: agent-key-1}\n"
          "- {id: a2, name: box, url: 'http://agent.test:9002', api_key: k2, git_host_branch: main, static_config_path: /etc/traefik/static.toml}\n"
          "- {id: a3, name: '  ', url: 'http://agent.test:9003', api_key: k3, git_host_branch: 'x y', static_config_path: ' /x/st.yml '}\n"}
for sname, extra in (("on", GIT), ("off", GIT.replace("true", "false")), ("none", ""), ("blank", "git_backup_enabled: true\ngit_backup_repo: '  '\n")):
    for cname, clones in (("clone", {HOSTREPO: stream(HIST), AGENTREPO: stream(MANY)}), ("no-clone", {}), ("empty-clone", {HOSTREPO: "", AGENTREPO: ""}), ("tz", {HOSTREPO: stream(HIST[:2], tz="+0530")})):
        for q in ("", "?agent_id=a1", "?agent_id=a2", "?agent_id=a3", "?agent_id=nope", "?agent_id=%20", "?agent_id=%20a1%20"):
            if sname != "on" and (cname != "clone" or q in ("?agent_id=%20", "?agent_id=a2")):
                continue
            for r in ("status", "commits"):
                case(f"git-{r}-{sname}-{cname}", [F1, AGENTS], setting(extra), "GET", f"/api/backup/git/{r}{q}", clones=clones)


def shas(text):
    d = TMP / "sha"
    d.mkdir()
    subprocess.run(["git", "init", "--quiet", "-b", "main"], cwd=d, env=GITENV, check=True)
    subprocess.run(["git", "fast-import", "--quiet"], cwd=d, env=GITENV, check=True, input=text.encode())
    out = subprocess.run(["git", "log", "--format=%H %T"], cwd=d, env=GITENV, check=True, capture_output=True, text=True).stdout.split()
    blob = subprocess.run(["git", "rev-parse", "HEAD:README.md"], cwd=d, env=GITENV, capture_output=True, text=True).stdout.strip()
    shutil.rmtree(d)
    return out[::2], out[1::2], blob


for hname, hist in (("hist", HIST), ("wide", WIDE)):
    text = stream(hist)
    commits, trees, blob = shas(text)
    extra_ids = [commits[0][:7], commits[0][:12], trees[0], blob] if hname == "hist" else []
    for sha in commits + extra_ids:
        case(f"git-diff-{hname}", [F1], setting(GIT), "GET", f"/api/backup/git/commit/{sha}/diff", clones={HOSTREPO: text})
HISTORY = stream(HIST)
LAST = shas(HISTORY)[0][0]
for sha in ("0123abcd", "HEAD", "abcdef", "ABCDEF12", "0" * 40, "0" * 41, "main", "..", "--stat", "0123abc%0a", "0123abcd..main"):
    case("git-diff-sha", [F1], setting(GIT), "GET", f"/api/backup/git/commit/{sha}/diff", clones={HOSTREPO: HISTORY})
for q in ("?agent_id=a1", "?agent_id=nope", "?agent_id=a2"):
    case("git-diff-agent", [F1, AGENTS], setting(GIT), "GET", f"/api/backup/git/commit/{LAST}/diff{q}", clones={AGENTREPO: HISTORY})
case("git-diff-none", [F1], setting(GIT), "GET", f"/api/backup/git/commit/{LAST}/diff")

for q in ("", "?agent_id=a1", "?agent_id=nope", "?agent_id=a2"):
    case("git-reset", [F1, AGENTS, bak(NAMES[0])], setting(GIT), "DELETE", f"/api/backup/git/repo{q}", clones={HOSTREPO: HISTORY, AGENTREPO: HISTORY})
GP, GT, GR = "/api/backup/git/push", "/api/backup/git/test", "/api/backup/git/repo"
for caller in ("anon", "key", "badkey", "session-nocsrf", "stale", "german", "german-key"):
    case("git-reset-caller", [F1], setting(GIT), "DELETE", GR, caller, clones={HOSTREPO: HISTORY})
    case("git-reset-caller-agent", [F1, AGENTS], setting(GIT), "DELETE", GR + "?agent_id=nope", caller)
    for r in ("status", "commits", f"commit/{LAST}/diff"):
        case("git-read-caller", [F1, AGENTS], setting(GIT), "GET", f"/api/backup/git/{r}", caller, clones={HOSTREPO: HISTORY})
        case("git-read-caller-agent", [F1, AGENTS], setting(GIT), "GET", f"/api/backup/git/{r}?agent_id=nope", caller)
    case("git-push-caller", [F1, AGENTS], setting(GIT), "POST", GP, caller, body={}, script={})
    case("git-push-caller-fail", [F1, AGENTS], setting(GIT.replace("git.example", "meta.example")), "POST", GP, caller, body={}, script={})
    case("git-push-caller-agent", [F1, AGENTS], setting(GIT), "POST", GP + "?agent_id=nope", caller, body={}, script={})
    case("git-test-caller", [F1], setting(GIT), "POST", GT, caller, body={}, script={})
    case("git-test-caller-bad", [F1], setting(GIT), "POST", GT, caller, body={"repo_url": "file:///x"}, script={})

CRED = GIT + "git_backup_username: bob\ngit_backup_token: stored-token\n"
USERINFO = "git_backup_enabled: true\ngit_backup_repo: https://bob:pw-secret@git.example.test/r.git\ngit_backup_token: stored-token\n"
TESTS = [None, {}, {"repo_url": ""}, {"repo_url": "https://git.example.test/r.git"}, {"repo_url": " https://git.example.test/r.git/ "}, {"repo_url": "HTTPS://GIT.example.test/r.git"},
         {"repo_url": "https://other.example.test/r.git"}, {"repo_url": "https://other.example.test/r.git", "token": "typed", "username": "al"}, {"token": "typed"}, {"username": "al"}, {"token": "  "},
         {"repo_url": "http://git.example.test/r.git"}, {"repo_url": "https://git.example.test:8443/r.git"}, {"repo_url": "https://meta.example.test/r.git"}, {"repo_url": "https://none.example.test/r"},
         {"repo_url": "http://169.254.169.254/r"}, {"repo_url": "file:///etc"}, {"repo_url": "ext::sh -c x"}, {"repo_url": "/tmp/x"}, {"repo_url": "ssh://git@git.example.test/r.git"},
         {"repo_url": "git://git.example.test/r.git"}, {"repo_url": "https://***@git.example.test/r.git"}, {"repo_url": "https://***@other.example.test/r.git"}, {"repo_url": "https://git.example.test/***"},
         {"repo_url": 5}, {"repo_url": ["x"]}, {"username": 5}, {"token": 5}, {"repo_url": None}, {"repo_url": 0}, {"repo_url": "https://a@b@git.example.test/r"}, {"repo_url": "https://git.example.test#@x/r"}]
for sname, extra in (("cred", CRED), ("userinfo", USERINFO), ("none", "")):
    for i, b in enumerate(TESTS):
        case(f"git-test-{sname}-{i}", [F1], setting(extra), "POST", GT, body=b, script={})
for i, b in enumerate(["[1]", "[]", "{", "5", "\"x\"", "null", ""]):
    case(f"git-test-raw-{i}", [F1], setting(CRED), "POST", GT, body=b, script={})
    case(f"git-push-raw-{i}", [F1], setting(CRED), "POST", GP, body=b, script={})
case("git-test-form", [F1], setting(CRED), "POST", GT, body="repo_url=x", ctype="application/x-www-form-urlencoded", script={})
for sname, extra in (("cred", CRED), ("userinfo", USERINFO)):
    for i, sc in enumerate([{"rc": 128, "err": "fatal: could not read stored-token for https://bob:pw-secret@git.example.test/"}, {"rc": 128, "err": ""}, {"rc": 1, "err": "warning: x\nfatal: y"}]):
        for caller in ("session", "german"):
            case(f"git-test-err-{sname}-{i}", [F1], setting(extra), "POST", GT, caller, body={}, script=sc)

for lay, tree in (("single", [F1]), ("multi", [F1, FB]), ("dir", DIRT), ("root", [F1, FB]), ("twins", TWINS), ("missing", []), ("own", [F1])):
    for env in ({}, STATIC):
        case("git-push", tree + [FS], setting(CRED, layout=lay, env=env), "POST", GP, body={}, script={})
MSG = [None, {}, {"message": ""}, {"message": " hello "}, {"message": "a\nb"}, {"message": None}, {"message": 5}, {"message": "caf\u00e9 {action}"}, {"x": 1}, {"message": ["a"]}, {"message": True}]
for i, b in enumerate(MSG):
    case(f"git-push-msg-{i}", [F1], setting(CRED), "POST", GP, body=b, script={})
for i, extra in enumerate(["git_backup_commit_message: 'x {action} {action} {timestamp}'\n", "git_backup_commit_message: '{other}'\n", "git_backup_commit_message: ''\n", "git_backup_branch: dev/x\n",
                           "git_backup_branch: 'a b;c'\n", "git_backup_branch: -x\n", "git_backup_branch: ''\n", "git_backup_username: ''\n", "git_backup_enabled: false\n", "git_backup_auto_push: false\n"]):
    key = extra.split(":")[0]
    case(f"git-push-set-{i}", [F1], setting("".join(x + "\n" for x in CRED.splitlines() if not x.startswith(key + ":")) + extra), "POST", GP, body={}, script={})
SCRIPTS = {"same": {"same": True}, "commit": {"commit": "error: stored-token refused"}, "push": {"push": "remote: denied\nfatal: https://bob:pw-secret@git.example.test stored-token"}}
for sname, sc in SCRIPTS.items():
    for extra in (CRED, USERINFO):
        for caller in ("session", "german"):
            case(f"git-push-{sname}", [F1], setting(extra), "POST", GP, caller, body={}, script=sc)
for url in ("", "file:///x", "https://meta.example.test/r", "https://none.example.test/r", "ssh://git@git.example.test/r", "git://git.example.test/r", "https://203.0.113.9/r", "nourl"):
    for caller in ("session", "german"):
        case("git-push-url", [F1, AGENTS], setting(f"git_backup_repo: '{url}'\n"), "POST", GP, caller, body={}, script={})
        case("git-push-url-agent", [F1, AGENTS], setting(f"git_backup_repo: '{url}'\n"), "POST", GP + "?agent_id=a1", caller, body={}, script={}, outbound={})


def agent_out(port, files=None, static=None, **kw):
    out = {f"http://agent.test:{port}/api/configs": {"status": 200, "body": json.dumps({"files": files if files is not None else [{"name": "dynamic.yml", "content": D}]}), **kw}}
    if static is not None:
        out[f"http://agent.test:{port}/api/static"] = static
    return out


OKS = {"status": 200, "body": json.dumps({"content": S})}
for aid, port in (("a1", 9000), ("a2", 9002), ("a3", 9003)):
    for st in (None, OKS, {"status": 404, "body": "{}"}, {"status": 200, "body": "nope"}, {"status": 200, "body": "{}"}, {"status": 500, "body": ""}):
        case(f"git-push-agent-{aid}", [F1, AGENTS], setting(CRED.replace("r.git", "r.git") + ("git_backup_branch: trunk\n" if aid == "a2" else "")), "POST", GP + f"?agent_id={aid}",
             body={"message": "m"} if st is OKS else {}, script={}, outbound=agent_out(port, static=st))
case("git-push-agent-same-branch", [F1, AGENTS], setting(CRED), "POST", GP + "?agent_id=a2", body={}, script={}, outbound=agent_out(9002))
for i, files in enumerate([[], [{"name": "a/b/c.yml", "content": "x"}, {"name": " d.yml ", "content": "y\r\n"}], [{"name": "", "content": "x"}, {"name": None, "content": "x"}], [{"name": "x.yml", "content": ""}],
                           [{"name": "a.yml", "content": "1"}, {"name": "a.yml", "content": "2"}]]):
    case(f"git-push-agent-files-{i}", [F1, AGENTS], setting(CRED), "POST", GP + "?agent_id=a1", body={}, script={}, outbound=agent_out(9000, files))
for i, kw in enumerate([{"status": 401, "reason": "Unauthorized"}, {"status": 502, "reason": "Bad Gateway"}, {"body": "<html>"}, {"body": ""}]):
    for caller in ("session", "german"):
        case(f"git-push-agent-err-{i}", [F1, AGENTS], setting(CRED), "POST", GP + "?agent_id=a1", caller, body={}, script={}, outbound=agent_out(9000, **kw))
case("git-push-agent-redirect", [F1, AGENTS], setting(CRED), "POST", GP + "?agent_id=a1", body={}, script={}, outbound=agent_out(9000, status=302, headers={"Location": "https://x/"}))
for sname, sc in SCRIPTS.items():
    case(f"git-push-agent-{sname}", [F1, AGENTS], setting(CRED), "POST", GP + "?agent_id=a1", body={}, script=sc, outbound=agent_out(9000))


RD, RB, RS = "http:\n  routers:\n    past: {rule: Host(`p`), service: web}", "http:\n  routers:\n    past-b: {rule: Host(`pb`), service: b}", "log:\n  level: DEBUG"
RESTORES = {
    "both": {"dynamic/dynamic.yml": RD, "dynamic/b.yml": RB, "static/traefik.yml": RS},
    "dynamic": {"dynamic/dynamic.yml": RD},
    "static": {"static/traefik.yml": RS},
    "flat": {"dynamic.yml": RD, "b.yml": RB, "traefik.yml": RS, "x.yml": "flat: 1", "routes.yml": "flat: 1"},
    "none": {"README.md": "hello", "dynamic/other.yml": RD},
    "empty": {"dynamic/dynamic.yml": "", "dynamic/b.yml": RB},
    "blank": {"dynamic/dynamic.yml": "\n \n", "dynamic.yml": RD},
    "folders": {"dynamic/a/x.yml": "a: 9", "dynamic/b/x.yml": "b: 9", "dynamic/y.yaml": "y: 9", "dynamic/dynamic.yml": RD, "dynamic/gone.yml": RB, "dynamic/one/routes.yml": "one: 9", "dynamic/two/routes.yml": "two: 9"},
    "newline": {"dynamic/dynamic.yml": RD + "\n", "static/traefik.yml": RS + "\n\n"},
    "crlf": {"dynamic/dynamic.yml": "a: 1\r\nb: 2"},
    "broken": {"dynamic/dynamic.yml": "http: ["},
    "link": {"dynamic/dynamic.yml": ("120000", "/etc/passwd"), "dynamic/b.yml": RB},
    "exec": {"dynamic/dynamic.yml": ("100755", RD)},
    "own": {"dynamic/dynamic.yml": RD, "dynamic/manager.yml": "auth_enabled: false"},
}
RP = "/api/backup/git/restore/"
RTREE = {"single": [F1, FS], "multi": [F1, FB, FS], "dir": DIRT + [FS], "twins": TWINS + [FS], "missing": [FS], "own": [F1, FS], "same": [F1, FS]}
for hname, files in RESTORES.items():
    text = stream([("save", files)])
    sha = shas(text)[0][0]
    for lay, tree in RTREE.items():
        for env in ({}, STATIC):
            case(f"git-restore-{hname}", tree, setting(GIT, layout=lay, env=env), "POST", RP + sha, clones={HOSTREPO: text})
    case(f"git-restore-{hname}-de", RTREE["multi"], setting(GIT, layout="multi", env=STATIC), "POST", RP + sha[:7], "german", clones={HOSTREPO: text})
OLDER = stream([("one", RESTORES["both"]), ("two", {"dynamic/dynamic.yml": "http: {}", "dynamic/b.yml": None})])
NEW, OLD = shas(OLDER)[0]
for sha in (NEW, OLD, OLD[:7], OLD[:12]):
    case("git-restore-older", RTREE["multi"], setting(GIT, layout="multi", env=STATIC), "POST", RP + sha, clones={HOSTREPO: OLDER})
for sha in ("0123abcd", "HEAD", "abcdef", "ABCDEF12", "0" * 40, "0" * 41, "main", "--stat", shas(OLDER)[1][0]):
    case("git-restore-sha", RTREE["multi"], setting(GIT, layout="multi", env=STATIC), "POST", RP + sha, clones={HOSTREPO: OLDER})
for caller in CALLERS:
    case("git-restore-caller", RTREE["multi"], setting(GIT, layout="multi", env=STATIC), "POST", RP + OLD, caller, clones={HOSTREPO: OLDER})
    case("git-restore-caller-unknown", [F1, AGENTS], setting(GIT), "POST", RP + OLD + "?agent_id=nope", caller, clones={HOSTREPO: OLDER})
    case("git-restore-caller-no-clone", [F1, AGENTS], setting(GIT), "POST", RP + OLD, caller)
case("git-restore-get", [F1], setting(GIT), "GET", RP + OLD, clones={HOSTREPO: OLDER})
case("git-restore-off", RTREE["multi"], setting(GIT.replace("true", "false"), layout="multi"), "POST", RP + OLD, clones={HOSTREPO: OLDER})
case("git-restore-unreadable", RTREE["multi"], setting(full="x: [\n"), "POST", RP + OLD, clones={HOSTREPO: OLDER})
case("git-restore-keep", [F1, *[bak(f"dynamic.yml.2025010{i}_000000.bak", f"n: {i}\n") for i in range(1, 5)]], setting(GIT + "backup_keep_count: 2\n"), "POST", RP + OLD, clones={HOSTREPO: OLDER})
case("git-restore-link-target", [{"path": "real/real.yml", "file": D}, {"path": "dynamic.yml", "link": "<CFG>/real/real.yml"}], setting(GIT), "POST", RP + OLD, clones={HOSTREPO: OLDER})
case("git-restore-mode", [{**F1, "mode": 0o640}], setting(GIT), "POST", RP + OLD, clones={HOSTREPO: OLDER})
case("git-restore-readonly", [{**F1, "mode": 0o400}], setting(GIT), "POST", RP + OLD, clones={HOSTREPO: OLDER})

CFGS = "http://agent.test:9000/api/configs"


def agent_has(names, single=False, post=None, **kw):
    body = {"files": [{"name": n, "content": f"now: {n}\n"} for n in names]}
    if single is not None:
        body["single"] = single
    return {"GET " + CFGS: {"status": 200, "body": json.dumps(body), **kw}, "POST " + CFGS: post or {"status": 200, "body": "{\"ok\": true}"}}


ACOMMITS = {
    "one": {"dynamic/dynamic.yml": RD},
    "several": {"dynamic/dynamic.yml": RD, "dynamic/b.yml": RB, "static/traefik.yml": RS},
    "stale": {"dynamic/dynamic.yml": RD, "dynamic/deleted.yml": RB},
    "none": {"static/traefik.yml": RS, "README.md": "x"},
    "newline": {"dynamic/dynamic.yml": RD + "\n"},
    "empty": {"dynamic/dynamic.yml": "", "dynamic/b.yml": RB},
    "odd": {"dynamic/dynamic.yml": RD, "dynamic/acme.json": "{}", "dynamic/sub/b.yml": RB, "dynamic/link.yml": ("120000", "/etc/passwd")},
    "unicode": {"dynamic/dynamic.yml": "caf\u00e9: \"\U0001F600\""},
}
for hname, files in ACOMMITS.items():
    text = stream([("save", files)])
    sha = shas(text)[0][0]
    for aname, out in (("all", agent_has(["b.yml", "dynamic.yml"])), ("fewer", agent_has(["dynamic.yml"])), ("single", agent_has(["dynamic.yml"], True)), ("old", agent_has(["dynamic.yml"], None)),
                       ("bare", agent_has([])), ("bare-single", agent_has([], True)), ("bare-old", agent_has([], None)), ("refuses", agent_has(["b.yml", "dynamic.yml"], post={"status": 409, "reason": "Conflict", "body": "{}"}))):
        case(f"git-restore-agent-{hname}-{aname}", [F1, AGENTS], setting(GIT), "POST", RP + sha + "?agent_id=a1", clones={AGENTREPO: text}, outbound=out)
text = stream([("save", ACOMMITS["several"])])
ASHA = shas(text)[0][0]
for q in ("a1", "%20a1%20", "a2", "nope"):
    for caller in ("session", "german", "key", "anon"):
        case("git-restore-agent-who", [F1, AGENTS], setting(GIT), "POST", RP + ASHA + f"?agent_id={q}", caller, clones={AGENTREPO: text}, outbound=agent_has(["b.yml", "dynamic.yml"]))
case("git-restore-agent-sha", [F1, AGENTS], setting(GIT), "POST", RP + "0123abcd?agent_id=a1", clones={AGENTREPO: text}, outbound=agent_has(["b.yml", "dynamic.yml"]))

LIMIT = {}
for i in range(12):
    LIMIT[i] = case(f"restore-limit-{i}", [F1, bak(NAMES[0])], setting(), "POST", rp(NAMES[0]), rates=(LIMIT[i - 1]["files"].get(".rate_limits.json") or LIMIT[i - 1]["before"][".rate_limits.json"]) if i else None)
case("restore-limit-delete", [F1, bak(NAMES[0])], setting(), "POST", dp(NAMES[0]), rates=LIMIT[11]["before"][".rate_limits.json"])

keys = [(c["setting"], c["caller"], c["request"], c["path"]) for c in cases]
if len(set(keys)) != len(keys):
    shutil.rmtree(TMP, ignore_errors=True)
    sys.exit(f"duplicate case key: {[k for k in keys if keys.count(k) > 1][:3]}")
meta_settings = {k: {"yaml": v["yaml"].replace(C, "<TMP>/config"), "env": {ek: ev.replace(C, "<CFG>") for ek, ev in v["env"].items()}} for k, v in SETTINGS.items() if k != "_pop"}
meta = {"dns": DNS, "new_password": "", "env": {"BACKUP_DIR": "<CFG>/backups", "DOCKER_HOST": os.environ["DOCKER_HOST"]}, "now": NOW, "secret_key": os.environ["SECRET_KEY"], "otp_key": OTP_KEY,
        "settings": meta_settings, "inactivity_minutes": 30, "trusted_proxies": os.environ["TRUSTED_PROXIES"]}
if problems := harness.mark(cases, HERE, "views", draft=True):
    sys.exit("\n".join(problems[:20]))
blob = json.dumps({"meta": meta, "cases": cases}, sort_keys=True, ensure_ascii=False, indent=0).encode() + b"\n"
blob = blob.replace(str(TMP).encode(), b"<TMP>")
target = HERE / "views.json.gz"
shutil.rmtree(TMP, ignore_errors=True)
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.name} is out of date: run python -I {Path(__file__).relative_to(ROOT)}")
    print(f"{target.name}: {len(cases)} cases, up to date")
else:
    target.write_bytes(gzip.compress(blob, mtime=0))
    print(f"wrote {len(cases)} cases, {sum(1 for c in cases if c['status'] == 500)} v1 500s")
