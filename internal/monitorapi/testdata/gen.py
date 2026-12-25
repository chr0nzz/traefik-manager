import gzip
import json
import os
import shutil
import sys
from pathlib import Path

sys.dont_write_bytecode = True
HERE = Path(__file__).resolve().parent
os.environ["TM_VIEWS_PREFIX"] = "tm-monitorapi-"
os.environ["TM_VIEWS_SECRET_KEY"] = "monitorapi-corpus-secret-key-0123456789ab"
sys.path.insert(0, str(HERE.parents[1] / "viewtest"))

import harness  # noqa: E402
from harness import BASE, CFG, NOW, OTP_KEY, ROOT, SETTINGS, TMP, V1, run  # noqa: E402

from core import env as env_mod  # noqa: E402

if os.geteuid() == 0:
    sys.exit("run as a normal user: root can write everywhere")
C = str(CFG)
SRC = (V1 / "core" / "env.py").read_text()
END = "MULTI_CONFIG = len(CONFIG_PATHS) > 1"
START = "_config_dir = os.environ.get('CONFIG_DIR', '').strip()"
BLOCK = SRC[SRC.index(START):SRC.index(END) + len(END)]
VARS = ("CONFIG_DIR", "CONFIG_PATHS", "CONFIG_PATH", "STATIC_CONFIG_PATH", "BACKUP_DIR", "TM_TRAEFIK_LABELS")
os.umask(0o022)
os.getpid = lambda: 4242
TREE = []
_orig_reset = harness.reset


def _open(path):
    for root, dirs, _files in os.walk(path):
        os.chmod(root, 0o755)
        for d in dirs:
            if not os.path.islink(os.path.join(root, d)):
                os.chmod(os.path.join(root, d), 0o755)


def _reset(spec, rates=None):
    _open(C)
    for p in CFG.iterdir():
        if p.name not in (".secret_key", ".otp_key"):
            shutil.rmtree(p) if p.is_dir() and not p.is_symlink() else p.unlink()
    for k in VARS:
        os.environ.pop(k, None)
    _orig_reset(spec, rates)
    for e in TREE:
        p = CFG / e["path"]
        p.parent.mkdir(parents=True, exist_ok=True)
        if e.get("dir"):
            p.mkdir(parents=True, exist_ok=True)
        elif "link" in e:
            os.symlink(e["link"].replace("<CFG>", C), p)
        elif "file" in e:
            p.write_text(e["file"])
    exec(BLOCK, env_mod.__dict__)
    env_mod.BACKUP_DIR = os.environ.get("BACKUP_DIR", "/app/backups")
    static = os.environ.get("STATIC_CONFIG_PATH", "").strip()
    env_mod.STATIC_CONFIG_DIRS = [static] if static else []
    harness.tm._storage_probe_cache.update(at=0.0, problems=[])
    for e in reversed(TREE):
        if e.get("mode"):
            os.chmod(CFG / e["path"], e["mode"])


harness.reset = _reset
SETTINGS.clear()
cases = []


def snapshot():
    out = {}
    skip = {".secret_key", ".otp_key", "notifications.yml", ".rate_limits.json", "manager.yml"}
    for root, dirs, names in os.walk(C):
        rel = "" if root == C else os.path.relpath(root, C) + "/"
        if not rel:
            dirs[:] = [d for d in dirs if d != ".locks"]
        for d in dirs:
            p = os.path.join(root, d)
            if not os.path.islink(p):
                out[rel + d + "/"] = "dir:%o" % (os.lstat(p).st_mode & 0o777)
        for n in names + [d for d in dirs if os.path.islink(os.path.join(root, d))]:
            p = os.path.join(root, n)
            if (not rel and n in skip) or n.endswith(".lock"):
                continue
            if os.path.islink(p):
                out[rel + n] = "link:" + os.readlink(p).replace(C, "<CFG>")
                continue
            out[rel + n] = "%o:" % (os.lstat(p).st_mode & 0o777) + open(p).read()
    return out


def add(name, path="/api/storage/status", tree=(), caller="session", **env):
    env = {k: v for k, v in {"BACKUP_DIR": "<CFG>/backups", "CONFIG_PATHS": "<CFG>/dyn/dynamic.yml", **env}.items() if v is not None}
    key = json.dumps(sorted(env.items()))
    SETTINGS[key] = {"yaml": BASE, "env": {k: v.replace("<CFG>", C) for k, v in env.items()}}
    TREE[:] = [{"path": "dyn", "dir": True}, *[dict(e) for e in tree]]
    got = run(key, caller, (name, "GET", path, None, None))
    got["resp_body"] = got["resp_body"].replace(C, "<CFG>")
    got["logs"] = [[lv, m.replace(C, "<CFG>")] for lv, m in got["logs"]]
    got.update(tree=[dict(e) for e in TREE], cfg=True, after_tree=snapshot())
    if got["status"] == 500:
        sys.exit(f"v1 answered 500: {name}")
    cases.append(got)


def d(path, mode=None):
    return [{"path": path, "dir": True}] + ([{"path": path, "mode": mode}] if mode else [])


def f(path, mode=None):
    return [{"path": path, "file": "api: {}\n"}] + ([{"path": path, "mode": mode}] if mode else [])


for caller in harness.CALLERS:
    add("health", "/api/health", caller=caller)
    add("storage", caller=caller)
    add("storage-broken", caller=caller, tree=d("backups", 0o500))
S = "<CFG>/st/traefik.yml"
TREES = {
    "fresh": [], "backups": d("backups"), "backups-ro": d("backups", 0o500), "backups-blocked": d("ro", 0o500), "config-ro": [{"path": ".", "mode": 0o500}], "dynamic-ro": [{"path": "dyn", "mode": 0o555}],
    "backups-file": f("backups"), "backups-file-ro": f("backups", 0o400), "backups-link": d("real") + [{"path": "backups", "link": "<CFG>/real"}], "backups-dangling": [{"path": "backups", "link": "<CFG>/none"}],
    "static": f("st/traefik.yml"), "static-ro": f("st/traefik.yml", 0o444), "static-dir-ro": f("st/traefik.yml") + [{"path": "st", "mode": 0o555}], "static-gone-ro": d("st", 0o555), "static-is-dir": d("st/traefik.yml"),
    "locked": d("backups", 0o600), "left-over": d("backups") + [{"path": "backups/.tm-write-probe.4242", "file": "probe"}],
}
for tname, tree in TREES.items():
    add(f"tree-{tname}", tree=tree)
    add(f"tree-{tname}-static", tree=tree, STATIC_CONFIG_PATH=S)
    add(f"tree-{tname}-blocked", tree=tree, BACKUP_DIR="<CFG>/ro/a/b")
add("deep", BACKUP_DIR="<CFG>/a/b/c")
add("under-a-file", tree=f("file"), BACKUP_DIR="<CFG>/file/a/b")
add("quote", tree=d("it's \u00e9", 0o500), BACKUP_DIR="<CFG>/it's \u00e9")
add("same-folder", tree=[{"path": ".", "mode": 0o500}], BACKUP_DIR="<CFG>/", CONFIG_PATHS="<CFG>/dynamic.yml,<CFG>/x.yml", STATIC_CONFIG_PATH="<CFG>/traefik.yml")
add("dots", tree=d("backups", 0o500), BACKUP_DIR="<CFG>/dyn/../backups/.")
add("several", tree=d("a", 0o500) + d("b", 0o500), CONFIG_PATHS="<CFG>/a/x.yml, <CFG>/b/y.yml,<CFG>/a/z.yml", STATIC_CONFIG_PATH=" <CFG>/b/t.yml ")
add("config-dir", tree=f("dyn/a.yml") + f("dyn/sub/b.yml") + [{"path": "dyn/sub", "mode": 0o500}], CONFIG_PATHS=None, CONFIG_DIR="<CFG>/dyn")
add("config-dir-empty", CONFIG_PATHS=None, CONFIG_DIR="<CFG>/dyn")
add("config-path", tree=d("one", 0o500), CONFIG_PATHS=None, CONFIG_PATH="<CFG>/one/x.yml")
add("labels-v1", TM_TRAEFIK_LABELS="v1")
add("labels-v1-static", TM_TRAEFIK_LABELS="v1", STATIC_CONFIG_PATH=S)
_open(C)
names = {k: f"s{i}" for i, k in enumerate(SETTINGS)}
for c in cases:
    c["setting"] = names[c["setting"]]
meta = {"dns": {}, "new_password": "", "env": {}, "now": NOW, "secret_key": os.environ["SECRET_KEY"], "otp_key": OTP_KEY, "inactivity_minutes": 30, "trusted_proxies": os.environ["TRUSTED_PROXIES"],
        "settings": {names[k]: {"yaml": v["yaml"], "env": {a: b.replace(C, "<CFG>") for a, b in v["env"].items()}} for k, v in SETTINGS.items()}}
if problems := harness.mark(cases, HERE, "views", draft=True):
    sys.exit("\n".join(problems[:20]))
blob = json.dumps({"meta": meta, "cases": cases}, sort_keys=True, ensure_ascii=False, indent=0).encode() + b"\n"
target = HERE / "views.json.gz"
shutil.rmtree(TMP, ignore_errors=True)
if "--check" in sys.argv:
    if not target.exists() or gzip.decompress(target.read_bytes()) != blob:
        sys.exit(f"{target.relative_to(ROOT)} is out of date: run python -I {Path(__file__).relative_to(ROOT)}")
    sys.exit(0)
target.write_bytes(gzip.compress(blob, mtime=0))
print(len(cases), "cases,", sum(1 for c in cases if '"error"' in c["resp_body"]), "with problems")
